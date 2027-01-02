package runs

import (
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	shared "github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// placed declares a build that needs the label big, and two test runs that need the label rig.
const placed = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"big"},` +
	`{"id":"unit","kind":"test","runs_on":"rig"},{"id":"soak","kind":"test","runs_on":"rig"}]}]}`

// held says what holds a part: the kind, then the parts or machines, and Jenkins' words in quotes.
func held(p boundary.Part) string {
	h := p.Holder
	if h == nil {
		return "nothing"
	}
	out := append([]string{string(h.Kind)}, h.Parts...)
	for _, m := range h.Machines {
		switch {
		case m.Offline:
			out = append(out, m.Name+" offline")
		default:
			out = append(out, m.Name+" used by "+shared.OrDash(m.Job)+" "+shared.OrDash(m.Run)+" "+shared.OrDash(m.Part))
		}
	}
	if h.Text != "" {
		out = append(out, `"`+h.Text+`"`)
	}
	return strings.Join(out, ", ")
}

// holders reads the only run of a mock, with what Jenkins says of its machines and its queue.
func holders(t *testing.T, happens func(c *mock.Console, apple int), machines []Machine, queue []Waiting) map[string]string {
	t.Helper()
	m := mock.Empty()
	r := m.Past("orchard", "", mock.Start)
	happens(r.Console, r.Console.Branch("apple"))
	from := source(t, m)
	from.Machines, from.Queue = machines, queue
	return parts(t, Read(from).Run, held)
}

func TestWhatHoldsAPartThatHasNotStarted(t *testing.T) {
	busy := Machine{Name: "bigbox", Labels: []string{"big"}, Busy: true, Job: "pear", Run: "4", Part: "apple.compile"}
	free := Machine{Name: "smallbox", Labels: []string{"big"}}
	off := Machine{Name: "rig1", Labels: []string{"rig"}, Offline: true}
	tested := Machine{Name: "rig2", Labels: []string{"rig"}, Busy: true, Job: "pear", Run: "5", Part: "apple.unit"}
	nobody := Machine{Name: "rig3", Labels: []string{"rig"}, Busy: true}
	waits := func(c *mock.Console, apple int) { c.Plan(placed); c.Stage(apple, "compile (apple)", "") }
	built := func(c *mock.Console, apple int) { c.Plan(placed); c.End(bake(c, apple, "compile (apple)")) }
	words := []Waiting{{Label: "compile (apple)", Why: "Waiting for a machine"}}
	for name, c := range map[string]struct {
		happens  func(c *mock.Console, apple int)
		machines []Machine
		queue    []Waiting
		want     map[string]string
	}{
		"a build, by a machine that another run uses": {waits, []Machine{busy, off}, words, map[string]string{
			"apple.compile": `machine, bigbox used by pear 4 apple.compile, "Waiting for a machine"`, "apple.unit": "part, apple.compile", "apple.soak": "part, apple.unit",
		}},
		"a test run, by machines that another run uses, that is off, and whose run is not known": {built, []Machine{nobody, off, tested, busy}, nil, map[string]string{
			"apple.compile": "nothing", "apple.unit": "machine, rig3 used by - - -, rig1 offline, rig2 used by pear 5 apple.unit", "apple.soak": "part, apple.unit",
		}},
		"Jenkins, where a machine is free": {waits, []Machine{busy, free}, words, map[string]string{
			"apple.compile": `jenkins, "Waiting for a machine"`, "apple.unit": "part, apple.compile", "apple.soak": "part, apple.unit",
		}},
		"Jenkins, where no machine has the label": {waits, []Machine{off}, nil, map[string]string{
			"apple.compile": "jenkins", "apple.unit": "part, apple.compile", "apple.soak": "part, apple.unit",
		}},
		"a machine that the plan calls by its name": {func(c *mock.Console, _ int) {
			c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"bigbox"}]}]}`)
		}, []Machine{busy}, nil, map[string]string{"apple.compile": "machine, bigbox used by pear 4 apple.compile"}},
		"Jenkins, where the plan names no machine": {func(c *mock.Console, apple int) {
			c.Plan(plan)
			c.Stage(apple, "compile (apple)", "")
		}, []Machine{busy}, words, map[string]string{
			"apple.compile": `jenkins, "Waiting for a machine"`, "apple.unit_checks": "part, apple.compile", "apple.soak": "part, apple.unit_checks",
		}},
		"Jenkins, where there is no plan": {func(c *mock.Console, apple int) { c.Stage(apple, "compile (apple)", "") },
			[]Machine{busy}, words, map[string]string{"apple.compile": `jenkins, "Waiting for a machine"`}},
		"every step that it follows and that has not ended": {func(c *mock.Console, apple int) {
			c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"fetch","kind":"build"},{"id":"compile","kind":"build"},{"id":"lint","kind":"test","after":["fetch"]},` +
				`{"id":"soak","kind":"test","after":["fetch","compile","lint"]}]}]}`)
			c.End(bake(c, apple, "fetch (apple)"))
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.Bitbake(false)...)
		}, nil, nil, map[string]string{
			"apple.fetch": "nothing", "apple.compile": "nothing", "apple.lint": "jenkins", "apple.soak": "part, apple.compile, apple.lint",
		}},
		"after a test run that failed, like any other": {func(c *mock.Console, apple int) {
			built(c, apple)
			unit := c.Stage(apple, "unit (apple)", "rig2")
			c.Fail(c.Step(unit, failing()...), 1)
			c.End(unit)
		}, []Machine{off}, nil, map[string]string{"apple.compile": "nothing", "apple.unit": "nothing", "apple.soak": "machine, rig1 offline"}},
		"nothing, after a build that failed": {func(c *mock.Console, apple int) {
			c.Plan(placed)
			compile := c.Stage(apple, "compile (apple)", "bigbox")
			c.Fail(c.Step(compile, burnt(true)...), 1)
			c.End(compile)
		}, []Machine{off}, nil, map[string]string{"apple.compile": "nothing", "apple.unit": "nothing", "apple.soak": "nothing"}},
		"nothing, after a build that was stopped": {func(c *mock.Console, apple int) {
			c.Plan(placed)
			compile := c.Stage(apple, "compile (apple)", "bigbox")
			c.Abort(c.Step(compile, mock.Bitbake(false)...))
			c.End(compile)
		}, []Machine{off}, nil, map[string]string{"apple.compile": "nothing", "apple.unit": "nothing", "apple.soak": "nothing"}},
	} {
		t.Run(name, func(t *testing.T) {
			same(t, "what holds each part", holders(t, c.happens, c.machines, c.queue), c.want)
		})
	}
}

func TestWhoseWordsJenkinsQueueHolds(t *testing.T) {
	for name, c := range map[string]struct {
		queue []Waiting
		want  string
	}{
		"its stage's":                             {[]Waiting{{"compile (pear)", "theirs"}, {"compile (apple)", "its own"}}, `jenkins, "its own"`},
		"its branch's":                            {[]Waiting{{"pear", "theirs"}, {"apple", "its own"}}, `jenkins, "its own"`},
		"its stage's before its branch's":         {[]Waiting{{"apple", "the branch's"}, {"compile (apple)", "its own"}}, `jenkins, "its own"`},
		"another lane's":                          {[]Waiting{{"pear", "theirs"}}, "jenkins"},
		"the only ones, without a label":          {[]Waiting{{"", "its own"}}, `jenkins, "its own"`},
		"two without a label":                     {[]Waiting{{"", "one"}, {"", "other"}}, "jenkins"},
		"two of one label":                        {[]Waiting{{"apple", "one"}, {"apple", "other"}}, "jenkins"},
		"one without a label, and another lane's": {[]Waiting{{"", "one"}, {"pear", "theirs"}}, "jenkins"},
	} {
		t.Run(name, func(t *testing.T) {
			got := holders(t, func(c *mock.Console, apple int) {
				c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"}]}]}`)
				c.Stage(apple, "compile (apple)", "")
			}, nil, c.queue)

			same(t, "what holds the build", got["apple.compile"], c.want)
		})
	}
}

