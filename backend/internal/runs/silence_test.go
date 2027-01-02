package runs

import (
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

func TestWhatHasWrittenNothingForHalfAnHourIsSilent(t *testing.T) {
	const limit = 30 * time.Minute
	begins := func(c *mock.Console, lane int) { c.Stage(lane, "compile", "bigbox") }
	works := func(c *mock.Console, lane int) { c.Step(c.Stage(lane, "compile", "bigbox"), mock.Bitbake(false)...) }
	checks := func(c *mock.Console, lane int) {
		c.Step(c.Stage(lane, "check", "rig"), pytest("checks/quick/test_a.py::test_a ")...)
	}
	for name, row := range map[string]struct {
		happens func(c *mock.Console, lane int)
		// after is how long after the last output of the lane Souschef is asked, or after its start when it has none.
		after time.Duration
		want  map[string]bool
	}{
		"a build that has written nothing, a second too early": {begins, limit - time.Second, map[string]bool{"apple.compile": false}},
		"a build that has written nothing, at the time":        {begins, limit, map[string]bool{"apple.compile": true}},
		"a build, a second too early":                          {works, limit - time.Second, map[string]bool{"apple.compile": false}},
		"a build, at the time":                                 {works, limit, map[string]bool{"apple.compile": true}},
		"a build, later":                                       {works, 2 * limit, map[string]bool{"apple.compile": true}},
		"a test run, a second too early":                       {checks, limit - time.Second, map[string]bool{"apple.check": false}},
		"a test run, at the time":                              {checks, limit, map[string]bool{"apple.check": true}},
		"a test run, later":                                    {checks, 2 * limit, map[string]bool{"apple.check": true}},
		"what has ended, and what has not started": {func(c *mock.Console, lane int) {
			c.Plan(lanes)
			c.End(bake(c, lane, "compile"))
			c.Stage(c.Branch("pear"), "compile", "") // it waits for a machine
		}, 2 * limit, map[string]bool{
			"apple.compile": false, "apple.unit": false, "apple.soak": false, "pear.compile": false, "pear.unit": false, "pear.soak": false,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			m := mock.Empty()
			r := m.Past("orchard", "", mock.Start)
			row.happens(r.Console, r.Console.Branch("apple"))
			from := source(t, m)
			from.At = last(Read(from).Run) + console.Time(row.after.Milliseconds())

			got := map[string]bool{}
			run := Read(from).Run
			for _, b := range run.Builds {
				got[b.Key] = b.Silent
			}
			for _, x := range run.Tests {
				got[x.Key] = x.Silent
			}
			same(t, "what is silent", got, row.want)
		})
	}
}

// last is when a part of a run wrote something last, or began.
func last(r boundary.Run) console.Time {
	out := console.Time(0)
	for _, b := range r.Builds {
		out = max(out, b.StartedAt, b.LastOutputAt)
	}
	for _, x := range r.Tests {
		out = max(out, x.StartedAt, x.LastOutputAt)
	}
	return out
}

func TestOneSilentPartStandsOutBesideOneThatWrites(t *testing.T) {
	m := mock.Empty()
	r := m.Past("orchard", "", mock.Start)
	apple, pear := r.Console.Branch("apple"), r.Console.Branch("pear")
	bakes := r.Console.Step(r.Console.Stage(apple, "compile", "bigbox"), mock.Bitbake(false)...)
	checks := r.Console.Step(r.Console.Stage(pear, "check", "rig"), pytest("checks/quick/test_a.py::test_a ")...)
	for range 30 * 60 { // a line a second
		r.Console.Line(checks, "still at it")
	}
	// silent says of the build and of the test run whether it is, at the moment of the last line of either.
	silent := func() []bool {
		from := source(t, m)
		from.At = last(Read(from).Run)
		run := Read(from).Run
		return []bool{only(t, run.Builds).Silent, only(t, run.Tests).Silent}
	}

	before := silent()
	r.Console.Line(bakes, "NOTE: the oven is hot")
	after := silent()

	same(t, "the build and the test run are silent", before, []bool{true, false})
	same(t, "they are, once the build has written again", after, []bool{false, false})
}
