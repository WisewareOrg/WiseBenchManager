package runs

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/steps"
	shared "github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

const (
	opens = "===== test session starts ====="
	// plan declares three parts for one lane, and a step that is none.
	plan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"pack","kind":"other"},` +
		`{"id":"unit_checks","kind":"test"},{"id":"soak","kind":"test"}]}]}`
	// lanes declares a build and two test runs for each of two lanes.
	lanes = `{"lanes":[{"lane":"apple","steps":[` + three + `]},{"lane":"pear","steps":[` + three + `]}]}`
	three = `{"id":"compile","kind":"build"},{"id":"unit","kind":"test"},{"id":"soak","kind":"test"}`
)

// source is all that Souschef reads of the only run of the job orchard, asked of the mock as Souschef asks Jenkins.
func source(t *testing.T, m *mock.Mock) Source {
	t.Helper()
	get := func(path string) []byte {
		request := httptest.NewRequest(http.MethodGet, "/jenkins/job/orchard/1/"+path, nil)
		request.SetBasicAuth("reader", "secret")
		answer := httptest.NewRecorder()
		m.ServeHTTP(answer, request)
		if answer.Code != http.StatusOK {
			return []byte("{}")
		}
		return answer.Body.Bytes()
	}
	read := func(path string, into any) {
		if err := json.Unmarshal(get(path), into); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	from := Source{Job: "orchard", Run: "1", Console: console.New(), Report: &steps.Report{}}
	var described struct{ Stages []Reported }
	read("api/json", &from.Build)
	read("testReport/api/json", from.Report)
	read("wfapi/describe", &described)
	for i, s := range described.Stages {
		if s.BrokeOff() {
			read("execution/node/"+s.ID+"/wfapi/describe", &described.Stages[i])
		}
	}
	from.Reported = described.Stages
	// A chunk can end within a line, but never within Jenkins' markup.
	text := string(get("logText/progressiveHtml"))
	cut := max(0, strings.Index(text, "nning on"))
	from.Console.Read(text[:cut])
	from.Console.Read(text[cut:])
	return from
}

// told reads a run that does what happens says; it goes on unless that ends it.
func told(t *testing.T, happens func(r *mock.Run)) boundary.Run {
	t.Helper()
	m := mock.Empty()
	happens(m.Past("orchard", "https://git.example/orchard.git", mock.Start))
	return Read(source(t, m)).Run
}

// parts says something of each part of a run, by the name that the part goes by.
func parts(t *testing.T, r boundary.Run, say func(p boundary.Part) string) map[string]string {
	t.Helper()
	out := map[string]string{}
	add := func(p boundary.Part) {
		if _, taken := out[p.Key]; taken {
			t.Errorf("two parts go by %s", p.Key)
		}
		out[p.Key] = say(p)
	}
	for _, b := range r.Builds {
		add(b.Part)
	}
	for _, x := range r.Tests {
		add(x.Part)
	}
	return out
}

// states is how the run and each part of it stand.
func states(t *testing.T, r boundary.Run) map[string]string {
	t.Helper()
	out := parts(t, r, func(p boundary.Part) string { return string(p.State) })
	out["run"] = string(r.State)
	return out
}

// results lists the results of each test run in their order, each as "<test> <outcome>" with its reason after that; nil where
// there are none.
func results(r boundary.Run) map[string][]string {
	out := map[string][]string{}
	for _, x := range r.Tests {
		out[x.Key] = nil
		for _, result := range x.Results {
			line := result.Test + " " + string(result.Outcome)
			if result.Reason != nil {
				line += ": " + *result.Reason
			}
			out[x.Key] = append(out[x.Key], line)
		}
	}
	return out
}

// only is the one item of a list.
func only[T any](t *testing.T, list []T) T {
	t.Helper()
	if len(list) != 1 {
		t.Fatalf("there are %d of them, want one: %+v", len(list), list)
	}
	return list[0]
}

var same = shared.Same

// bake runs BitBake to its end in a stage of a lane, and gives the stage.
func bake(c *mock.Console, lane int, stage string) int {
	s := c.Stage(lane, stage, "bigbox")
	c.Step(s, mock.Bitbake(true)...)
	return s
}

// burnt is the output of a BitBake call in which a task failed; one that goes on has not closed yet.
func burnt(over bool) []string {
	out := append(mock.Bitbake(false), "ERROR: kernel-6.1-r0 do_compile: the oven is cold", "NOTE: recipe kernel-6.1-r0: task do_compile: Failed")
	if over {
		out = append(out, "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and 1 failed.")
	}
	return out
}

// pytest is the output of a pytest session after the lines before it.
func pytest(lines ...string) []string {
	return append([]string{"+ pytest -v checks/quick", opens}, lines...)
}

func passing() []string {
	return pytest("collecting ... collected 1 item", "checks/quick/test_a.py::test_a PASSED [100%]", "===== 1 passed in 1.00s =====")
}

func failing() []string {
	return pytest("collecting ... collected 1 item", "checks/quick/test_a.py::test_a FAILED [100%]", "===== 1 failed in 1.00s =====")
}

func TestHowEverythingEnded(t *testing.T) {
	for name, row := range map[string]struct {
		plan    string
		happens func(r *mock.Run, c *mock.Console, apple int)
		want    map[string]string
	}{
		"all passed": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Step(c.Stage(apple, "unit (apple)", "bigbox"), passing()...)
			c.Step(c.Stage(apple, "soak (apple)", "rig"), passing()...)
			r.End("SUCCESS")
		}, map[string]string{"run": "passed", "apple.compile": "passed", "apple.unit_checks": "passed", "apple.soak": "passed"}},

		"Jenkins calls the run unstable though every part passed": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Step(c.Stage(apple, "unit (apple)", "bigbox"), passing()...)
			c.Step(c.Stage(apple, "soak (apple)", "rig"), passing()...)
			r.End("UNSTABLE")
		}, map[string]string{"run": "failed", "apple.compile": "passed", "apple.unit_checks": "passed", "apple.soak": "passed"}},

		"a build failed": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Fail(c.Step(c.Stage(apple, "compile (apple)", "bigbox"), burnt(true)...), 1)
			r.End("FAILURE")
		}, map[string]string{"run": "failed", "apple.compile": "failed", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a test run failed, and Jenkins skipped the stage after it": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Fail(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), failing()...), 1)
			c.Skip(apple, "soak (apple)", "earlier failure(s)")
			r.End("FAILURE")
		}, map[string]string{"run": "failed", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "notrun"}},

		"a build was stopped": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Abort(c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.Bitbake(false)...))
			r.End("ABORTED")
		}, map[string]string{"run": "stopped", "apple.compile": "stopped", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a test run was stopped": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Abort(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), pytest("checks/quick/test_a.py::test_a ")...))
			r.End("ABORTED")
		}, map[string]string{"run": "stopped", "apple.compile": "passed", "apple.unit_checks": "stopped", "apple.soak": "notrun"}},

		"the run failed before anything began": {plan, func(r *mock.Run, _ *mock.Console, _ int) { r.End("FAILURE") },
			map[string]string{"run": "failed", "apple.compile": "notrun", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"Jenkins calls the run a success though a test failed": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Catch(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), failing()...))
			c.Step(c.Stage(apple, "soak (apple)", "rig"), passing()...)
			r.End("SUCCESS")
		}, map[string]string{"run": "failed", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "passed"}},

		"the run was stopped after a test had failed": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Catch(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), failing()...))
			c.Abort(c.Step(c.Stage(apple, "soak (apple)", "rig"), pytest("checks/quick/test_a.py::test_a ")...))
			r.End("ABORTED")
		}, map[string]string{"run": "failed", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "stopped"}},

		"a build was stopped after a step in it had failed": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Abort(c.Step(c.Stage(apple, "compile (apple)", "bigbox"), burnt(false)...))
			r.End("ABORTED")
		}, map[string]string{"run": "failed", "apple.compile": "failed", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a build goes on after a step in it has failed": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), burnt(false)...)
		}, map[string]string{"run": "running", "apple.compile": "running", "apple.unit_checks": "waiting", "apple.soak": "waiting"}},

		"a test run goes on after a test in it has failed": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Step(c.Stage(apple, "unit (apple)", "bigbox"), pytest("checks/quick/test_a.py::test_a FAILED [ 50%]")...)
		}, map[string]string{"run": "running", "apple.compile": "passed", "apple.unit_checks": "running", "apple.soak": "waiting"}},

		"Jenkins gives no result": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Step(c.Stage(apple, "unit (apple)", "bigbox"), passing()...)
			c.Step(c.Stage(apple, "soak (apple)", "rig"), passing()...)
			r.End("")
		}, map[string]string{"run": "unknown", "apple.compile": "passed", "apple.unit_checks": "passed", "apple.soak": "passed"}},

		"a build broke down before BitBake, and one step after it still ran": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			compile := c.Stage(apple, "compile (apple)", "bigbox")
			c.Fail(c.Step(compile, "+ just build", "error: recipe `build` failed on line 49 with exit code 2"), 2)
			c.Step(compile, "+ tar czf records.tar.gz records")
			r.End("FAILURE")
		}, map[string]string{"run": "failed", "apple.compile": "failed", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a step of a build failed and the pipeline caught it": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Catch(c.Step(bake(c, apple, "compile (apple)"), "+ push"))
			c.Step(c.Stage(apple, "unit (apple)", "bigbox"), passing()...)
			c.Step(c.Stage(apple, "soak (apple)", "rig"), passing()...)
			r.End("SUCCESS")
		}, map[string]string{"run": "passed", "apple.compile": "passed", "apple.unit_checks": "passed", "apple.soak": "passed"}},

		"BitBake ended without its closing line": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.Bitbake(false)...)
			r.End("SUCCESS")
		}, map[string]string{"run": "passed", "apple.compile": "stopped", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"test runs broke down before pytest, and after it": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Fail(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), "+ uv sync"), 2)
			c.Fail(c.Step(c.Stage(apple, "soak (apple)", "rig"), passing()...), 1)
			r.End("FAILURE")
		}, map[string]string{"run": "failed", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "failed"}},

		"a test run was stopped before pytest, and one could not read its tests": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Abort(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), "+ uv sync"))
			c.Step(c.Stage(apple, "soak (apple)", "rig"), pytest("collected 0 items / 2 errors", "===== 2 errors in 1.00s =====")...)
			r.End("ABORTED")
		}, map[string]string{"run": "failed", "apple.compile": "passed", "apple.unit_checks": "stopped", "apple.soak": "failed"}},

		"pytest without a closing line, once with a report and once without": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			unit := c.Stage(apple, "unit (apple)", "bigbox")
			c.Step(unit, pytest("checks/quick/test_a.py::test_a PASSED [100%]")...)
			c.Step(c.Stage(apple, "soak (apple)", "rig"), pytest()...)
			r.Report(mock.Suite{In: []int{unit, apple}, Cases: []mock.Case{{Class: "checks.quick.test_a", Name: "test_a", Status: "PASSED"}}})
			r.End("SUCCESS")
		}, map[string]string{"run": "passed", "apple.compile": "passed", "apple.unit_checks": "passed", "apple.soak": "unknown"}},

		"a stage was stopped while it waited for its machine": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Abort(c.Stage(apple, "compile (apple)", ""))
			r.End("ABORTED")
		}, map[string]string{"run": "stopped", "apple.compile": "notrun", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a stage failed before its first step": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Fail(c.Stage(apple, "compile (apple)", "bigbox"), 1)
			r.End("FAILURE")
		}, map[string]string{"run": "failed", "apple.compile": "failed", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a stage was stopped, and Jenkins names no step": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			unit := c.Stage(apple, "unit (apple)", "bigbox")
			c.Step(unit, pytest("checks/quick/test_a.py::test_a ")...)
			c.Abort(unit)
			r.End("ABORTED")
		}, map[string]string{"run": "stopped", "apple.compile": "passed", "apple.unit_checks": "stopped", "apple.soak": "notrun"}},

		"Jenkins says nothing of any stage": {plan, func(r *mock.Run, c *mock.Console, apple int) {
			c.Omit(bake(c, apple, "compile (apple)"))
			unit := c.Stage(apple, "unit (apple)", "bigbox")
			c.Step(unit, passing()...)
			c.Omit(unit)
			r.End("SUCCESS")
		}, map[string]string{"run": "passed", "apple.compile": "unknown", "apple.unit_checks": "passed", "apple.soak": "notrun"}},

		"a build fails in the stage of a test run that passes": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			stage := c.Stage(apple, "image (apple)", "bigbox")
			c.Fail(c.Step(stage, burnt(true)...), 1)
			c.Step(stage, passing()...)
			c.End(stage)
		}, map[string]string{"run": "running", "apple.compile": "failed", "apple.unit_checks": "passed", "apple.soak": "waiting"}},

		"a test run fails in the stage of a build that passes": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			stage := bake(c, apple, "image (apple)")
			c.Fail(c.Step(stage, failing()...), 1)
			c.End(stage)
		}, map[string]string{"run": "running", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "waiting"}},

		"a step after BitBake is still the build's": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			c.Step(bake(c, apple, "image (apple)"), "+ pack")
		}, map[string]string{"run": "running", "apple.compile": "running", "apple.unit_checks": "waiting", "apple.soak": "waiting"}},

		"a step after BitBake that fails is the build's failure": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			stage := bake(c, apple, "image (apple)")
			c.Fail(c.Step(stage, "+ pack"), 2)
			c.End(stage)
		}, map[string]string{"run": "running", "apple.compile": "failed", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a build failed in one lane while another goes on": {lanes, func(_ *mock.Run, c *mock.Console, apple int) {
			compile := c.Stage(apple, "compile (apple)", "bigbox")
			c.Fail(c.Step(compile, burnt(true)...), 1)
			c.End(compile)
			c.Step(c.Stage(c.Branch("pear"), "compile (pear)", "bigbox"), mock.Bitbake(false)...)
		}, map[string]string{
			"run": "running", "apple.compile": "failed", "apple.unit": "notrun", "apple.soak": "notrun",
			"pear.compile": "running", "pear.unit": "waiting", "pear.soak": "waiting",
		}},

		"a build was stopped, and its run goes on": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			compile := c.Stage(apple, "compile (apple)", "bigbox")
			c.Abort(c.Step(compile, mock.Bitbake(false)...))
			c.End(compile)
		}, map[string]string{"run": "running", "apple.compile": "stopped", "apple.unit_checks": "notrun", "apple.soak": "notrun"}},

		"a test run failed, and its branch goes on": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			unit := c.Stage(apple, "unit (apple)", "bigbox")
			c.Fail(c.Step(unit, failing()...), 1)
			c.End(unit)
		}, map[string]string{"run": "running", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "waiting"}},

		"a test run failed, and its branch has closed": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.Fail(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), failing()...), 1)
			c.End(apple)
		}, map[string]string{"run": "running", "apple.compile": "passed", "apple.unit_checks": "failed", "apple.soak": "notrun"}},

		"the run opens the branch of a lane once more": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			bake(c, apple, "compile (apple)")
			c.End(apple)
			c.Branch("apple")
		}, map[string]string{"run": "running", "apple.compile": "passed", "apple.unit_checks": "waiting", "apple.soak": "waiting"}},

		"Jenkins ended a stage before it began": {plan, func(_ *mock.Run, c *mock.Console, apple int) {
			c.End(c.Stage(apple, "compile (apple)", ""))
		}, map[string]string{"run": "running", "apple.compile": "waiting", "apple.unit_checks": "waiting", "apple.soak": "waiting"}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				r.Console.Plan(row.plan)
				row.happens(r, r.Console, r.Console.Branch("apple"))
			})

			same(t, "states", states(t, run), row.want)
		})
	}
}

func TestTheNamesOfTheParts(t *testing.T) {
	declared := map[string]string{
		"apple.compile": `"Compile" on apple`, "apple.unit_checks": `"Unit checks" on apple`, "apple.soak": `"Soak" on apple`,
	}
	for name, row := range map[string]struct {
		happens func(r *mock.Run, c *mock.Console)
		want    map[string]string
	}{
		"parts of a plan, before they start": {func(_ *mock.Run, c *mock.Console) { c.Plan(plan) }, declared},

		"a plan that names one lane twice, with the same step": {func(_ *mock.Run, c *mock.Console) {
			const lane = `{"lane":"apple","steps":[{"id":"compile","kind":"build"}]}`
			c.Plan(`{"lanes":[` + lane + "," + lane + `]}`)
		}, map[string]string{"apple.compile": `"Compile" on apple`, "apple.compile~2": `"Compile" on apple`}},

		"the same parts, once they have started": {func(_ *mock.Run, c *mock.Console) {
			c.Plan(plan)
			apple := c.Branch("apple")
			bake(c, apple, "image (apple)")
			c.Step(c.Stage(apple, "quick (apple)", "bigbox"), passing()...)
			c.Step(c.Stage(apple, "slow (apple)", "rig"), passing()...)
		}, declared},

		"a step that ran a command before pytest": {func(_ *mock.Run, c *mock.Console) {
			c.Step(c.Stage(c.Branch("apple"), "check (apple)", "rig"), append([]string{"+ cd checks"}, passing()...)...)
		}, map[string]string{"apple.check": `"Quick tests" on apple`}},

		"two calls of BitBake in one step": {func(_ *mock.Run, c *mock.Console) {
			c.Plan(plan)
			c.Step(c.Stage(c.Branch("apple"), "compile (apple)", "bigbox"), append(mock.Bitbake(true), mock.Bitbake(true)...)...)
		}, declared},

		"parts that the plan does not name": {func(_ *mock.Run, c *mock.Console) {
			c.Plan(plan)
			apple := c.Branch("apple")
			for range 2 {
				bake(c, apple, "compile (apple)")
			}
			for range 3 {
				c.Step(c.Stage(apple, "extra (apple)", "bigbox"), passing()...)
			}
		}, map[string]string{
			"apple.compile": `"Compile" on apple`, "apple.unit_checks": `"Unit checks" on apple`, "apple.soak": `"Soak" on apple`,
			"apple.compile~2": `"Build" on apple`, "apple.extra": `"Quick tests" on apple`,
		}},

		"two builds for one machine, without a plan": {func(_ *mock.Run, c *mock.Console) {
			apple := c.Branch("apple")
			bake(c, apple, "image (apple)")
			bake(c, apple, "debug image (apple)")
		}, map[string]string{"apple.image": `"Build" on apple`, "apple.debug_image": `"Build" on apple`}},

		"a build and two sessions in one stage": {func(_ *mock.Run, c *mock.Console) {
			image := bake(c, c.Branch("apple"), "image (apple)")
			c.Step(image, passing()...)
			c.Step(image, passing()...)
		}, map[string]string{
			"apple.image": `"Build" on apple`, "apple.image~2": `"Quick tests" on apple`, "apple.image~3": `"Quick tests" on apple`,
		}},

		"a build after a session in one stage": {func(_ *mock.Run, c *mock.Console) {
			check := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(check, passing()...)
			c.Step(check, mock.Bitbake(true)...)
		}, map[string]string{"apple.check": `"Quick tests" on apple`, "apple.check~2": `"Build" on apple`}},

		"a build inside a test": {func(_ *mock.Run, c *mock.Console) {
			c.Step(c.Stage(c.Branch("pear"), "soak (pear)", "rig"), testThatBuilds("")...)
		}, map[string]string{"pear.soak": `"Quick tests" on pear`, "pear.soak.build": `"Build" on pear`}},

		"neither a plan nor branches": {func(_ *mock.Run, c *mock.Console) {
			bake(c, 0, "bake")
			c.Step(c.Stage(0, "check", "bigbox"), passing()...)
		}, map[string]string{"-.bake": `"Build" on apple`, "-.check": `"Quick tests" on apple`}},

		"nothing that names a kind of machine but the machine": {func(_ *mock.Run, c *mock.Console) {
			c.Step(c.Stage(0, "first", "bigbox"), "+ ls")
			c.Step(c.Stage(0, "second", "bigbox"), "+ make")
		}, map[string]string{"-.first": `"Build" on bigbox`, "-.second": `"Second" on bigbox`}},

		"two kinds of machine, and nothing that says which one the tests ran on": {func(_ *mock.Run, c *mock.Console) {
			c.Plan(`{"lanes":[{"lane":"apple","steps":[]},{"lane":"pear","steps":[]}]}`)
			bake(c, 0, "bake")
			c.Step(c.Stage(0, "check", "bigbox"), passing()...)
		}, map[string]string{"-.bake": `"Build" on apple`, "-.check": `"Quick tests" on bigbox`}},

		"nothing that names a kind of machine at all": {func(_ *mock.Run, c *mock.Console) {
			c.Step(c.Stage(0, "check", ""), passing()...)
		}, map[string]string{"-.check": `"Quick tests" on -`}},

		"a stage that one branch skips and another runs": {func(_ *mock.Run, c *mock.Console) {
			bake(c, c.Branch("apple"), "compile")
			c.Skip(c.Branch("pear"), "compile", "when conditional")
		}, map[string]string{"apple.compile": `"Build" on apple`}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) { row.happens(r, r.Console) })

			same(t, "parts", parts(t, run, func(p boundary.Part) string {
				return fmt.Sprintf("%q on %s", p.Label, shared.OrDash(p.Machine))
			}), row.want)
		})
	}
}

// tasks is the output of a BitBake call in which a task of some recipes ended as given, or is still on where that is empty.
func tasks(name, end string, recipes ...string) []string {
	out := mock.Bitbake(false)
	for _, recipe := range recipes {
		line := "NOTE: recipe " + recipe + "-1.0-r0: task do_" + name + ": "
		out = append(out, line+"Started")
		if end != "" {
			out = append(out, line+end)
		}
	}
	return out
}

func imaged(recipes ...string) []string { return tasks("rootfs", "Succeeded", recipes...) }

func TestWhatABuildMakes(t *testing.T) {
	const makes = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","label":"Compile it","makes":[` +
		`{"name":"orchard-image","image":true,"files":["out/*.img"]},{"name":"orchard-sdk","image":false}]},` +
		`{"id":"debug","kind":"build","makes":[{"name":"debug-image","image":true}]},{"id":"tools","kind":"build","label":"Tools"}]}]}`
	compile := func(prints ...string) func(c *mock.Console, apple int) {
		return func(c *mock.Console, apple int) { c.Step(c.Stage(apple, "compile (apple)", "bigbox"), prints...) }
	}
	for name, row := range map[string]struct {
		plan    string
		happens func(c *mock.Console, apple int)
		want    map[string][]string
	}{
		"before any build has started": {makes, func(*mock.Console, int) {}, map[string][]string{
			"apple.compile": {"orchard-image, an image", "orchard-sdk"}, "apple.debug": {"debug-image, an image"}, "apple.tools": {"Tools"},
		}},
		"builds that ran": {makes, func(c *mock.Console, apple int) {
			compile(imaged("other-image")...)(c, apple)
			compile(mock.Bitbake(true)...)(c, apple)
			compile(imaged("tool-image")...)(c, apple)
		}, map[string][]string{
			"apple.compile": {"orchard-image, an image", "orchard-sdk"}, "apple.debug": {"debug-image, an image"}, "apple.tools": {"tool-image, an image"},
		}},
		"images that no plan names": {"", compile(slices.Concat(imaged("orchard-image", "debug-image"), imaged("orchard-image"))...), map[string][]string{
			"apple.compile": {"orchard-image, an image", "debug-image, an image"},
		}},
		"an image that did not come about": {"", compile(tasks("rootfs", "Failed", "orchard-image")...),
			map[string][]string{"apple.compile": {"orchard-image, an image"}}},
		"an image that is being put together": {"", compile(tasks("rootfs", "", "orchard-image")...),
			map[string][]string{"apple.compile": {"orchard-image, an image"}}},
		"an image of which only the last steps ran": {"", compile(tasks("image_complete", "Succeeded", "orchard-image")...),
			map[string][]string{"apple.compile": {"orchard-image, an image"}}},
		"an image that was written anew": {"", compile(tasks("image", "Succeeded", "orchard-image")...),
			map[string][]string{"apple.compile": {"orchard-image, an image"}}},
		"an image that came from the caches": {"", compile(tasks("image_complete_setscene", "Succeeded", "orchard-image")...),
			map[string][]string{"apple.compile": {"Build"}}},
		"a step whose name only begins like one of an image": {"", compile(tasks("imagery", "Succeeded", "atlas")...),
			map[string][]string{"apple.compile": {"Build"}}},
		"a plan that says it makes nothing": {`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[]}]}]}`,
			compile(imaged("orchard-image")...), map[string][]string{"apple.compile": {}}},
		"a plan that names one twice, and one without a name": {`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[` +
			`{"name":"orchard-image","image":true},{"image":true},{"name":"orchard-image"}]}]}]}`,
			compile(imaged("orchard-image")...), map[string][]string{"apple.compile": {"orchard-image, an image"}}},
		"nothing that names a product": {"", compile(mock.Bitbake(true)...), map[string][]string{"apple.compile": {"Build"}}},
		"a test that builds an image": {"", func(c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "check (apple)", "rig"), slices.Concat(pytest("checks/quick/test_a.py::test_build "), imaged("orchard-image"), []string{"PASSED [100%]"})...)
		}, map[string][]string{"apple.check.build": {"orchard-image, an image"}}},
		"a test that builds something else": {"", func(c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "check (apple)", "rig"), testThatBuilds("")...)
		}, map[string][]string{"apple.check.build": {}}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				if row.plan != "" {
					r.Console.Plan(row.plan)
				}
				row.happens(r.Console, r.Console.Branch("apple"))
			})

			got := map[string][]string{}
			for _, b := range run.Builds {
				got[b.Key] = []string{}
				for _, p := range b.Products {
					if p.Image {
						p.Name += ", an image"
					}
					got[b.Key] = append(got[b.Key], p.Name)
				}
			}
			same(t, "products", got, row.want)
		})
	}
}