// An item without a label can be of any lane, so it is taken only where nobody else can be meant.
func TestWordsThatNameNoLane(t *testing.T) {
	const two = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"big"}]},` +
		`{"lane":"pear","steps":[{"id":"compile","kind":"build","runs_on":"big"},{"id":"unit","kind":"test","runs_on":"rig"}]}]}`
	machines := []Machine{{Name: "bigbox", Labels: []string{"big"}, Offline: true}, {Name: "rig1", Labels: []string{"rig"}}}
	for name, c := range map[string]struct {
		pear func(c *mock.Console, pear int)
		want map[string]string
	}{
		"another lane waits for a machine that is free": {func(c *mock.Console, pear int) { c.End(bake(c, pear, "compile (pear)")) }, map[string]string{
			"apple.compile": "machine, bigbox offline", "pear.compile": "nothing", "pear.unit": "jenkins",
		}},
		"another lane waits for the same machine": {func(*mock.Console, int) {}, map[string]string{
			"apple.compile": "machine, bigbox offline", "pear.compile": "machine, bigbox offline", "pear.unit": "part, pear.compile",
		}},
		"all that waits in another lane waits for a part": {func(c *mock.Console, pear int) {
			c.Step(c.Stage(pear, "compile (pear)", "bigbox"), mock.Bitbake(false)...)
		}, map[string]string{
			"apple.compile": `machine, bigbox offline, "Waiting for a machine"`, "pear.compile": "nothing", "pear.unit": "part, pear.compile",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			got := holders(t, func(console *mock.Console, _ int) {
				console.Plan(two)
				c.pear(console, console.Branch("pear"))
			}, machines, []Waiting{{Why: "Waiting for a machine"}})

			same(t, "what holds each part", got, c.want)
		})
	}
}
