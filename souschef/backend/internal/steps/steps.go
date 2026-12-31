// Package steps reads what a step of a run printed: how far BitBake or pytest has got and how it ended.
package steps

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
)

// State is where a run, a stage or a step stands.
type State string

// The states.
const (
	StateRunning  State = "running"
	StatePassed   State = "passed"
	StateFailed   State = "failed"
	StateUnstable State = "unstable"
	StateAborted  State = "aborted"
	StateSkipped  State = "skipped"
	// StateNotReached is a stage that never began, because an earlier one failed or it is still to come.
	StateNotReached State = "notreached"
	StateUnknown    State = "unknown"
)

// Step is one step as the pages show it.
type Step struct {
	ID        int          `json:"id"`
	Command   string       `json:"command"`
	LineCount int          `json:"lineCount"`
	Started   console.Time `json:"startedAt"`
	Ended     console.Time `json:"endedAt"`
	// Last is when it last printed something, running or not.
	Last    console.Time `json:"lastAt"`
	State   State        `json:"state"`
	BitBake *BitBake     `json:"bitbake"`
	Pytest  *Pytest      `json:"pytest"`

	// Machine is the board type BitBake builds for, and Push what a push to the cache reported.
	Machine string `json:"-"`
	Push    *Push  `json:"-"`
}

// Read reads one step. An open step can still print; an aborted one was cut off with its run.
func Read(s console.Step, open, aborted bool) Step {
	out := Step{ID: s.ID, Command: s.Command, LineCount: len(s.Lines)}
	for _, l := range s.Lines {
		if l.At != 0 {
			out.Started, out.Last = cmp.Or(out.Started, l.At), l.At
		}
	}
	if !open {
		out.Ended = out.Last
	}
	switch {
	case isBitBake(s.Lines):
		out.BitBake = readBitBake(s.Lines)
		out.Machine = out.BitBake.machine
		out.State = out.BitBake.state(s.Failed, open, aborted)
	case isPytest(s.Lines):
		out.Pytest = readPytest(s.Lines)
		out.State = out.Pytest.state(s.Failed, open, aborted)
	default:
		out.Push = readPush(s.Lines)
		switch {
		case open:
			out.State = StateRunning
		case !s.Failed:
			out.State = StatePassed
		case aborted:
			out.State = StateAborted
		default:
			out.State = StateFailed
		}
	}
	return out
}

func (b *BitBake) state(failed, open, aborted bool) State {
	switch {
	case aborted && !open && b.Summary == nil:
		return StateAborted
	case failed, len(b.Failed) > 0, b.Summary != nil && b.Summary.Failed > 0, b.ErrorCount > 0 && !open:
		return StateFailed
	case open && b.Phase != phaseFinished:
		return StateRunning
	case b.Summary != nil:
		return StatePassed
	}
	return StateUnknown
}

func (p *Pytest) state(failed, open, aborted bool) State {
	n := p.Outcomes()
	bad := n[Failed]+n[Errored] > 0
	switch {
	case aborted && !open && p.Counts == nil:
		return StateAborted
	case p.Counts != nil && !bad:
		return StatePassed
	case p.Counts != nil, failed:
		return StateFailed
	case open:
		return StateRunning
	case bad:
		return StateFailed
	}
	return StateUnknown
}

// Report is a run's test report as Jenkins gives it.
type Report struct {
	Suites []struct {
		Cases []Case `json:"cases"`
	} `json:"suites"`
}