func TestWhichFilesAreImages(t *testing.T) {
	paths := []string{"out/apple.img", "out/apple.bundle", "out/apple.img.sum", "out/deep/apple.img", "out/apple.sdk", "records/apple.tar.gz"}
	makes := func(products string) string {
		return `{"lanes":[{"lane":"pear","steps":[{"id":"compile","kind":"build"}]},{"lane":"apple","steps":[{"id":"check","kind":"test"},` +
			`{"id":"compile","kind":"build","makes":[` + products + `]}]}]}`
	}
	const image, other, unknown = "an image", "no image", "not known"
	for name, c := range map[string]struct {
		plan string
		// first is what the image file and the bundle are, and rest what the others are.
		first, rest string
	}{
		"those of every product, whether its contents are recorded or not": {
			makes(`{"name":"bundle","image":false,"files":["out/*.bundle"]},{"name":"orchard-image","image":true,"files":["nowhere/*","out/*.img"]}`), image, other,
		},
		"none where no product has files":  {makes(`{"name":"orchard-image","image":true}`), other, other},
		"none by a pattern that is broken": {makes(`{"name":"orchard-image","image":true,"files":["out/[*.img"]}`), other, other},
		"none where nothing is made":       {makes(""), other, other},
		"a plan that does not say":         {lanes, unknown, unknown},
		"no plan":                          {"", unknown, unknown},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				if c.plan != "" {
					r.Console.Plan(c.plan)
				}
				for _, path := range paths {
					r.Keep(path, []byte("x"))
				}
				r.End("SUCCESS")
			})

			got, want := map[string]string{}, map[string]string{}
			for _, f := range run.Files {
				got[f.Path] = unknown
				if f.Image != nil {
					got[f.Path] = map[bool]string{true: image, false: other}[*f.Image]
				}
			}
			for _, path := range paths {
				want[path] = c.rest
			}
			want[paths[0]], want[paths[1]] = c.first, c.first
			same(t, "files", got, want)
		})
	}
}

