// Package bitbake reads what one call of BitBake printed. It is the only reader of BitBake's console output: the live
// pages take from it how far a call has got, and a build's record what the call did.
package bitbake

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

// Task is a task that ran; one that still runs has no end.
type Task struct {
	// PF is how BitBake prints the recipe: its name, version and revision in one word. It also names the task's files.
	PF, Recipe, Version, Name string
	Start, End                console.Time
	Failed                    bool
	// Reason is the whole of what a task that failed said of it; nil when it said nothing.
	Reason *string
}

// Count is how far BitBake has counted; Done is the number of the task it started last.
type Count struct{ Done, Total int }

// Summary is BitBake's closing count of its tasks.
type Summary struct{ Attempted, NotRerun, Failed int }

// Call is one call of BitBake as far as its output tells.
type Call struct {
	// Machine is the board type it builds for.
	Machine string
	// Lookups, Tasks and Summary are nil until BitBake prints them. Tasks leaves out those that restore from the cache.
	Lookups *boundary.Lookups
	Tasks   *Count
	Summary *Summary
	// Started is when BitBake printed its first line, Last its latest, and Closed its closing count.
	Started, Last, Closed console.Time
	// Layers is each layer with its revision; one that is outside git has none and is left out.
	Layers map[string]string
	// Ran are the tasks that ran to their end, Restored those that came from the cache, and Running those still open.
	Ran, Restored, Running []Task

	// files are the recipe files it named, by recipe.
	files map[string]string
}

var (
	wrapperLine = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d - [A-Z]+ +- ?`)
	beginLine   = regexp.MustCompile(`^(Loading cache|Loaded \d+ entries|Parsing recipes|Build Configuration:)`)
	valueLine   = regexp.MustCompile(`^(\S+)\s*= "(.*)"$`)
	nameLine    = regexp.MustCompile(`^\S+\s*$`)
	sstateLine  = regexp.MustCompile(`Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+)`)
	countLine   = regexp.MustCompile(
		`^NOTE: Running (setscene |noexec )?task (\d+) of (\d+)(?: \((?:[a-z][\w:-]*:)?(/.*)\.bb:do_\w+\))?`)
	taskLine    = regexp.MustCompile(`^NOTE: recipe (\S+): task do_(\w+): (Started|Succeeded|Failed|Skipped)`)
	summaryLine = regexp.MustCompile(
		`^NOTE: Tasks Summary: Attempted (\d+) tasks of which (\d+) didn't need to be rerun and (?:all succeeded|(\d+) failed)`)
	errorLine = regexp.MustCompile(`^ERROR: (\S+) do_(\w+): (.*)`)
	// The path holds the recipe two folders above the log.
	logLine = regexp.MustCompile(`^ERROR: .*Logfile of failure stored in: .*/([^/]+)/[^/]+/temp/log\.do_(\w+)`)
	// The path holds the recipe and its version, without an epoch, above the log.
	unfetchedLine = regexp.MustCompile(`^WARNING: Logfile for failed setscene task is .*/([^/]+)/([^/]+)/temp/log\.do_(\w+)`)

	warningLine = regexp.MustCompile(`^WARNING: (.*)`)
	// A warning of a task goes on over the lines after it; behind any other BitBake prints its progress.
	ofTaskLine = regexp.MustCompile(`^\S+ do_\w+: `)

	levelLine = regexp.MustCompile(`^(?:(?:DEBUG|NOTE|WARNING|ERROR|CRITICAL|Summary): |Log data follows:)`)
	revision  = regexp.MustCompile(`-r[\d.]+$`)
	epoch     = regexp.MustCompile(`^\d+_`)
	variant   = regexp.MustCompile(`^nativesdk-|-native$|-cross-.*$`)
	plainName = regexp.MustCompile(`^(.+?)-\d`)
)

// outsideGit is what BitBake prints for the revision of a layer that has none.
const outsideGit = "<unknown>"

// Calls reads each call of BitBake in what a step or a test printed. A call goes on until the next one begins.
func Calls(lines []console.Line) []*Call {
	var out []*Call
	begun := false
	from := 0
	take := func(to int) {
		if ran(lines[from:to]) {
			out = append(out, Read(lines[from:to]))
		}
		from = to
	}
	for i, l := range lines {
		text := unwrapped(l)
		if begun && strings.HasPrefix(text, "Loading cache") {
			take(i)
		}
		begun = begun || beginLine.MatchString(text)
	}
	take(len(lines))
	return out
}

