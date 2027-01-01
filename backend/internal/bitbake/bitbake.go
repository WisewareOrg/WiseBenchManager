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
}

// Issue is a warning or an error, once however often it was printed.
type Issue struct {
	// Text is the line, and Message what is left of it without the level and the task.
	Level, Text, Message string
	// Recipe and Task are empty when it is of no task.
	Recipe, Task string
	Count        int
}

// Count is how far BitBake has counted; Done is the number of the task it started last.
type Count struct{ Done, Total int }

// Summary is BitBake's closing count of its tasks.
type Summary struct{ Attempted, NotRerun, Failed int }

// Call is one call of BitBake as far as its output tells.
type Call struct {
	// Machine is the board type it builds for.
	Machine string
	// Sstate, Setscene, Tasks and Summary are nil until BitBake prints them.
	Sstate   *boundary.Sstate
	Setscene *Count
	Tasks    *Count
	Summary  *Summary
	// Started is when BitBake printed its first line, Last its latest, and Closed its closing count.
	Started, Last, Closed console.Time
	// Settings and Layers are what the header lists: the settings, and each layer with its revision.
	Settings, Layers map[string]string
	// Ran are the tasks that ran to their end, Restored those that came from the cache, and Running those still open.
	Ran, Restored, Running []Task
	Issues                 []*Issue

	// files are the recipe files it named, by recipe.
	files map[string]string
}

var (
	wrapperLine = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d - ([A-Z]+) +- ?`)
	beginLine   = regexp.MustCompile(`^(Loading cache|Loaded \d+ entries|Parsing recipes|Build Configuration:)`)
	valueLine   = regexp.MustCompile(`^(\S+)\s*= "(.*)"$`)
	nameLine    = regexp.MustCompile(`^\S+\s*$`)
	sstateLine  = regexp.MustCompile(`Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+)`)
	countLine   = regexp.MustCompile(
		`^NOTE: Running (setscene |noexec )?task (\d+) of (\d+)(?: \((?:[a-z][\w:-]*:)?(/.*)\.bb:do_\w+\))?`)
	taskLine    = regexp.MustCompile(`^NOTE: recipe (\S+): task do_(\w+): (Started|Succeeded|Failed|Skipped)`)
	summaryLine = regexp.MustCompile(
		`^NOTE: Tasks Summary: Attempted (\d+) tasks of which (\d+) didn't need to be rerun and (?:all succeeded|(\d+) failed)`)
	threadsLine = regexp.MustCompile(`using \d+/(\d+) bitbake threads`)
	issueLine   = regexp.MustCompile(`^(?:(?:WARNING|ERROR): )?(?:(\S+) do_(\w+): )?(.*)`)
	revision    = regexp.MustCompile(`-r[\d.]+$`)
	epoch       = regexp.MustCompile(`^\d+_`)
	variant     = regexp.MustCompile(`^nativesdk-|-native$|-cross-.*$`)
	plainName   = regexp.MustCompile(`^(.+?)-\d`)
)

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
		text := l.Text[len(wrapperLine.FindString(l.Text)):]
		if begun && strings.HasPrefix(text, "Loading cache") {
			take(i)
		}
		begun = begun || beginLine.MatchString(text)
	}
	take(len(lines))
	return out
}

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

// ran says whether the lines are of a call of BitBake.
func ran(lines []console.Line) bool {
	return slices.ContainsFunc(lines, func(l console.Line) bool {
		return strings.Contains(l.Text, "Sstate summary:") || strings.HasPrefix(l.Text, "BB_VERSION ") ||
			strings.HasPrefix(l.Text, "NOTE: Running ") && countLine.MatchString(l.Text)
	})
}

// Read reads the output of one call of BitBake.
func Read(lines []console.Line) *Call {
	c := &Call{Settings: map[string]string{}, Layers: map[string]string{}, files: map[string]string{}}
	r := reader{Call: c, issues: map[string]*Issue{}}
	for _, l := range lines {
		r.line(l)
	}
	c.nameRecipes()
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
	issues map[string]*Issue
}

func (r *reader) line(l console.Line) {
	text, level := l.Text, ""
	if m := wrapperLine.FindStringSubmatch(text); m != nil {
		text, level = text[len(m[0]):], m[1]
	}
	r.issue(text, level)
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
	r.setup(text)
	if strings.HasPrefix(text, "NOTE: ") {
		r.Last = l.At
		r.work(text, l.At)
	} else if strings.HasPrefix(text, "Summary: ") {
		r.Last = l.At
	}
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
		r.Settings[m[1]] = m[2]
		r.Machine = r.Settings["MACHINE"]
	default:
		for _, name := range append(r.blank, m[1]) {
			r.Layers[name] = m[2]
		}
		r.blank = nil
	}
	return true
}

// setup reads what comes before the tasks.
func (r *reader) setup(text string) {
	if m := sstateLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		r.Sstate = &boundary.Sstate{Wanted: n[1], Local: n[2], Mirrors: n[3], Missed: n[4]}
	} else if m := threadsLine.FindStringSubmatch(text); m != nil {
		r.Settings["BB_NUMBER_THREADS"] = m[1]
	}
}

// work reads the tasks and the closing count.
func (r *reader) work(text string, at console.Time) {
	if m := countLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		count := &Count{Done: n[2], Total: n[3]}
		if m[1] == "setscene " {
			r.Setscene = count
		} else {
			r.Tasks = count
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

// issue takes a warning or an error, whether BitBake says so or the tool that wraps it.
func (r *reader) issue(text, level string) {
	switch {
	case strings.HasPrefix(text, "ERROR: "), level == "CRITICAL":
		level = "ERROR"
	case strings.HasPrefix(text, "WARNING: "):
		level = "WARNING"
	case level != "WARNING" && level != "ERROR":
		return
	}
	if seen := r.issues[text]; seen != nil {
		seen.Count++
		return
	}
	m := issueLine.FindStringSubmatch(text)
	i := &Issue{Level: level, Text: text, Message: m[3], Recipe: m[1], Task: m[2], Count: 1}
	r.issues[text] = i
	r.Issues = append(r.Issues, i)
}

// nameRecipes tells recipe from version in what BitBake prints as one word, by the recipe files the call named.
func (c *Call) nameRecipes() {
	for _, list := range [][]Task{c.Ran, c.Restored, c.Running} {
		for i := range list {
			list[i].Recipe, list[i].Version = c.split(list[i].PF)
		}
	}
	for _, i := range c.Issues {
		if i.Recipe != "" {
			i.Recipe, _ = c.split(i.Recipe)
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

// Layer is the layer a recipe came from, by Yocto's layout the directory above its file's first recipes directory;
// empty when the output did not name the file.
func (c *Call) Layer(recipe string) string {
	parts := strings.Split(c.fileOf(recipe), "/")
	for i, p := range parts {
		if i > 0 && strings.HasPrefix(p, "recipes") {
			return parts[i-1]
		}
	}
	return ""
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