// testThatBuilds is a session whose first test calls BitBake twice and passes, and whose second one fails. It breaks off
// at the first line that holds until, unless that is empty.
func testThatBuilds(until string) []string {
	out := slices.Concat(pytest("collecting ... collected 2 items", "checks/quick/test_a.py::test_build "), mock.Bitbake(true),
		[]string{"between the calls"}, mock.Bitbake(true),
		[]string{"PASSED [ 50%]", "checks/quick/test_a.py::test_boot FAILED [100%]", "===== 1 failed, 1 passed in 9.00s ====="})
	if at := slices.IndexFunc(out, func(l string) bool { return until != "" && strings.Contains(l, until) }); at >= 0 {
		return out[:at+1]
	}
	return out
}

func TestABuildInsideATest(t *testing.T) {
	second := append(testThatBuilds("between the calls"), mock.Bitbake(false)...)
	for name, c := range map[string]struct {
		prints []string
		over   bool
		want   map[string]string
	}{
		"a test that builds twice, and a later test that fails": {testThatBuilds(""), true,
			map[string]string{"run": "running", "apple.soak": "failed", "apple.soak.build": "passed"}},
		"the same test between its calls": {testThatBuilds("between the calls"), false,
			map[string]string{"run": "running", "apple.soak": "running", "apple.soak.build": "passed"}},
		"the same test in its second call": {second, false,
			map[string]string{"run": "running", "apple.soak": "running", "apple.soak.build": "running"}},
		"two tests that build": {slices.Concat(pytest("checks/quick/test_a.py::test_build "), mock.Bitbake(true),
			[]string{"PASSED [ 50%]", "checks/quick/test_a.py::test_again "}, burnt(true),
			[]string{"PASSED [100%]", "===== 2 passed in 9.00s ====="}), true,
			map[string]string{"run": "running", "apple.soak": "passed", "apple.soak.build": "passed", "apple.soak.build~2": "failed"}},
		"a session that names no tests": {slices.Concat(pytest(), mock.Bitbake(true), mock.Bitbake(true),
			[]string{"checks/quick/test_a.py .. [100%]", "===== 2 passed in 9.00s ====="}), true,
			map[string]string{"run": "running", "apple.soak": "passed", "apple.soak.build": "passed"}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				soak := r.Console.Stage(r.Console.Branch("apple"), "soak (apple)", "rig")
				r.Console.Step(soak, c.prints...)
				if c.over {
					r.Console.End(soak)
				}
			})

			same(t, "states", states(t, run), c.want)
			for _, b := range run.Builds {
				if began := only(t, run.Tests).StartedAt; b.StartedAt <= began {
					t.Errorf("%s started at %d, want it after its test run, which started at %d", b.Key, b.StartedAt, began)
				}
				same(t, "the test run that holds "+b.Key, shared.OrDash(b.Inside), "apple.soak")
				same(t, "waits of "+b.Key, b.Waits, []boundary.Wait{})
			}
		})
	}
}

