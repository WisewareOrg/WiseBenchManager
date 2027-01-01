package main

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

func outputAt(job, run, part string) string {
	return runAt(job, run) + "/tests/" + url.PathEscape(part) + "/output"
}

// pytest are the lines that a session of two tests starts with.
func pytest() []string {
	return []string{"+ pytest -v checks", "===== test session starts =====", "collected 2 items"}
}

// printed has the test that is on in each test run that goes on in a run: on the screen, with how many lines it has
// written, then at the address of its output, and then the lines there.
func printed(h *house, s *screen, job, run string) map[string][]string {
	h.t.Helper()
	out := map[string][]string{}
	for _, x := range shown[boundary.Run](s, "run:"+job+"/"+run).Tests {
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
		output := asks[boundary.TestOutput](h, outputAt(job, run, x.Key))
		lines := output.Lines
		if lines == nil {
			lines = []string{"not known"}
		}
		out[x.Key] = append([]string{"on the screen " + on + ", lines: " + count, "at the address " + orDash(output.Test)}, lines...)
	}
	return out
}

func TestWhatTestsSideBySideHaveWritten(t *testing.T) {
	inHouse(t, func(h *house) {
		const first, second = "checks/test_a.py::test_1", "checks/test_a.py::test_2"
		on := func(test string, lines ...string) []string {
			return append([]string{fmt.Sprintf("on the screen %s, lines: %d", test, len(lines)), "at the address " + test}, lines...)
		}
		c := h.mock.Run("apple", orchard).Console
		apple := c.Step(c.Stage(c.Branch("apple"), "check (apple)", "rig1"), append(pytest(), first+" ")...)
		pear := c.Step(c.Stage(c.Branch("pear"), "check (pear)", "rig2"), append(pytest(), first+" ")...)
		plum := c.Step(c.Stage(c.Branch("plum"), "compile (plum)", "bigbox"), begins()...)
		// A test can write what reads like pytest's own words.
		many := []string{"", "  <deep>", "===== second round =====", "collected 3 items", "+ make", "the last of many"}
		h.start()
		s := h.watch("run:apple/1")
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

			same(t, moment.name, printed(h, s, "apple", "1"), map[string][]string{"apple.check": moment.apple, "pear.check": moment.pear})
		}
	})
}

func TestWhoseLinesTheyAre(t *testing.T) {
	const test = "checks/test_a.py::test_1"
	building := slices.Concat(begins(), starts(1, 5, "kernel", "compile"))
	nobody := []string{"on the screen -, lines: not known", "at the address -"}
	for name, c := range map[string]struct{ log, want []string }{
		"the test has written nothing": {append(pytest(), test+" "), []string{"on the screen " + test + ", lines: 0", "at the address " + test}},
		"words behind the name of the test": {
			append(pytest(), test+"[RED] warming up", "warm"),
			[]string{"on the screen " + test + "[RED], lines: 2", "at the address " + test + "[RED]", "warming up", "warm"},
		},
		"a test that builds": {
			slices.Concat(pytest(), []string{test + " "}, building),
			append([]string{fmt.Sprintf("on the screen %s, lines: %d", test, len(building)), "at the address " + test}, building...),
		},
		"a session that names no test":          {append(pytest(), "checks/test_a.py .", "who wrote this?"), append(nobody, "not known")},
		"one test is over and the next not on":  {append(pytest(), test+" ", "up", "PASSED [ 50%]"), nobody},
		"the session has not counted its tests": {pytest()[:2], nobody},
		"no session has begun":                  {pytest()[:1], nobody},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				console := h.mock.Run("apple", orchard).Console
				console.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"check","kind":"test"}]}]}`)
				console.Step(console.Stage(console.Branch("apple"), "check (apple)", "rig1"), c.log...)
				h.start()
				s := h.watch("run:apple/1")
				h.wait()

				same(t, "the test that is on", printed(h, s, "apple", "1"), map[string][]string{"apple.check": c.want})
			})
		})
	}
}

func TestOnlyATestRunThatGoesOnHasItsOutput(t *testing.T) {
	inHouse(t, func(h *house) {
		h.whole("apple", orchard)
		pear := h.bakes("pear", orchard)
		check, _ := testsOn(pear.run, "rig1")
		goesOn := outputAt("pear", "1", "pear.check")
		h.start()
		h.wait()

		same(t, "status of a test run that goes on", h.status(goesOn), http.StatusOK)
		for what, address := range map[string]string{
			"a test run of the past":             outputAt("apple", "1", "apple.check"),
			"a test run that has not started":    outputAt("pear", "1", "apple.check"),
			"a build":                            outputAt("pear", "1", "apple.compile"),
			"a part nobody knows":                outputAt("pear", "1", "nobody"),
			"a run nobody knows":                 outputAt("pear", "9", "pear.check"),
			"a run that no number can stand for": outputAt("pear", "x", "pear.check"),
		} {
			same(t, "status of "+what, h.status(address), http.StatusNotFound)
		}

		pear.run.Console.End(check)
		h.wait()
		same(t, "status of a test run that has ended in a run that goes on", h.status(goesOn), http.StatusNotFound)
	})
}
