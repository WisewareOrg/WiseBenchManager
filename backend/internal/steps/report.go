package steps

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/limits"
)

// Report is a run's test report as Jenkins gives it.
type Report struct {
	Suites []Suite `json:"suites"`
}

// Suite is the tests that one step reported.
type Suite struct {
	// Blocks are the ids of the blocks that the step is in, the nearest first.
	Blocks []string `json:"enclosingBlocks"`
	Cases  []Case   `json:"cases"`
}

// Case is one test of a report.
type Case struct {
	Class    string  `json:"className"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Duration float64 `json:"duration"`
	Details  string  `json:"errorDetails"`
	Trace    string  `json:"errorStackTrace"`
	// Properties are what the test says of itself.
	Properties map[string]string `json:"properties"`
}

// units are those that the ending of a property's name can give.
var units = map[string]string{"_s": "s", "_mb": "MB"}

// values are what the test measured, by their names: each property that is a number and has one beside it for its largest
// or smallest, `x_max` or `x_min`. A limit that is no number is not known.
func (c Case) values() []boundary.Value {
	var out []boundary.Value
	for _, property := range slices.Sorted(maps.Keys(c.Properties)) {
		_, most := c.Properties[property+"_max"]
		_, least := c.Properties[property+"_min"]
		value := c.number(property)
		if value == nil || !most && !least {
			continue
		}
		name, unit := called(property)
		out = append(out, limits.Judge(boundary.Value{Name: name, Value: *value, Unit: unit, Limits: limits.Of(
			c.number(property+"_max"), c.behind(property+"_max"), c.number(property+"_min"), c.behind(property+"_min"),
		)}))
	}
	slices.SortStableFunc(out, func(a, b boundary.Value) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// number is a property as a number; nil when it is not there or is no finite one.
func (c Case) number(property string) *float64 {
	n, err := strconv.ParseFloat(c.Properties[property], 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return nil
	}
	return &n
}

// behind is the requirement behind a limit: its own, else that of the test; nil when neither was recorded.
func (c Case) behind(limit string) *string {
	return boundary.Known(cmp.Or(c.Properties[limit+"_requirement"], c.Properties["requirement"]))
}

// called is the name that a measured value is shown under, and its unit; nil when its property names none.
func called(property string) (name string, unit *string) {
	for ending, of := range units {
		if rest, found := strings.CutSuffix(property, ending); found {
			return strings.ReplaceAll(rest, "_", " "), &of
		}
	}
	return strings.ReplaceAll(property, "_", " "), nil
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
	t.Outcome, t.Took, t.Values = c.outcome(), new(int64(math.Round(c.Duration*1000))), c.values()
	t.Requirement = boundary.Known(c.Properties["requirement"])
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