func TestABuildEndsWhenTheTestsOfItsStageStart(t *testing.T) {
	run := told(t, func(r *mock.Run) {
		stage := bake(r.Console, r.Console.Branch("apple"), "image (apple)")
		r.Console.Step(stage, "+ pack", "packing", "packed")
		r.Console.Step(stage, pytest("===== 1 passed in 1.00s =====")...)
		r.Console.Step(stage, mock.Bitbake(true)...)
	})

	tests := only(t, run.Tests)
	if len(run.Builds) != 2 {
		t.Fatalf("there are %d builds, want one before the tests and one after them", len(run.Builds))
	}
	build, later := run.Builds[0], run.Builds[1]
	same(t, "state of the build", build.State, boundary.PartStatePassed)
	same(t, "end of the build, against the start of the tests", build.EndedAt, tests.StartedAt)
	if packed := *build.DurationMs; packed <= int64(len(mock.Bitbake(true)))*1000 {
		t.Errorf("the build lasted %d ms, which leaves out the step after BitBake", packed)
	}
	if later.StartedAt <= tests.EndedAt {
		t.Errorf("the build after the tests started at %d, want it after their end at %d", later.StartedAt, tests.EndedAt)
	}
}

func TestABuildStartsWhenItHasItsMachine(t *testing.T) {
	happens := func(gets bool) boundary.Run {
		return told(t, func(r *mock.Run) {
			c := r.Console
			c.Plan(plan)
			apple, pear := c.Branch("apple"), c.Branch("pear")
			compile := c.Stage(apple, "compile (apple)", "")
			c.Step(c.Stage(pear, "compile (pear)", "bigbox"), make([]string, 30)...)
			if gets {
				c.On(compile, "bigbox")
				c.Step(compile, mock.Bitbake(false)...)
			}
		})
	}
	started := func(r boundary.Run) map[string]string {
		return parts(t, r, func(p boundary.Part) string {
			if p.StartedAt == 0 {
				return string(p.State)
			}
			return fmt.Sprintf("%s, half a minute after the run: %t", p.State, int64(p.StartedAt)-r.StartedAt > 30_000)
		})
	}

	waits, runs := started(happens(false)), started(happens(true))

	same(t, "a build whose stage has no machine yet", waits["apple.compile"], "waiting")
	same(t, "the build once it has one", runs["apple.compile"], "running, half a minute after the run: true")
}