// Warnings are the different warnings in what each of some steps printed, in the order they came first, with how often each
// came. They are read from every line, since BitBake warns before it says what it builds.
func Warnings(printed ...[]console.Line) []boundary.Warning {
	out := []boundary.Warning{}
	for _, lines := range printed {
		for i := 0; i < len(lines); i++ {
			m := warningLine.FindStringSubmatch(unwrapped(lines[i]))
			if m == nil {
				continue
			}
			whole := []string{m[1]}
			for ofTaskLine.MatchString(m[1]) && i+1 < len(lines) && !levelLine.MatchString(unwrapped(lines[i+1])) {
				i++
				whole = append(whole, unwrapped(lines[i]))
			}
			text := strings.TrimRight(strings.Join(whole, "\n"), "\n")
			if at := slices.IndexFunc(out, func(w boundary.Warning) bool { return w.Text == text }); at >= 0 {
				out[at].Count++
			} else {
				out = append(out, boundary.Warning{Text: text, Count: 1})
			}
		}
	}
	return out
}

// unwrapped is a line without what a tool that wraps BitBake puts before it.
func unwrapped(l console.Line) string { return l.Text[len(wrapperLine.FindString(l.Text)):] }

// Failed says whether a task of the call failed.
func (c *Call) Failed() bool {
	return c.Summary != nil && c.Summary.Failed > 0 || slices.ContainsFunc(c.Ran, func(t Task) bool { return t.Failed })
}

// Numbered is how many of the tasks now running BitBake counts in Tasks: all but those that restore from the cache.
func (c *Call) Numbered() int {
	n := 0
	for _, t := range c.Running {
		if !strings.HasSuffix(t.Name, "_setscene") {
			n++
		}
	}
	return n
}

// Images are the recipes of which a task that puts an image together was started, in the order they are found.
func (c *Call) Images() []string {
	var out []string
	for _, t := range slices.Concat(c.Ran, c.Running) {
		step := t.Name == "rootfs" || t.Name == "image" || strings.HasPrefix(t.Name, "image_") && !strings.HasSuffix(t.Name, "_setscene")
		if step && !slices.Contains(out, t.Recipe) {
			out = append(out, t.Recipe)
		}
	}
	return out
}

// Made says whether the call finished an image.
func (c *Call) Made(image string) bool {
	return slices.ContainsFunc(c.Ran, func(t Task) bool { return t.Recipe == image && t.Name == "image_complete" && !t.Failed })
}

// ran says whether the lines are of a call of BitBake.
func ran(lines []console.Line) bool {
	return slices.ContainsFunc(lines, func(l console.Line) bool {
		return strings.Contains(l.Text, "Sstate summary:") || strings.HasPrefix(l.Text, "BB_VERSION ") ||
			strings.HasPrefix(l.Text, "NOTE: Running ") && countLine.MatchString(l.Text)
	})
}

// Read reads the output of one call of BitBake.
func Read(lines []console.Line) *Call {
	c := &Call{Layers: map[string]string{}, files: map[string]string{}}
	r := reader{Call: c}
	for _, l := range lines {
		r.line(l)
	}
	c.nameRecipes()
	for i := range c.Ran {
		if c.Ran[i].Failed {
			c.Ran[i].Reason = r.reason(c.Ran[i])
		}
	}
	return c
}

// reader is a call being read.
type reader struct {
	*Call
	begun bool
	// header says that the block of settings and layers goes on, and blank holds the layers in it that wait for the
	// revision printed after them.
	header bool
	blank  []string
	// said is what tasks said of their failure. To message goes on what an error said, to block the log after it.
	said           []*said
	message, block *said
}

// said is an error of a task, which goes by its PF, or the end of its log, which goes by its recipe.
type said struct {
	pf, recipe, task string
	lines            []string
}

func (r *reader) line(l console.Line) {
	text := unwrapped(l)
	r.hear(text)
	if !r.begun {
		if !beginLine.MatchString(text) {
			return
		}
		r.begun, r.Started, r.Last = true, l.At, l.At
	}
	if text == "Build Configuration:" {
		r.header = true
	} else if r.header {
		r.header = r.configuration(text)
	}
	if m := sstateLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		r.Lookups = &boundary.Lookups{Wanted: n[1], Found: n[2] + n[3]}
	}
	if strings.HasPrefix(text, "NOTE: ") {
		r.Last = l.At
		r.work(text, l.At)
	} else if strings.HasPrefix(text, "Summary: ") {
		r.Last = l.At
	} else if m := unfetchedLine.FindStringSubmatch(text); m != nil {
		r.Running = slices.DeleteFunc(r.Running, func(t Task) bool {
			version, same := strings.CutPrefix(t.PF, m[1]+"-")
			return same && t.Name == m[3] && strings.HasPrefix(epoch.ReplaceAllString(version, ""), m[2]+"-")
		})
	}
}