// Case is one test of a report.
type Case struct {
	Class    string  `json:"className"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Duration float64 `json:"duration"`
	Details  string  `json:"errorDetails"`
	Trace    string  `json:"errorStackTrace"`
}

func (r *Report) cases() []Case {
	var out []Case
	if r != nil {
		for _, s := range r.Suites {
			out = append(out, s.Cases...)
		}
	}
	return out
}

func (c Case) outcome() string {
	switch c.Status {
	case "PASSED", "FIXED":
		return Passed
	case "SKIPPED":
		return Skipped
	}
	return Failed
}

func (c Case) message() *string {
	text := cmp.Or(c.Details, c.Trace)
	if text == "" {
		return nil
	}
	first, _, _ := strings.Cut(text, "\n")
	return &first
}

// modules are the test files a run named, as the dotted names a report uses.
func (p *Pytest) modules() []string {
	var out []string
	add := func(file string) {
		if name := strings.ReplaceAll(strings.TrimSuffix(file, ".py"), "/", "."); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, f := range p.Files {
		add(f.File)
	}
	if len(p.Files) == 0 {
		for _, t := range p.Tests {
			file, _, _ := strings.Cut(t.ID, "::")
			add(file)
		}
	}
	return out
}

// Complete takes names, results and times from the test report once a suite is over: the console can lose a test or
// name none, the report holds them all. A test the console showed keeps what it printed and its place in the order.
func (s *Step) Complete(report *Report) {
	p := s.Pytest
	if p == nil || p.Counts == nil {
		return
	}
	modules := p.modules()
	var added []Test
	found := map[string]bool{}
	shown := map[string]*Test{}
	for i := range p.Tests {
		shown[p.Tests[i].ID] = &p.Tests[i]
	}
	for _, c := range report.cases() {
		i := slices.IndexFunc(modules, func(m string) bool { return c.Class == m || strings.HasPrefix(c.Class, m+".") })
		if i < 0 {
			continue
		}
		id := strings.ReplaceAll(modules[i], ".", "/") + ".py::"
		class := strings.TrimPrefix(c.Class[len(modules[i]):], ".")
		if class != "" {
			id += class + "::"
		}
		id += c.Name
		if found[id] {
			// One report holds every branch's cases, so a test can occur once per branch; the first is taken.
			continue
		}
		found[id] = true
		took := new(int64(math.Round(c.Duration * 1000)))
		if t := shown[id]; t != nil {
			t.Took = took
			t.Message = cmp.Or(t.Message, c.message())
			continue
		}
		added = append(added, p.unlisted(c, id, strings.TrimPrefix(class+"."+c.Name, "."), took))
	}
	if len(found) == 0 {
		return
	}
	for _, t := range p.Tests {
		if found[t.ID] {
			added = append(added, t)
		}
	}
	p.Tests, p.Files, p.Unnamed = added, []File{}, []Unnamed{}
}

// unlisted is a test that only the report names.
func (p *Pytest) unlisted(c Case, id, heading string, took *int64) Test {
	t := Test{ID: id, Outcome: c.outcome(), Took: took, Message: c.message()}
	if i := slices.IndexFunc(p.Unnamed, func(u Unnamed) bool { return u.Name == heading }); i >= 0 {
		u := p.Unnamed[i]
		t.Message, t.Brief, t.failure = cmp.Or(u.Message, t.Message), u.Brief, u.lines
	} else if text := cmp.Or(c.Details, c.Trace); t.Outcome == Failed && text != "" {
		t.Brief = new(summarise(strings.Split(text, "\n")))
	}
	return t
}

// Output is what one test printed and its failure, from the console or else from the report.
func (s *Step) Output(id string, report *Report) (output, failure []string, ok bool) {
	if s.Pytest == nil {
		return nil, nil, false
	}
	i := slices.IndexFunc(s.Pytest.Tests, func(t Test) bool { return t.ID == id })
	if i < 0 {
		return nil, nil, false
	}
	t := s.Pytest.Tests[i]
	if len(t.failure) > 0 {
		return t.output, t.failure, true
	}
	for _, c := range report.cases() {
		class := c.Class[strings.LastIndex(c.Class, ".")+1:]
		if text := cmp.Or(c.Trace, c.Details); text != "" && strings.HasSuffix(id, "::"+c.Name) && strings.Contains(id, class) {
			return t.output, strings.Split(text, "\n"), true
		}
	}
	return t.output, nil, true
}