func TestEachResultGoesToTheTestRunItCameFrom(t *testing.T) {
	quiet := func(file, dot, counts string) []string {
		return []string{"+ pytest -q checks", opens, file + " " + dot + " [100%]", "===== " + counts + " in 1.00s ====="}
	}
	suite := func(stage int, class, status string) mock.Suite {
		return mock.Suite{In: []int{stage}, Cases: []mock.Case{{Class: class, Name: "test_x", Status: status}}}
	}
	for name, row := range map[string]struct {
		happens func(r *mock.Run, c *mock.Console)
		want    map[string][]string
	}{
		"two machines with the same tests": {func(r *mock.Run, c *mock.Console) {
			apple := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(apple, quiet("checks/test_a.py", ".", "1 passed")...)
			pear := c.Stage(c.Branch("pear"), "check (pear)", "bigbox")
			c.Step(pear, quiet("checks/test_a.py", "s", "1 skipped")...)
			r.Report(suite(pear, "checks.test_a", "SKIPPED"), suite(apple, "checks.test_a", "PASSED"))
		}, map[string][]string{"apple.check": {"checks/test_a.py::test_x passed"}, "pear.check": {"checks/test_a.py::test_x skipped"}}},
		"two sessions in one stage": {func(r *mock.Run, c *mock.Console) {
			check := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(check, quiet("checks/test_a.py", ".", "1 passed")...)
			c.Step(check, quiet("checks/test_b.py", "s", "1 skipped")...)
			r.Report(suite(check, "checks.test_b", "SKIPPED"), suite(check, "checks.test_a", "PASSED"))
		}, map[string][]string{"apple.check": {"checks/test_a.py::test_x passed"}, "apple.check~2": {"checks/test_b.py::test_x skipped"}}},
		"a test run without the output of pytest": {func(r *mock.Run, c *mock.Console) {
			c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"check","kind":"test"}]}]}`)
			check := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(check, "+ make check")
			r.Report(suite(check, "Orchard", "PASSED"))
		}, map[string][]string{"apple.check": {"Orchard::test_x passed"}}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				row.happens(r, r.Console)
				r.End("SUCCESS")
			})

			same(t, "results", results(run), row.want)
			for _, x := range run.Tests {
				same(t, "state of "+x.Key, x.State, boundary.PartStatePassed)
			}
		})
	}
}

func TestTheResultsOfATestRun(t *testing.T) {
	const file = "checks/quick/test_a.py"
	each := pytest("collecting ... collected 8 items / 1 deselected / 7 selected", file+"::test_ok PASSED [ 14%]", file+"::TestA::test_error[X-1] ERROR [ 28%]",
		file+"::test_skip SKIPPED (no ladder) [ 42%]", file+"::test_bad FAILED [ 57%]", file+"::test_xfail XFAIL [ 71%]", file+"::test_xpass XPASS [ 85%]")
	inOrder := []string{
		file + "::test_ok passed", file + "::TestA::test_error[X-1] error", file + "::test_skip skipped", file + "::test_bad failed",
		file + "::test_xfail skipped", file + "::test_xpass passed",
	}
	fails := func(r *mock.Run, step int) {
		r.Console.Fail(step, 1)
		r.End("FAILURE")
	}
	passes := func(r *mock.Run, _ int) { r.End("SUCCESS") }
	even, odd := "_ _ _ _ ", "_ _ _ _ _" // pytest writes it between two frames of a trace
	for name, c := range map[string]struct {
		prints []string
		report []mock.Case
		// ends is nil for a run that goes on.
		ends func(r *mock.Run, step int)
		// total is how many tests there are, or a dash where nobody knows; empty where a row does not ask.
		total string
		want  []string
	}{
		"each kind, in a run that has ended": {
			prints: append(slices.Clone(each), file+"::test_last PASSED [100%]", "===== 1 failed, 2 passed, 1 skipped, 1 deselected, 1 xfailed, 1 xpassed, 1 error in 9.00s ====="),
			ends:   fails, total: "7", want: append(slices.Clone(inOrder), file+"::test_last passed"),
		},
		"each kind, while the last test is on": {
			prints: append(slices.Clone(each), file+"::test_last "), total: "7", want: append(slices.Clone(inOrder), file+"::test_last running"),
		},
		"a run cut short": {
			prints: append(slices.Clone(each), file+"::test_last "),
			ends:   func(r *mock.Run, step int) { r.Console.Abort(step); r.End("ABORTED") },
			total:  "7", want: append(slices.Clone(inOrder), file+"::test_last unfinished"),
		},
		"no results at all": {prints: pytest(), ends: fails, total: "-"},
		"dots, of which pytest names the failures alone": {
			prints: pytest("collected 3 items", file+" .F. [100%]", "===== FAILURES =====", "_____ test_bad _____", "E   it fell",
				"===== short test summary info =====", "FAILED "+file+"::test_bad - it fell", "===== 1 failed, 2 passed in 1.00s ====="),
			ends: fails, total: "3", want: []string{file + "::test_bad failed: E   it fell"},
		},
		"dots alone": {
			prints: pytest("collected 3 items", file+" ... [100%]", "===== 3 passed in 1.00s ====="), ends: passes, total: "3",
		},
		"a failure that only a heading names": {
			prints: pytest("collected 2 items", file+" .F [100%]", "===== FAILURES =====", "_____ TestA.test_b _____", "E   it fell",
				"===== 1 failed, 1 passed in 1.00s ====="),
			total: "2", want: []string{"TestA::test_b failed: E   it fell"},
		},
		"the same, and the report names it too": {
			prints: pytest("collected 1 item", file+" F [100%]", "===== FAILURES =====", "_____ TestA.test_b _____", "E   it fell", "===== 1 failed in 1.00s ====="),
			report: []mock.Case{{Class: "checks.quick.test_a.TestA", Name: "test_b", Status: "FAILED"}},
			ends:   fails, total: "1", want: []string{file + "::TestA::test_b failed: E   it fell"},
		},
		"a trace with lines of an even and an odd width between its frames": {
			prints: pytest("collecting ... collected 1 item", file+"::test_b FAILED [100%]", "===== FAILURES =====", "_____ test_b _____",
				"    climb()", even, "    reach()", odd, "E   it fell", "===== 1 failed in 1.00s ====="),
			total: "1", want: []string{file + "::test_b failed:     climb()\n" + even + "\n    reach()\n" + odd + "\nE   it fell"},
		},
		"a test that the report holds twice, as it failed and then stopped on an error while it cleared up": {
			prints: pytest("collected 1 item", file+" FE [100%]", "===== 1 failed, 1 error in 1.00s ====="),
			report: []mock.Case{
				{Class: "checks.quick.test_a", Name: "test_x", Status: "FAILED", Details: "it fell"},
				{Class: "checks.quick.test_a", Name: "test_x", Status: "FAILED", Details: "the rig is still on"},
			},
			ends: fails, total: "1", want: []string{file + "::test_x failed: it fell"},
		},
		"a report with tests that the console lost": {
			prints: pytest(file+"::test_x PASSED [ 50%]", "===== 1 failed, 1 passed in 1.00s ====="),
			report: []mock.Case{
				{Class: "checks.quick.test_a", Name: "test_x", Status: "PASSED"},
				{Class: "checks.quick.test_a.TestA", Name: "test_lost", Status: "REGRESSION", Details: "it fell"},
				{Class: "checks.quick.test_a.TestA", Name: "test_mended", Status: "FIXED"},
			},
			ends: fails, total: "3",
			want: []string{file + "::test_x passed", file + "::TestA::test_lost failed: it fell", file + "::TestA::test_mended passed"},
		},
		"a report, and a session that says nothing of its end": {
			prints: pytest(file + "::test_x PASSED"),
			report: []mock.Case{
				{Class: "checks.quick.test_a", Name: "test_x", Status: "PASSED"}, {Class: "checks.quick.test_a", Name: "test_y", Status: "PASSED"},
			},
			ends: passes, total: "2", want: []string{file + "::test_x passed", file + "::test_y passed"},
		},
		"a test whose brackets do not close is no test": {prints: pytest(file + "::test_x[a[b]"), total: "-"},
		"a test that says nothing of its end before the next begins": {
			prints: pytest(file+"::test_x ", file+"::test_y PASSED"), total: "-", want: []string{file + "::test_x error", file + "::test_y passed"},
		},
		"a test that passes and then stops on an error while it clears up": {
			prints: pytest(file+"::test_x PASSED [ 50%]", file+"::test_x ERROR [ 50%]", file+"::test_y PASSED [100%]"),
			total:  "-", want: []string{file + "::test_x error", file + "::test_y passed"},
		},
		"a file that cannot be read is no test": {
			prints: pytest("collected 0 items / 1 error", "===== ERRORS =====", "_____ ERROR collecting "+file+" _____", "E   no such module", "===== 1 error in 1.00s ====="),
		},
		"a summary of another kind holds no tests": {
			prints: pytest(file+"::test_x PASSED", "===== warnings summary =====", file+"::test_z PASSED"), total: "-", want: []string{file + "::test_x passed"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
				step := r.Console.Step(check, c.prints...)
				if c.report != nil {
					r.Report(mock.Suite{In: []int{check}, Cases: c.report})
				}
				if c.ends != nil {
					c.ends(r, step)
				}
			})

			same(t, "results", results(run), map[string][]string{"apple.check": c.want})
			if c.total != "" {
				same(t, "how many tests there are", shared.OrDash(only(t, run.Tests).Total), c.total)
			}
		})
	}
}

func TestWhatIsSaidOfAResult(t *testing.T) {
	const file = "checks/quick/test_a.py"
	// Each line is a second after the one before it, and the stage writes the first.
	ran := pytest(file+"::test_ok ", "warming up", "PASSED [ 25%]", file+"::TestA::test_bad[X-1] ", "FAILED [ 50%]")
	cut := append(slices.Clone(ran), file+"::test_mute ", file+"::test_last ")
	soFar := []string{
		file + " | test_ok | from 4 s | 2000 ms", file + " | TestA::test_bad[X-1] | from 7 s | 1000 ms",
		file + " | test_mute | from 9 s | - ms", file + " | test_last | from 10 s | - ms",
	}
	for name, c := range map[string]struct {
		prints []string
		report []mock.Case
		// ends is empty for a run that goes on.
		ends string
		want []string
	}{
		"a run that goes on": {cut, nil, "", soFar},
		"a run cut short":    {cut, nil, "ABORTED", soFar},
		"a run that has ended, with a report": {
			append(slices.Clone(ran), "===== FAILURES =====", "_____ TestB.test_lost _____", "E   it fell", "===== 2 failed, 2 passed in 1.00s ====="),
			[]mock.Case{{Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED", Seconds: 1.5}, {Class: "checks.quick.test_a", Name: "test_told", Status: "PASSED", Seconds: 3}},
			"FAILURE", []string{
				file + " | test_ok | from 4 s | 1500 ms", file + " | test_told | from - s | 3000 ms",
				file + " | TestA::test_bad[X-1] | from 7 s | 1000 ms", " | TestB::test_lost | from - s | - ms",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
				r.Console.Step(check, c.prints...)
				r.Report(mock.Suite{In: []int{check}, Cases: c.report})
				if c.ends != "" {
					r.End(c.ends)
				}
			})

			results := only(t, run.Tests).Results
			slices.SortFunc(results, func(a, b boundary.Result) int { return cmp.Compare(a.Order, b.Order) })
			var got []string
			for _, x := range results {
				from := "-"
				if x.StartedAt != 0 {
					from = fmt.Sprint((int64(x.StartedAt) - mock.Start.UnixMilli()) / 1000)
				}
				got = append(got, fmt.Sprintf("%s | %s | from %s s | %s ms", x.File, x.Name, from, shared.OrDash(x.Ms)))
			}
			same(t, "file, name, start and length of each test in the order they ran", got, c.want)
		})
	}
}

func TestTheReasonOfEachFailure(t *testing.T) {
	const file = "checks/quick/test_a.py"
	var long []string
	for n := range 250 {
		long = append(long, fmt.Sprintf("E   line %d", n))
	}
	prints := slices.Concat(
		pytest("collecting ... collected 8 items", file+"::test_skip SKIPPED (no ladder) [ 10%]", file+"::test_details FAILED [ 20%]", file+"::test_trace ERROR [ 40%]", file+"::test_long FAILED [ 60%]",
			file+"::test_silent FAILED [ 80%]", file+"::test_ok PASSED [ 90%]", file+"::TestA::test_setup ERROR [ 95%]", file+"::test_brackets[x] FAILED [100%]",
			"===== ERRORS =====", "_____ ERROR at setup of TestA.test_setup _____", "E   no rig",
			"===== FAILURES =====", "_____ test_brackets[x] _____", "E   ['scp', '-S']", "_____ test_details _____",
			"E   what the console has of it", "_____ test_long _____"), long,
		[]string{"===== short test summary info =====", "FAILED " + file + "::test_long - line 0", "FAILED " + file + "::test_brackets[x] - ExecutionError: ['scp', '-S']",
			"===== 4 failed, 1 passed, 1 skipped, 2 errors in 9.00s ====="})

	run := told(t, func(r *mock.Run) {
		check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
		r.Console.Fail(r.Console.Step(check, prints...), 1)
		of := func(name, details, trace string) mock.Case {
			return mock.Case{Class: "checks.quick.test_a", Name: name, Status: "FAILED", Details: details, Trace: trace}
		}
		r.Report(mock.Suite{In: []int{check}, Cases: []mock.Case{
			of("test_details", "took 61.2 s\nallowed are 60 s", "far\naway"), of("test_trace", "", "in the setup:\nno rig"),
			of("test_long", "", ""), of("test_silent", "", ""), {Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED"},
			{Class: "checks.quick.test_a", Name: "test_skip", Status: "SKIPPED"},
		}})
		r.End("FAILURE")
	})

	got := map[string]string{}
	for _, x := range only(t, run.Tests).Results {
		got[x.Name+" "+string(x.Outcome)] = shared.OrDash(x.Reason)
	}
	want := map[string]string{
		"test_details failed": "took 61.2 s\nallowed are 60 s", "test_trace error": "in the setup:\nno rig",
		"test_long failed": strings.Join(long, "\n"), "test_silent failed": "-", "test_ok passed": "-",
		"TestA::test_setup error": "E   no rig", "test_brackets[x] failed": "E   ['scp', '-S']",
		"test_skip skipped": "-", // only a failure has a reason
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		same(t, "reason of "+name, got[name], want[name])
	}
	same(t, "number of results", len(got), len(want))
}

func TestTheValuesThatATestMeasured(t *testing.T) {
	for name, c := range map[string]struct {
		properties map[string]string
		want       []string
	}{
		"with a largest, beside facts that have no limit": {
			map[string]string{"back_s": "28.7", "back_s_max": "60", "requirement": "REQ-011", "uptime_s": "15.07", "runs": "3", "kernel": "6.12.124-v8"},
			[]string{"back 28.7 s, max 60 by REQ-011"},
		},
		"with a smallest": {
			map[string]string{"free_mb": "120", "free_mb_min": "100.5", "requirement": "REQ-012"}, []string{"free 120 MB, min 100.5 by REQ-012"},
		},
		"with both, from one requirement": {
			map[string]string{"back_s": "41.5", "back_s_max": "60", "back_s_min": "1", "requirement": "REQ-012"},
			[]string{"back 41.5 s, max 60 by REQ-012, min 1 by REQ-012"},
		},
		"with both, from two requirements": {
			map[string]string{
				"back_s": "41.5", "back_s_max": "60", "back_s_max_requirement": "REQ-013", "back_s_min": "1",
				"cold_s": "50", "cold_s_max": "70", "cold_s_min": "2", "cold_s_min_requirement": "REQ-014", "requirement": "REQ-012",
			},
			[]string{"back 41.5 s, max 60 by REQ-013, min 1 by REQ-012", "cold 50 s, max 70 by REQ-012, min 2 by REQ-014"},
		},
		"with a limit whose requirement was not recorded": {
			map[string]string{"load": "2", "load_min": "-3.5", "other_max_requirement": "REQ-012"}, []string{"load 2 -, min -3.5 by -"},
		},
		"two that share a requirement, by their names": {
			map[string]string{"b": "2", "b_max": "0", "a": "1", "a_max": "3", "requirement": "REQ-012"},
			[]string{"a 1 -, max 3 by REQ-012", "b 2 -, max 0 by REQ-012"},
		},
		"two whose properties are in another order than their names": {
			map[string]string{"back_late": "1", "back_late_max": "3", "back_s": "2", "back_s_max": "4"}, []string{"back 2 s, max 4 by -", "back late 1 -, max 3 by -"},
		},
		"with an empty requirement": {
			map[string]string{"back_s": "2", "back_s_max": "4", "back_s_max_requirement": "", "back_s_min": "1", "requirement": ""}, []string{"back 2 s, max 4 by -, min 1 by -"},
		},
		"with every ending of a name": {
			map[string]string{
				"growth_mb": "4", "growth_mb_max": "20", "longest_off_s": "9", "longest_off_s_max": "10", "peak_use": "0.5", "peak_use_max": "0.9",
				"speed_kmh": "7", "speed_kmh_max": "8", "stalls": "0", "stalls_max": "0",
			},
			[]string{
				"growth 4 MB, max 20 by -", "longest off 9 s, max 10 by -", "peak use 0.5 -, max 0.9 by -", "speed kmh 7 -, max 8 by -", "stalls 0 -, max 0 by -",
			},
		},
		"with a limit that is no finite number": {
			map[string]string{
				"a_s": "1", "a_s_max": "inf", "b_s": "2", "b_s_max": "nan", "c_s": "3", "c_s_max": "None", "d_s": "4", "d_s_max": "-inf", "d_s_min": "2",
				"requirement": "REQ-012",
			},
			[]string{"a 1 s", "b 2 s", "c 3 s", "d 4 s, min 2 by REQ-012"},
		},
		"beside what is no finite number or is not there": {
			map[string]string{
				"a_s": "None", "a_s_max": "60", "b_s": "inf", "b_s_max": "60", "c_s": "nan", "c_s_max": "60", "d_s": "fast", "d_s_max": "60",
				"e_s": "", "e_s_max": "60", "f_s": "5", "f_s_max": "60", "g_s_max": "60",
			},
			[]string{"f 5 s, max 60 by -"},
		},
		"none, by a test of a requirement": {map[string]string{"requirement": "REQ-012"}, nil},
		"none":                             {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
				r.Console.Step(check, passing()...)
				r.Report(mock.Suite{In: []int{check}, Cases: []mock.Case{{Class: "checks.quick.test_a", Name: "test_a", Status: "PASSED", Properties: c.properties}}})
				r.End("SUCCESS")
			})

			result := only(t, only(t, run.Tests).Results)

			var got []string
			for _, v := range result.Values {
				line := fmt.Sprintf("%s %v %s", v.Name, v.Value, shared.OrDash(v.Unit))
				for _, l := range v.Limits {
					line += fmt.Sprintf(", %s %v by %s", l.Kind, l.Bound, shared.OrDash(l.Requirement))
				}
				got = append(got, line)
				if v.Limits == nil {
					t.Errorf("the limits of %s are not a list", v.Name)
				}
			}
			same(t, "values", got, c.want)
			same(t, "requirement", shared.OrDash(result.Requirement), cmp.Or(c.properties["requirement"], "-"))
			if result.Values == nil {
				t.Error("the values are not a list")
			}
		})
	}
}

func TestTheCommitOfEachPart(t *testing.T) {
	const climbs, reaches, marked = "feat: a ladder", "fix: a longer ladder", `fix: "the" <b>top</b> & all &amp; "more"`
	older, newer := strings.Repeat("a", 40), strings.Repeat("c", 40)
	first, second, unnamed := older+" "+climbs, newer+" "+reaches, older+" -"
	// prints is a test run that says something before its first test.
	prints := func(lines ...string) []string {
		return slices.Concat(pytest("collecting ... collected 1 item"), lines, []string{"checks/quick/test_a.py::test_a PASSED [100%]", "===== 1 passed in 1.00s ====="})
	}
	for name, row := range map[string]struct {
		happens func(r *mock.Run, c *mock.Console, apple int)
		want    map[string]string
	}{
		"the branch gained a commit after the run had started, and the run goes back to its own, which it read the pipeline from": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, older, climbs)
			c.Checkout(apple, newer, reaches)
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.BuiltFrom(older)...)
			c.Step(c.Stage(apple, "check (apple)", "rig"), passing()...)
		}, map[string]string{"run": first, "apple.compile": first, "apple.check": first}},
		"a build that failed before BitBake named its layers": {func(r *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Checkout(apple, older, climbs)
			c.Fail(c.Step(c.Stage(apple, "compile (apple)", "bigbox"), "+ just build"), 2)
			r.End("FAILURE")
		}, map[string]string{"run": first, "apple.compile": first}},
		"a test that builds something else": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, older, climbs)
			c.Checkout(0, newer, reaches)
			check := c.Stage(apple, "check (apple)", "rig")
			c.Step(check, slices.Concat(pytest("checks/quick/test_a.py::test_build "), mock.BuiltFrom(newer), []string{"PASSED [100%]", "===== 1 passed in 9.00s ====="})...)
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.BuiltFrom(older)...)
		}, map[string]string{"run": first, "apple.check": first, "apple.check.build": second, "apple.compile": first}},
		"a test that builds, and nothing names the commit of the image it runs on": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "check (apple)", "rig"), slices.Concat(pytest("checks/quick/test_a.py::test_build "), mock.BuiltFrom(newer), []string{"PASSED [100%]", "===== 1 passed in 9.00s ====="})...)
		}, map[string]string{"run": second, "apple.check": "-", "apple.check.build": second}},
		"a run that only tests, and each of its test runs prints the commit of its image": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "check (apple)", "rig"), prints("board_commit="+older)...)
			c.Step(c.Stage(c.Branch("pear"), "check (pear)", "rig"), prints("board_commit="+newer)...)
		}, map[string]string{"run": unnamed, "apple.check": unnamed, "pear.check": second}},
		"a test run that prints two commits": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "check (apple)", "rig"), prints("board_commit="+newer, "board_commit="+older)...)
		}, map[string]string{"run": unnamed, "apple.check": unnamed}},
		"a test run that prints the commit in its first test, right behind the name of that": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "check (apple)", "rig"), pytest("collecting ... collected 1 item", "checks/quick/test_a.py::test_a board_commit="+older, "PASSED [100%]",
				"===== 1 passed in 1.00s =====")...)
		}, map[string]string{"run": unnamed, "apple.check": unnamed}},
		"a test run that prints a commit cut short, and one behind other words": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "check (apple)", "rig"), pytest("collecting ... collected 1 item", "board_commit="+older[:39], "the board says board_commit="+older,
				"checks/quick/test_a.py::test_a it says board_commit="+older, "PASSED [100%]", "===== 1 passed in 1.00s =====")...)
		}, map[string]string{"run": "-", "apple.check": "-"}},
		"a test run that prints another commit than the run built its image from": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.BuiltFrom(newer)...)
			c.Step(c.Stage(apple, "check (apple)", "rig"), prints("board_commit="+older)...)
		}, map[string]string{"run": second, "apple.compile": second, "apple.check": second}},
		"a run that only tests, and nothing names the commit of the image": {func(r *mock.Run, c *mock.Console, apple int) {
			c.Checkout(0, newer, reaches)
			c.Step(c.Stage(apple, "check (apple)", "rig"), passing()...)
			r.End("SUCCESS")
		}, map[string]string{"run": "-", "apple.check": "-"}},
		"a run that failed before it had fetched the source": {func(r *mock.Run, c *mock.Console, apple int) {
			c.Fail(c.Step(c.Stage(apple, "compile (apple)", "bigbox"), "+ git fetch"), 128)
			r.End("FAILURE")
		}, map[string]string{"run": "-", "apple.compile": "-"}},
		"a run that checked nothing out, and BitBake names a commit": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.BuiltFrom(older)...)
		}, map[string]string{"run": "-", "apple.compile": "-"}},
		"a build that the plan names and the run skipped": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Plan(mock.BakePlan)
			c.Checkout(0, newer, reaches)
			c.Skip(apple, "compile (apple)", "when conditional")
			c.Step(c.Stage(apple, "check (apple)", "rig"), prints("board_commit="+older)...)
		}, map[string]string{"run": unnamed, "apple.compile": "-", "apple.check": unnamed}},
		"a message of several lines": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(apple, older, climbs+"\n\nIt reaches the top\nof every tree.")
			bake(c, apple, "compile (apple)")
		}, map[string]string{"run": first, "apple.compile": first}},
		"a message with characters that mean something on a page": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Checkout(apple, older, marked)
			bake(c, apple, "compile (apple)")
		}, map[string]string{"run": older + " " + marked, "apple.compile": older + " " + marked}},
		"two lanes that check out different commits at once": {func(_ *mock.Run, c *mock.Console, apple int) {
			pear := c.Branch("pear")
			one, other := c.Step(apple), c.Step(pear)
			c.Line(one, "Checking out Revision "+older+" (detached)")
			c.Line(other, "Checking out Revision "+newer+" (detached)")
			c.Line(one, `Commit message: "`+climbs+`"`)
			c.Line(other, `Commit message: "`+reaches+`"`)
			bake(c, apple, "compile (apple)")
			bake(c, pear, "compile (pear)")
		}, map[string]string{"run": first, "apple.compile": first, "pear.compile": second}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) { row.happens(r, r.Console, r.Console.Branch("apple")) })

			both := func(c *boundary.Commit) string {
				if c == nil {
					return "-"
				}
				return c.ID + " " + shared.OrDash(c.Message)
			}
			got := parts(t, run, func(p boundary.Part) string { return both(p.Commit) })
			got["run"] = both(run.Commit)
			same(t, "commits with their messages", got, row.want)
		})
	}
}

func TestTheWarningsOfABuild(t *testing.T) {
	const odd, hot, closes = "lib-1.0-r0 do_package: odd file", "the oven is hot", "NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and "
	// call is a call of BitBake that says something and comes to an end.
	call := func(end string, says ...string) []string {
		return slices.Concat([]string{"Loading cache...done.", `BB_VERSION           = "2.8.1"`}, says, []string{closes + end})
	}
	const passes, fails = "all succeeded.", "1 failed."
	compile := func(prints []string) func(r *mock.Run, c *mock.Console, apple int) {
		return func(r *mock.Run, c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), prints...)
			r.End("SUCCESS")
		}
	}
	for name, row := range map[string]struct {
		happens func(r *mock.Run, c *mock.Console, apple int)
		// want has the warnings of each build, each with how often it came; nil where they are not known.
		want map[string][]string
	}{
		"none":               {compile(call(passes)), map[string][]string{"apple.compile": {}}},
		"one":                {compile(call(passes, "WARNING: "+hot)), map[string][]string{"apple.compile": {"1 " + hot}}},
		"one that came back": {compile(call(passes, "WARNING: "+odd, "WARNING: "+hot, "WARNING: "+odd, "WARNING: "+odd)), map[string][]string{"apple.compile": {"3 " + odd, "1 " + hot}}},
		"one over several lines": {
			compile(call(passes, "WARNING: lib-1.0-r0 do_compile: two things:", "  the first", "the second", "NOTE: Executing Tasks", "no part of it")),
			map[string][]string{"apple.compile": {"1 lib-1.0-r0 do_compile: two things:\n  the first\nthe second"}},
		},
		"the same words about two pieces of software": {
			compile(call(passes, "WARNING: "+odd, "WARNING: app-2-r0 do_package: odd file")),
			map[string][]string{"apple.compile": {"1 " + odd, "1 app-2-r0 do_package: odd file"}},
		},
		"one with the progress of BitBake right behind it": {
			compile(slices.Concat([]string{"+ just build", "WARNING: " + hot}, call(passes))), map[string][]string{"apple.compile": {"1 " + hot}},
		},
		"two before BitBake says what it builds, where the build is stopped": {func(r *mock.Run, c *mock.Console, apple int) {
			c.Abort(c.Step(c.Stage(apple, "compile (apple)", "bigbox"), "+ just build", "WARNING: "+hot, "WARNING: "+odd))
			r.End("ABORTED")
		}, map[string][]string{"apple.compile": {"1 " + hot, "1 " + odd}}},
		"in two calls, of which the second fails": {func(r *mock.Run, c *mock.Console, apple int) {
			stage := c.Stage(apple, "compile (apple)", "bigbox")
			c.Step(stage, call(passes, "WARNING: "+hot, "WARNING: "+odd)...)
			c.Fail(c.Step(stage, call(fails, "WARNING: the door is open", "WARNING: "+hot)...), 1)
			r.End("FAILURE")
		}, map[string][]string{"apple.compile": {"2 " + hot, "1 " + odd, "1 the door is open"}}},
		"through a tool that wraps BitBake": {func(r *mock.Run, c *mock.Console, apple int) {
			step := c.Step(c.Stage(apple, "compile (apple)", "bigbox"), "+ just build")
			for _, l := range call(passes, "WARNING: lib-1.0-r0 do_compile: two things:", "the first", "WARNING: "+hot) {
				c.Line(step, "2030-01-02 03:04:15 - INFO     - "+l)
			}
			r.End("SUCCESS")
		}, map[string][]string{"apple.compile": {"1 lib-1.0-r0 do_compile: two things:\nthe first", "1 " + hot}}},
		"beside those of a test and of another lane": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Step(c.Stage(c.Branch("pear"), "compile (pear)", "bigbox"), call(passes, "WARNING: of the pear")...)
			stage := c.Stage(apple, "compile (apple)", "bigbox")
			c.Step(stage, call(passes, "WARNING: of the apple")...)
			c.Step(stage, slices.Concat(pytest("collecting ... collected 2 items", "checks/quick/test_a.py::test_build "), call(passes, "WARNING: of the build inside"),
				[]string{"PASSED [ 50%]", "checks/quick/test_a.py::test_boot ", "WARNING: of the test", "PASSED [100%]", "===== 2 passed in 9.00s ====="})...)
		}, map[string][]string{"pear.compile": {"1 of the pear"}, "apple.compile": {"1 of the apple"}, "apple.compile~2.build": {"1 of the build inside"}}},
		"of a build that goes on": {func(_ *mock.Run, c *mock.Console, apple int) {
			c.Step(c.Stage(apple, "compile (apple)", "bigbox"), mock.Bitbake(false)...)
		}, map[string][]string{"apple.compile": {"1 the oven is <hot>"}}},
		"of a build that has not started": {func(_ *mock.Run, c *mock.Console, _ int) { c.Plan(plan) }, map[string][]string{"apple.compile": nil}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) { row.happens(r, r.Console, r.Console.Branch("apple")) })

			got := map[string][]string{}
			for _, b := range run.Builds {
				got[b.Key] = nil
				if b.Warnings != nil {
					got[b.Key] = []string{}
				}
				for _, w := range b.Warnings {
					got[b.Key] = append(got[b.Key], fmt.Sprintf("%d %s", w.Count, w.Text))
				}
			}
			same(t, "warnings", got, row.want)
		})
	}
}

func TestTheLayersOfABuild(t *testing.T) {
	// lists is a call of BitBake that lists a layer, and silent one that lists none.
	lists := func(revision string) []string {
		return []string{"Loading cache...done.", "Build Configuration:", `BB_VERSION           = "2.8.1"`, `meta                 = "main:` + revision + `"`, ""}
	}
	silent := []string{"Loading cache...done.", "Sstate summary: Wanted 4 Local 2 Mirrors 1 Missed 1 Current 0 (75% match, 75% complete)"}
	for name, c := range map[string]struct {
		calls [][]string
		want  map[string]string
	}{
		"two calls that list them":    {[][]string{lists("111"), lists("222")}, map[string]string{"meta": "111"}},
		"only the second of two does": {[][]string{silent, lists("222")}, map[string]string{"meta": "222"}},
		"no call does":                {[][]string{silent, silent}, nil},
		"BitBake was never called":    {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := mock.Empty()
			run := m.Past("orchard", "", mock.Start)
			stage := run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "bigbox")
			run.Console.Step(stage, "+ just build")
			for _, prints := range c.calls {
				run.Console.Step(stage, prints...)
			}

			got := Layers(Read(source(t, m)).Calls["apple.compile"])

			same(t, "layers", got, c.want)
		})
	}
}

func TestWithoutBranchesALaneEndsWithItsRun(t *testing.T) {
	for result, want := range map[string]string{"": "waiting", "FAILURE": "notrun"} {
		run := told(t, func(r *mock.Run) {
			r.Console.Plan(plan)
			bake(r.Console, 0, "compile")
			unit := r.Console.Stage(0, "unit", "bigbox")
			r.Console.Fail(r.Console.Step(unit, failing()...), 1)
			r.Console.End(unit)
			if result != "" {
				r.End(result)
			}
		})

		same(t, fmt.Sprintf("the part that has not started, with the result %q", result), states(t, run)["apple.soak"], want)
	}
}

func TestABuildSaysWhatItsCallsDid(t *testing.T) {
	run := told(t, func(r *mock.Run) {
		compile := bake(r.Console, r.Console.Branch("apple"), "compile (apple)")
		r.Console.Step(compile, burnt(true)...)
		r.Console.Step(compile, mock.Bitbake(false)...)
	})

	build := only(t, run.Builds)
	same(t, "outputs looked for and found", *build.Lookups, boundary.Lookups{Wanted: 12, Found: 9})
	same(t, "number of failed steps", len(build.Failures), 1)
	same(t, "failed step", build.Failures[0].Software+" "+build.Failures[0].Step, "kernel compile")
	same(t, "its reason", shared.OrDash(build.Failures[0].Reason), "the oven is cold")
	same(t, "number of steps that are on", len(build.Working), 1)
	same(t, "step that is on", build.Working[0].Software+" "+build.Working[0].Step, "kernel compile")
}

// A build that the log does not show has no entry, so one without calls needs a list, if an empty one.
func TestABuildThatNeverCalledBitBakeLookedForNothing(t *testing.T) {
	m := mock.Empty()
	run := m.Past("orchard", "", mock.Start)
	compile := run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "bigbox")
	run.Console.Fail(run.Console.Step(compile, "+ just build", "error: there is no such recipe"), 1)
	run.End("FAILURE")

	from := source(t, m)

	if got := Read(from).Calls["apple.compile"]; got == nil || len(got) > 0 {
		t.Errorf("calls of the build: %#v, want an empty list", got)
	}
	same(t, "outputs that it looked for", only(t, Read(from).Run.Builds).Lookups, (*boundary.Lookups)(nil))
}

func TestARunSaysWhatJenkinsSaysOfIt(t *testing.T) {
	for _, c := range []struct{ fetched, project string }{
		{"https://reader:secret@git.example/orchard.git", "https://git.example/orchard.git"},
		{"", "orchard"},
	} {
		m := mock.Empty()
		r := m.Past("orchard", c.fetched, mock.Start)
		on := Read(source(t, m)).Run
		r.End("SUCCESS")

		run := Read(source(t, m)).Run

		same(t, "job, run, number and project", []any{run.Job, run.Run, run.Number, run.Project}, []any{"orchard", "1", 1, c.project})
		same(t, "start", run.StartedAt, mock.Start.UnixMilli())
		same(t, "end while it goes on", on.EndedAt, console.Time(0))
		if run.EndedAt <= console.Time(run.StartedAt) {
			t.Errorf("the run ended at %d, and started at %d", run.EndedAt, run.StartedAt)
		}
	}
}

func TestHowFarABuildIs(t *testing.T) {
	restores := func(n, of int, software string) []string {
		return []string{
			fmt.Sprintf("NOTE: Running setscene task %d of %d (/w/meta/recipes-x/%s/%s_1.0.bb:do_package_setscene)", n, of, software, software),
			"NOTE: recipe " + software + "-1.0-r0: task do_package_setscene: Started",
		}
	}
	const call, done = "Loading cache...done.", "NOTE: recipe kernel-1.0-r0: task do_compile: Succeeded"
	for name, c := range map[string]struct {
		prints []string
		// far is the number of steps done and of all; empty when nobody knows.
		far string
		on  []string
	}{
		"only outputs of the caches are numbered": {append([]string{call}, restores(1, 2, "lib")...), "", []string{"lib package_setscene"}},
		"an output comes from a cache after the first step has begun": {
			slices.Concat([]string{call}, mock.TaskStarts(1, 4, "kernel", "compile"), restores(2, 2, "lib")), "0 of 4", []string{"kernel compile", "lib package_setscene"},
		},
		"a step that has nothing to run": {
			slices.Concat([]string{call}, mock.TaskStarts(1, 4, "kernel", "compile"), []string{"NOTE: Running noexec task 2 of 4 (/w/meta/recipes-x/image/image_1.0.bb:do_build)"}),
			"1 of 4", []string{"kernel compile"},
		},
		"a step that failed is done": {
			slices.Concat([]string{call}, mock.TaskStarts(1, 4, "kernel", "compile"), []string{"NOTE: recipe kernel-1.0-r0: task do_compile: Failed"}), "1 of 4", nil,
		},
		"two calls": {slices.Concat([]string{call}, mock.TaskStarts(4, 4, "kernel", "compile"), []string{done, call}, mock.TaskStarts(1, 3, "lib", "compile")), "4 of 7", []string{"lib compile"}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				r.Console.Step(r.Console.Stage(r.Console.Branch("apple"), "compile (apple)", "bigbox"), c.prints...)
			})

			build := only(t, run.Builds)
			far := ""
			if build.Steps != nil {
				far = fmt.Sprintf("%d of %d", build.Steps.Done, build.Steps.Total)
			}
			var on []string
			for _, w := range build.Working {
				on = append(on, w.Software+" "+w.Step)
			}
			slices.Sort(on)
			same(t, "steps done", far, c.far)
			same(t, "steps that are on", on, c.on)
		})
	}
}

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
