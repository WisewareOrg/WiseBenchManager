package steps

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Report is a run's test report as Jenkins gives it.
type Report struct {
	Suites []Suite `json:"suites"`
}

// Suite is the tests that one step reported.
type Suite struct {
	// Blocks are the ids of the blocks that the step is in, the nearest first.
	Blocks     []string `json:"enclosingBlocks"`
	Properties struct {
		// ImageCommit is what the tested image was built from, for a run that did not build it.
		ImageCommit string `json:"image_commit"`
	} `json:"properties"`
	Cases []Case `json:"cases"`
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

// outcome is how a test ended by its report, which does not tell an error from a failure.
func (c Case) outcome() boundary.ResultOutcome {
	switch c.Status {
	case "PASSED", "FIXED":
		return boundary.ResultOutcomePassed
	case "SKIPPED":
		return boundary.ResultOutcomeSkipped
	}
	return boundary.ResultOutcomeFailed
}

// in is the one of the test files that the case is from; empty when it is from none of them.
func (c Case) in(files []string) string {
	i := slices.IndexFunc(files, func(file string) bool {
		module := strings.ReplaceAll(strings.TrimSuffix(file, ".py"), "/", ".")
		return c.Class == module || strings.HasPrefix(c.Class, module+".")
	})
	if i < 0 {
		return ""
	}
	return files[i]
}

// test is the case as a test. Its id is pytest's when it is from one of the files, else its class and its name.
func (c Case) test(files []string) Test {
	t := Test{ID: strings.TrimPrefix(c.Class+"::"+c.Name, "::"), File: c.Class, Name: c.Name}
	if file := c.in(files); file != "" {
		class := strings.ReplaceAll(c.Class[len(file)-len(".py"):], ".", "::")
		t = named(file+class+"::"+c.Name, "")
	}
	t.Outcome, t.Took = c.outcome(), new(int64(math.Round(c.Duration*1000)))
	if t.Outcome == boundary.ResultOutcomeFailed {
		t.Reason = reason(cmp.Or(c.Details, c.Trace))
	}
	return t
}

// Names says whether the session named the file that a case is from.
func (p *Pytest) Names(c Case) bool { return c.in(p.files) != "" }

// Complete takes names, results, reasons and times from the test report, which holds every test in the order they ran:
// the console can lose a test or name none. Of two cases of one test the first is taken.
func (p *Pytest) Complete(cases []Case) {
	shown := p.Tests
	p.Tests = nil
	for _, c := range cases {
		t := c.test(p.files)
		if slices.ContainsFunc(p.Tests, func(o Test) bool { return o.ID == t.ID }) {
			continue
		}
		// A failure under a heading has no file.
		same := func(o Test) bool { return o.ID == t.ID || o.File == "" && strings.HasSuffix(t.ID, "::"+o.ID) }
		if i := slices.IndexFunc(shown, same); i >= 0 {
			t.Started = shown[i].Started
			if t.Outcome == boundary.ResultOutcomeFailed {
				t.Reason = cmp.Or(t.Reason, shown[i].Reason)
				if shown[i].Outcome == boundary.ResultOutcomeError {
					t.Outcome = boundary.ResultOutcomeError
				}
			}
			shown = slices.Delete(shown, i, i+1)
		}
		p.Tests = append(p.Tests, t)
	}
	p.Tests = append(p.Tests, shown...)
}
