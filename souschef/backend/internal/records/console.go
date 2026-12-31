package records

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	stampLine   = regexp.MustCompile(`^\[(\d{4}-\d\d-\d\dT[\d:.]+Z)\] ?`)
	wrapperLine = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d - [A-Z]+ +- ?`)
	beginLine   = regexp.MustCompile(`^(Loading cache|Loaded \d+ entries|Parsing recipes|Build Configuration:)`)
	valueLine   = regexp.MustCompile(`^(\S+)\s*= "(.*)"$`)
	nameLine    = regexp.MustCompile(`^\S+\s*$`)
	sstateLine  = regexp.MustCompile(`Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+) Current (\d+)`)
	fileLine    = regexp.MustCompile(`^NOTE: Running (?:noexec |setscene )?task \d+ of \d+ \((?:[a-z][\w:-]*:)?(/.*\.bb):do_\w+\)`)
	taskLine    = regexp.MustCompile(`^NOTE: recipe (\S+): task do_(\w+): (Started|Succeeded|Failed)`)
	summaryLine = regexp.MustCompile(`^NOTE: Tasks Summary: .*?(?:and all succeeded|(\d+) failed)`)
	threadsLine = regexp.MustCompile(`using \d+/(\d+) bitbake threads`)
	issueLine   = regexp.MustCompile(`^(WARNING|ERROR): (?:(\S+) do_(\w+): )?(.*)`)
	revision    = regexp.MustCompile(`-r[\d.]+$`)
	epoch       = regexp.MustCompile(`^\d+_`)
	variant     = regexp.MustCompile(`^nativesdk-|-native$|-cross-.*$`)
	plainName   = regexp.MustCompile(`^(.+?)-\d`)
)

// maxIssues bounds what one call keeps of a build that prints a warning for everything.
const maxIssues = 200

// ParseConsole reads the output of one pipeline step that ran BitBake once; nil when it did not run BitBake.
func ParseConsole(id, log string) *Call {
	c := &Call{
		ID: id, Outcome: "unfinished", Settings: map[string]string{}, Layers: map[string]string{},
		RecipeLayers: map[string]string{}, Restored: map[string]int{}, Tasks: []Task{}, Issues: []*Issue{},
		files: map[string]string{},
	}
	p := parser{call: c, open: map[string]int64{}, issues: map[string]*Issue{}}
	for line := range strings.Lines(log) {
		p.line(strings.TrimRight(line, "\r\n"))
	}
	if !p.begun {
		return nil
	}
	c.Duration = p.last - c.Started
	c.nameRecipes()
	return c
}

type parser struct {
	call          *Call
	begun, header bool
	blank         []string // layers waiting for the revision printed after them
	at, last      int64
	open          map[string]int64
	issues        map[string]*Issue
}

func (p *parser) line(text string) {
	if m := stampLine.FindStringSubmatch(text); m != nil {
		if t, err := time.Parse(time.RFC3339, m[1]); err == nil {
			p.at = t.UnixMilli()
		}
		text = text[len(m[0]):]
	}
	text = strings.TrimPrefix(text, wrapperLine.FindString(text))
	if !p.begun && beginLine.MatchString(text) {
		p.begun, p.call.Started = true, p.at
	}
	if p.issue(text); !p.begun {
		return
	}
	if text == "Build Configuration:" {
		p.header = true
	} else if p.header {
		p.header = p.configuration(text)
	}
	if strings.HasPrefix(text, "NOTE: ") || strings.HasPrefix(text, "Summary: ") {
		p.last = p.at
	}
	p.progress(text)
}

// configuration reads one line of the block BitBake prints before it runs, and says whether the block goes on. Layers
// of one repository are printed together, and only the last of them carries the revision.
func (p *parser) configuration(text string) bool {
	m := valueLine.FindStringSubmatch(text)
	switch {
	case m == nil && nameLine.MatchString(text):
		p.blank = append(p.blank, strings.TrimSpace(text))
	case m == nil:
		return false
	case m[1] == strings.ToUpper(m[1]):
		p.call.Settings[m[1]] = m[2]
	default:
		for _, name := range append(p.blank, m[1]) {
			p.call.Layers[name] = m[2]
		}
		p.blank = nil
	}
	return true
}

func (p *parser) progress(text string) {
	c := p.call
	if m := fileLine.FindStringSubmatch(text); m != nil {
		name, _, _ := strings.Cut(strings.TrimSuffix(path.Base(m[1]), ".bb"), "_")
		c.files[name] = m[1]
	} else if m := taskLine.FindStringSubmatch(text); m != nil {
		p.task(m[1], m[2], m[3])
	} else if m := sstateLine.FindStringSubmatch(text); m != nil {
		var n [5]int
		for i := range n {
			n[i], _ = strconv.Atoi(m[i+1]) //nolint:errcheck // the expression matched digits
		}
		c.Sstate = &Sstate{Wanted: n[0], Local: n[1], Mirrors: n[2], Missed: n[3], Current: n[4]}
	} else if m := threadsLine.FindStringSubmatch(text); m != nil {
		c.Settings["BB_NUMBER_THREADS"] = m[1]
	} else if m := summaryLine.FindStringSubmatch(text); m != nil {
		c.Outcome = "succeeded"
		if m[1] != "" && m[1] != "0" {
			c.Outcome = "failed"
		}
	}
}

func (p *parser) task(pf, name, event string) {
	key := pf + " " + name
	if event == "Started" {
		p.open[key] = p.at
		return
	}
	start, started := p.open[key]
	if !started {
		return
	}
	delete(p.open, key)
	t := Task{pf: pf, Name: name, Start: start, End: p.at, Failed: event == "Failed"}
	if base, restore := strings.CutSuffix(name, "_setscene"); restore {
		t.Name = base
		if !t.Failed {
			p.call.restores = append(p.call.restores, t)
		}
		return
	}
	p.call.Tasks = append(p.call.Tasks, t)
}

func (p *parser) issue(text string) {
	m := issueLine.FindStringSubmatch(text)
	if m == nil {
		return
	}
	if seen := p.issues[text]; seen != nil {
		seen.Count++
		return
	}
	if len(p.call.Issues) >= maxIssues {
		return
	}
	i := &Issue{Level: m[1], Message: m[4], Count: 1}
	if m[2] != "" {
		i.Recipe, i.Task = &m[2], &m[3]
	}
	p.issues[text] = i
	p.call.Issues = append(p.call.Issues, i)
}

// nameRecipes tells recipe from version in what BitBake prints as one word, by the recipe files the call named.
func (c *Call) nameRecipes() {
	for i := range c.Tasks {
		t := &c.Tasks[i]
		t.Recipe, t.Version = c.split(t.pf)
		if l := layerOf(c.fileOf(t.Recipe)); l != "" {
			c.RecipeLayers[t.Recipe] = l
		}
	}
	for i := range c.restores {
		recipe, _ := c.split(c.restores[i].pf)
		c.Restored[recipe]++
		if l := layerOf(c.fileOf(recipe)); l != "" {
			c.RecipeLayers[recipe] = l
		}
	}
	for _, i := range c.Issues {
		if i.Recipe != nil {
			recipe, _ := c.split(*i.Recipe)
			i.Recipe = &recipe
		}
	}
}

func (c *Call) fileOf(recipe string) string {
	if f, ok := c.files[recipe]; ok {
		return f
	}
	return c.files[variant.ReplaceAllString(recipe, "")]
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
