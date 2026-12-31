// Package steps reads what a step of a run printed: how far BitBake or pytest has got and how it ended.
package steps

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
)

// Step is one step and what is known of it.
type Step struct {
	ID                   int
	Command              string
	Lines                int
	Started, Ended, Last console.Time
	State                boundary.State
	// BitBake and Pytest are what it ran; nil when it did not.
	BitBake *bitbake.Call
	Pytest  *Pytest
	// Push is what a push to the cache reported.
	Push *boundary.CachePush
}

// Read reads one step. An open step can still print; an aborted one was cut off with its run.
func Read(s console.Step, open, aborted bool) Step {
	out := Step{ID: s.ID, Command: s.Command, Lines: len(s.Lines)}
	for _, l := range s.Lines {
		if l.At != 0 {
			out.Started, out.Last = cmp.Or(out.Started, l.At), l.At
		}
	}
	if !open {
		out.Ended = out.Last
	}
	switch {
	case bitbake.Ran(s.Lines):
		out.BitBake = bitbake.Read(s.Lines)
		out.State = stateOf(out.BitBake, s.Failed, open, aborted)
	case isPytest(s.Lines):
		out.Pytest = readPytest(s.Lines)
		out.State = out.Pytest.state(s.Failed, open, aborted)
	default:
		out.Push = readPush(s.Lines)
		switch {
		case open:
			out.State = boundary.StateRunning
		case !s.Failed:
			out.State = boundary.StatePassed
		case aborted:
			out.State = boundary.StateAborted
		default:
			out.State = boundary.StateFailed
		}
	}
	return out
}

func stateOf(c *bitbake.Call, failed, open, aborted bool) boundary.State {
	broke := slices.ContainsFunc(c.Ran, func(t bitbake.Task) bool { return t.Failed })
	erred := slices.ContainsFunc(c.Issues, func(i *bitbake.Issue) bool { return i.Level == "ERROR" })
	switch {
	case aborted && !open && c.Summary == nil:
		return boundary.StateAborted
	case failed, broke, c.Summary != nil && c.Summary.Failed > 0, erred && !open:
		return boundary.StateFailed
	case c.Summary != nil:
		return boundary.StatePassed
	case open:
		return boundary.StateRunning
	}
	return boundary.StateUnknown
}

func (p *Pytest) state(failed, open, aborted bool) boundary.State {
	n := p.Outcomes()
	// The closing line can count a failure that the console names nowhere else.
	bad := n[Failed]+n[Errored]+p.Counts["failed"]+p.Counts["error"]+p.Counts["errors"] > 0
	switch {
	case aborted && !open && p.Counts == nil:
		return boundary.StateAborted
	case p.Counts != nil && !bad:
		return boundary.StatePassed
	case p.Counts != nil, failed:
		return boundary.StateFailed
	case open:
		return boundary.StateRunning
	case bad:
		return boundary.StateFailed
	}
	return boundary.StateUnknown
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
		add(f.Name)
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
	p.Tests, p.Files, p.Unnamed = added, nil, nil
}

// unlisted is a test that only the report names.
func (p *Pytest) unlisted(c Case, id, heading string, took *int64) Test {
	t := Test{ID: id, Outcome: c.outcome(), Took: took, Message: c.message()}
	if i := slices.IndexFunc(p.Unnamed, func(u Unnamed) bool { return u.Heading == heading }); i >= 0 {
		u := p.Unnamed[i]
		t.Message, t.Brief, t.failure = cmp.Or(u.Message, t.Message), &u.Brief, u.lines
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
