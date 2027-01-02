package live_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// printed has the test that is on in each test run that goes on in a run: by the run, with how many lines it has written,
// then by its output, and then the lines there.
func (h *reader) printed(job, run string) map[string][]string {
	h.t.Helper()
	out := map[string][]string{}
	for _, x := range h.unfinished(job, run).Tests {
		if x.State != boundary.PartStateRunning {
			continue
		}
		on, count := "-", "not known"
		for _, r := range x.Results {
			if r.Outcome == boundary.ResultOutcomeRunning {
				on = r.Test
			}
		}
		if x.Printed != nil {
			count = fmt.Sprint(*x.Printed)
		}
		output := h.Output(job, run, x.Key)
		if output == nil {
			h.t.Fatalf("%s goes on and has no output", x.Key)
		}
		lines := output.Lines
		if lines == nil {
			lines = []string{"not known"}
		}
		out[x.Key] = append([]string{"the run has " + on + ", lines: " + count, "the output is of " + test.OrDash(output.Test)}, lines...)
	}
	return out
}

func TestWhatTestsSideBySideHaveWritten(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		const first, second = "checks/test_a.py::test_1", "checks/test_a.py::test_2"
		on := func(id string, lines ...string) []string {
			return append([]string{fmt.Sprintf("the run has %s, lines: %d", id, len(lines)), "the output is of " + id}, lines...)
		}
		c := h.mock.Run("apple", orchard).Console
		apple := c.Step(c.Stage(c.Branch("apple"), "check (apple)", "rig1"), append(mock.Pytest(), first+" ")...)
		pear := c.Step(c.Stage(c.Branch("pear"), "check (pear)", "rig2"), append(mock.Pytest(), first+" ")...)
		plum := c.Step(c.Stage(c.Branch("plum"), "compile (plum)", "bigbox"), mock.Begins()...)
		// A test can write what reads like pytest's own words.
		many := []string{"", "  <deep>", "===== second round =====", "collected 3 items", "+ make", "the last of many"}
		h.start()
		for _, moment := range []struct {
			name        string
			happens     func()
			apple, pear []string
		}{
			{"each writes a line", func() {
				c.Line(apple, "apple is up")
				c.Line(plum, "NOTE: the build is up")
				c.Line(pear, "pear is up")
			}, on(first, "apple is up"), on(first, "pear is up")},
			{"each writes many, in turns", func() {
				for _, l := range many {
					c.Line(pear, l)
					c.Line(plum, "NOTE: the build goes on")
					c.Line(apple, l)
				}
			}, on(first, append([]string{"apple is up"}, many...)...), on(first, append([]string{"pear is up"}, many...)...)},
			{"one writes one more in the same moment", func() { c.Same(apple, "\x1b[32mgreen\x1b[0m") },
				on(first, slices.Concat([]string{"apple is up"}, many, []string{"green"})...), on(first, append([]string{"pear is up"}, many...)...)},
			{"its next test begins and writes", func() {
				c.Line(apple, "PASSED [ 50%]")
				c.Line(apple, second+" ")
				c.Line(plum, "NOTE: the build goes on")
				c.Line(apple, "apple again")
				c.Line(pear, "still pear")
			}, on(second, "apple again"), on(first, slices.Concat([]string{"pear is up"}, many, []string{"still pear"})...)},
			{"the next test of the other begins and writes", func() {
				c.Line(pear, "FAILED [ 50%]")
				c.Line(apple, "and again")
				c.Line(pear, second+" ")
				c.Line(pear, "pear again")
			}, on(second, "apple again", "and again"), on(second, "pear again")},
		} {
			moment.happens()
			h.wait()

			same(t, moment.name, h.printed("apple", "1"), map[string][]string{"apple.check": moment.apple, "pear.check": moment.pear})
		}
	})
}

func TestWhoseLinesTheyAre(t *testing.T) {
	const first = "checks/test_a.py::test_1"
	building := slices.Concat(mock.Begins(), mock.TaskStarts(1, 5, "kernel", "compile"))
	nobody := []string{"the run has -, lines: not known", "the output is of -"}
	for name, c := range map[string]struct{ log, want []string }{
		"the test has written nothing": {append(mock.Pytest(), first+" "), []string{"the run has " + first + ", lines: 0", "the output is of " + first}},
		"words behind the name of the test": {
			append(mock.Pytest(), first+"[RED] warming up", "warm"),
			[]string{"the run has " + first + "[RED], lines: 2", "the output is of " + first + "[RED]", "warming up", "warm"},
		},
		"a test that builds": {
			slices.Concat(mock.Pytest(), []string{first + " "}, building),
			append([]string{fmt.Sprintf("the run has %s, lines: %d", first, len(building)), "the output is of " + first}, building...),
		},
		"a session that names no test":          {append(mock.Pytest(), "checks/test_a.py .", "who wrote this?"), append(nobody, "not known")},
		"one test is over and the next not on":  {append(mock.Pytest(), first+" ", "up", "PASSED [ 50%]"), nobody},
		"the session has not counted its tests": {mock.Pytest()[:2], nobody},
		"no session has begun":                  {mock.Pytest()[:1], nobody},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				console := h.mock.Run("apple", orchard).Console
				console.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"check","kind":"test"}]}]}`)
				console.Step(console.Stage(console.Branch("apple"), "check (apple)", "rig1"), c.log...)
				h.start()
				h.wait()

				same(t, "the test that is on", h.printed("apple", "1"), map[string][]string{"apple.check": c.want})
			})
		})
	}
}
