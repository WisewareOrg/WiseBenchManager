package runs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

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