// hear keeps what a line says of a failure. Only the first line of an error names its task; the others are its own up to
// the next line that has a level.
func (r *reader) hear(text string) {
	if part, in := strings.CutPrefix(text, "|"); in && r.block != nil {
		r.block.lines = append(r.block.lines, strings.TrimPrefix(part, " "))
		return
	}
	if !levelLine.MatchString(text) {
		if r.message != nil {
			r.message.lines = append(r.message.lines, text)
		}
		return
	}
	r.message = nil
	if text == "Log data follows:" {
		return
	}
	r.block = nil
	if m := logLine.FindStringSubmatch(text); m != nil {
		r.block = &said{recipe: m[1], task: m[2]}
		r.said = append(r.said, r.block)
	} else if m := errorLine.FindStringSubmatch(text); m != nil {
		r.message = &said{pf: m[1], task: m[2], lines: []string{m[3]}}
		r.said = append(r.said, r.message)
	}
}

// reason is the whole of what a task said of its failure, its errors before the end of its log; nil when it said nothing.
func (r *reader) reason(of Task) *string {
	var messages, log []string
	for _, s := range r.said {
		switch {
		case s.task != of.Name:
		case s.pf == of.PF:
			messages = append(messages, s.lines...)
		case s.recipe == of.Recipe:
			log = append(log, s.lines...)
		}
	}
	return boundary.Known(strings.Trim(strings.Join(append(messages, log...), "\n"), "\n"))
}

// configuration reads one line of the block BitBake prints before it runs, and says whether the block goes on. Layers
// of one repository are printed together, and only the last of them carries the revision.
func (r *reader) configuration(text string) bool {
	m := valueLine.FindStringSubmatch(text)
	switch {
	case m == nil && nameLine.MatchString(text):
		r.blank = append(r.blank, strings.TrimSpace(text))
	case m == nil:
		return false
	case m[1] == strings.ToUpper(m[1]):
		if m[1] == "MACHINE" {
			r.Machine = m[2]
		}
	default:
		// The branch stands before the revision. The same state can be reached by another name.
		if revision := m[2][strings.LastIndex(m[2], ":")+1:]; revision != "" && revision != outsideGit {
			for _, name := range append(r.blank, m[1]) {
				r.Layers[name] = revision
			}
		}
		r.blank = nil
	}
	return true
}

// work reads the tasks and the closing count.
func (r *reader) work(text string, at console.Time) {
	if m := countLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		if m[1] != "setscene " {
			r.Tasks = &Count{Done: n[2], Total: n[3]}
		}
		if m[4] != "" {
			recipe, _, _ := strings.Cut(path.Base(m[4]), "_")
			r.files[recipe] = m[4]
		}
	} else if m := taskLine.FindStringSubmatch(text); m != nil {
		r.task(m[1], m[2], m[3], at)
	} else if m := summaryLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		r.Closed = at
		r.Summary = &Summary{Attempted: n[1], NotRerun: n[2], Failed: n[3]}
	}
}

func (r *reader) task(pf, name, event string, at console.Time) {
	if event == "Started" {
		r.Running = append(r.Running, Task{PF: pf, Name: name, Start: at})
		return
	}
	i := slices.IndexFunc(r.Running, func(t Task) bool { return t.PF == pf && t.Name == name })
	if i < 0 {
		return
	}
	t := r.Running[i]
	r.Running = slices.Delete(r.Running, i, i+1)
	t.End, t.Failed = at, event == "Failed"
	base, restore := strings.CutSuffix(name, "_setscene")
	switch {
	case event == "Skipped" || restore && t.Failed:
		// A task that cannot be restored runs instead.
	case restore:
		t.Name = base
		r.Restored = append(r.Restored, t)
	default:
		r.Ran = append(r.Ran, t)
	}
}

// nameRecipes tells recipe from version in what BitBake prints as one word, by the recipe files the call named.
func (c *Call) nameRecipes() {
	for _, list := range [][]Task{c.Ran, c.Restored, c.Running} {
		for i := range list {
			list[i].Recipe, list[i].Version = c.split(list[i].PF)
		}
	}
}

// split takes the longest beginning that names a recipe file, since both names and versions can hold hyphens.
func (c *Call) split(pf string) (recipe, version string) {
	full := revision.ReplaceAllString(pf, "")
	for i := len(full) - 1; i > 0; i-- {
		if full[i] == '-' && c.fileOf(full[:i]) != "" {
			return full[:i], epoch.ReplaceAllString(full[i+1:], "")
		}
	}
	if m := plainName.FindStringSubmatch(full); m != nil {
		return m[1], epoch.ReplaceAllString(full[len(m[1])+1:], "")
	}
	return full, ""
}

func (c *Call) fileOf(recipe string) string {
	if f, ok := c.files[recipe]; ok {
		return f
	}
	return c.files[variant.ReplaceAllString(recipe, "")]
}

// numbers are a match's groups as numbers; a group that is absent or no number is zero.
func numbers(m []string) []int {
	out := make([]int, len(m))
	for i := range m {
		if n, err := strconv.Atoi(m[i]); err == nil {
			out[i] = n
		}
	}
	return out
}
