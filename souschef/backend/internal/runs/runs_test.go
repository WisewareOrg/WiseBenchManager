package runs

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
)

const start = "===== test session starts ====="

const plan = `bench-plan {"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"unit_checks","kind":"test"},{"id":"soak","kind":"test"}]}]}`

// said reads a run whose console is written by write, and gives one line for each build, test run and coming step.
func said(b Build, reported []Reported, write func(c *mock.Console)) []string {
	c := &mock.Console{}
	write(c)
	read := console.New()
	// A chunk can end within a line.
	text := c.String()
	cut := strings.Index(text, "Running on") + len("Runn")
	read.Read(text[:cut])
	read.Read(text[cut:])
	r := Read(Source{Job: "orchard", Build: b, Reported: reported, Console: read})
	out := []string{}
	for _, x := range r.Builds {
		out = append(out, fmt.Sprintf("%s: %s, %s", x.Label, x.State, x.Verdict))
	}
	for _, x := range r.Tests {
		out = append(out, fmt.Sprintf("%s in %s: %s, %s", x.Label, x.Dir, x.State, x.Verdict))
	}
	for _, x := range r.Coming {
		out = append(out, fmt.Sprintf("%s: %s", x.Label, x.Holder.Text))
	}
	return out
}

func branch(c *mock.Console) { declares(c, plan) }

func declares(c *mock.Console, plan string) {
	c.Node(1, 0, "echo", "")
	c.Line(1, plan)
	c.Block(2, 0, "parallel", "")
	c.Block(3, 2, "{ (Branch: apple)", "Branch: apple")
}

func failing(c *mock.Console, id, in int) {
	c.Step(id, in, append(mock.Bitbake(false), "NOTE: recipe kernel-6.1-r0: task do_compile: Failed", "ERROR: no",
		"NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and 1 failed.",
		"ERROR: script returned exit code 1")...)
}

func TestWhatARunComesTo(t *testing.T) {
	for name, c := range map[string]struct {
		build    Build
		reported []Reported
		write    func(c *mock.Console)
		want     []string
	}{
		"a build that failed holds back what follows": {
			build: Build{Building: true},
			write: func(c *mock.Console) { branch(c); failing(c, 7, c.Stage(4, 3, "compile (apple)", "bigbox")) },
			want: []string{
				"Compile: failed, BitBake: 1 task failed", "Unit checks: will not run, the compile failed",
				"Soak: will not run, the compile failed",
			},
		},
		"a stage that stopped before its work is what the plan says it was for": {
			build: Build{Result: "FAILURE"},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), mock.Bitbake(true)...)
				c.Step(12, c.Stage(10, 3, "unit (apple)", "bigbox"), "+ wrap -- uv sync", "ERROR: script returned exit code 2")
			},
			want: []string{"Compile: passed, Built, 75% from the cache", "Unit checks in unit_apple: failed, Stopped at uv sync"},
		},
		"a stage that waits for its machine": {
			build: Build{Building: true},
			write: func(c *mock.Console) { branch(c); c.Block(4, 3, "{ (compile (apple))", "compile (apple)") },
			want:  []string{"Compile: running, Waiting for the machine", "Unit checks: after the compile", "Soak: after the unit checks"},
		},
		"a step runs whatever failed beside it when it does not follow that": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				declares(c, `bench-plan {"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},`+
					`{"id":"unit","kind":"test"},{"id":"soak","kind":"test","after":["compile"]},{"id":"ship","kind":"test","after":["unit"]}]}]}`)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), mock.Bitbake(true)...)
				c.Step(12, c.Stage(10, 3, "unit (apple)", "bigbox"), "+ uv sync", "ERROR: script returned exit code 2")
				c.Node(15, 3, "// stage", `startId="10"`)
			},
			want: []string{
				"Compile: passed, Built, 75% from the cache", "Unit in unit_apple: failed, Stopped at uv sync",
				"Soak: Waits for its turn", "Ship: will not run, the unit failed",
			},
		},
		"a step follows what is above one that the pages do not show": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				declares(c, `bench-plan {"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},`+
					`{"id":"pack","kind":"other"},{"id":"soak","kind":"test","runs_on":"rig"}]}]}`)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), mock.Bitbake(false)...)
			},
			want: []string{"Compile: running, Building, 50% of tasks done", "Soak: after the compile"},
		},
		"a stage that Jenkins skipped is not shown": {
			build: Build{Result: "SUCCESS"},
			write: func(c *mock.Console) {
				c.Block(20, 0, "node", "")
				c.Line(20, "Running on bigbox in /w")
				c.Block(21, 20, "{ (deploy)", "deploy")
				c.Line(0, `Stage "deploy" skipped due to when conditional`)
				c.Node(22, 21, "getContext", "")
				c.Node(23, 20, "// stage", `startId="21"`)
			},
			want: []string{},
		},
		"a stage that one branch skips and another runs or waits for": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				for i, lane := range []string{"apple", "pear", "plum"} {
					c.Block(3+i, 0, "{ (Branch: "+lane+")", "Branch: "+lane)
					c.Block(10+i, 3+i, "{ (compile)", "compile")
				}
				c.Line(0, `Stage "compile" skipped due to when conditional`)
				c.Node(20, 11, "getContext", "")
				c.Step(21, 10, mock.Bitbake(false)...)
				c.Node(23, 10, "getContext", "")
				c.Block(22, 12, "node", "")
			},
			want: []string{"Build: running, Building, 50% of tasks done", "Build: running, Waiting for the machine"},
		},
		"a stage that Jenkins reports as not executed is not shown": {
			build:    Build{Result: "SUCCESS"},
			reported: []Reported{{ID: "4", Status: "NOT_EXECUTED"}},
			write:    func(c *mock.Console) { c.Step(6, c.Stage(4, 0, "bake", "bigbox"), mock.Bitbake(true)...) },
			want:     []string{},
		},
		"a second stage that has not got its machine is still to come, and waits for its turn": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), mock.Bitbake(true)...)
				c.Block(10, 3, "{ (unit (apple))", "unit (apple)")
			},
			want: []string{"Compile: passed, Built, 75% from the cache", "Unit checks: Waits for its turn", "Soak: after the unit checks"},
		},
		"a stage that Jenkins ended before it began is not shown": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				branch(c)
				c.Block(4, 3, "{ (compile (apple))", "compile (apple)")
				c.Node(5, 3, "// stage", `startId="4"`)
			},
			want: []string{"Compile: Waits for its turn", "Unit checks: after the compile", "Soak: after the unit checks"},
		},
		"without a plan, the first stage is a build and what follows is a test run": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				c.Step(6, c.Stage(4, 0, "first", "bigbox"), "+ ls")
				c.Step(12, c.Stage(10, 0, "second", "bigbox"), "+ make")
			},
			want: []string{"Build: running, Getting ready to build", "Second in second: running, Getting ready: make"},
		},
		"a stage that stopped before its first step": {
			build: Build{Result: "FAILURE"},
			write: func(c *mock.Console) { branch(c); c.Stage(4, 3, "compile (apple)", "bigbox") },
			want:  []string{"Compile: failed, Stopped before its first step"},
		},
		"BitBake that restores from the cache": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), "Parsing recipes...done.", "NOTE: Running setscene task 1 of 3")
			},
			want: []string{"Compile: running, Restoring from the cache", "Unit checks: after the compile", "Soak: after the unit checks"},
		},
		"BitBake that has only planned its tasks": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), "Parsing recipes...done.",
					"Sstate summary: Wanted 1 Local 1 Mirrors 0 Missed 0 Current 0 (100% match, 100% complete)")
			},
			want: []string{"Compile: running, BitBake is initialising tasks", "Unit checks: after the compile", "Soak: after the unit checks"},
		},
		"BitBake that ended without a word of the cache": {
			build: Build{Result: "SUCCESS"},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), "Parsing recipes...done.", "NOTE: Running task 1 of 1",
					"NOTE: Tasks Summary: Attempted 1 tasks of which 0 didn't need to be rerun and all succeeded.")
			},
			want: []string{"Compile: passed, Built"},
		},
		"BitBake that failed with an error and no failed task": {
			build: Build{Result: "FAILURE"},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), "Parsing recipes...done.", "NOTE: Running task 1 of 1", "ERROR: no space left",
					"ERROR: script returned exit code 1")
			},
			want: []string{"Compile: failed, BitBake: 1 error"},
		},
		"BitBake that failed and said nothing of why": {
			build: Build{Result: "FAILURE"},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), "Parsing recipes...done.", "NOTE: Running task 1 of 1",
					"ERROR: script returned exit code 1")
			},
			want: []string{"Compile: failed, BitBake failed"},
		},
		"a test run that goes on says how far it is": {
			build: Build{Building: true},
			write: func(c *mock.Console) {
				branch(c)
				c.Step(12, c.Stage(10, 3, "unit (apple)", "bigbox"), "+ pytest checks/quick", start, "collected 3 items",
					"checks/quick/test_a.py::test_a PASSED [ 33%]", "checks/quick/test_a.py::test_b FAILED [ 66%]")
			},
			want: []string{
				"Unit checks in quick: running, Unit checks, 2 of 3 done, 1 failed", "Compile: Waits for its turn", "Soak: after the unit checks",
			},
		},
		"without a plan or branches, Jenkins and pytest give the names": {
			build:    Build{Result: "UNSTABLE"},
			reported: []Reported{{ID: "4", Status: "SUCCESS", Started: 1, Duration: 9}, {Name: "check", Status: "UNSTABLE"}},
			write: func(c *mock.Console) {
				c.Step(6, c.Stage(4, 0, "bake", "bigbox"), mock.Bitbake(true)...)
				n := c.Stage(10, 0, "check", "bigbox")
				c.Step(12, n, "+ pytest -q checks/quick", start, "checks/quick/test_a.py .sxF [100%]", "===== FAILURES =====",
					"_____ TestA.test_b[TAG] _____", "E   no", "===== 1 failed, 1 passed, 1 skipped, 1 xfailed in 1s =====")
				c.Step(13, n, "+ pytest checks/quick", start, "collected 1200 items", "checks/quick/test_a.py::test_c ")
			},
			want: []string{
				"Build: passed, Built, 75% from the cache", "Quick tests in quick: failed, 1 of 4 quick tests failed",
				"Quick tests in quick~2: unknown, 0 tests passed",
			},
		},
		"pytest that could not read its tests": {
			build: Build{Result: "FAILURE"},
			write: func(c *mock.Console) {
				c.Step(6, c.Stage(4, 0, "check", "bigbox"), "+ pytest checks/quick", start, "collected 0 items / 2 errors", "===== 2 errors in 1s =====")
			},
			want: []string{"Quick tests in quick: failed, 2 of 2 quick tests failed"},
		},
	} {
		if got := said(c.build, c.reported, c.write); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestAFileThatNamesTwoBoardTypesIsOfTheLonger(t *testing.T) {
	r := &Run{Artifacts: []boundary.Artifact{{Path: "records/a4.tar.gz"}, {Path: "a4-64.img"}, {Path: "a4.img"}}}
	lanes := []string{"a4", "a4-64"}
	if got := []string{r.image("a4", lanes).Path, r.image("a4-64", lanes).Path}; !reflect.DeepEqual(got, []string{"a4.img", "a4-64.img"}) {
		t.Errorf("got %q", got)
	}
	if r.image("b", lanes) != nil {
		t.Error("a board type took another's file")
	}
}

func TestASecondBuildOfABoardTypeHasAPageOfItsOwn(t *testing.T) {
	c := &mock.Console{}
	branch(c)
	c.Step(6, c.Stage(4, 3, "image (apple)", "bigbox"), mock.Bitbake(true)...)
	c.Step(12, c.Stage(10, 3, "debug image (apple)", "bigbox"), mock.Bitbake(true)...)
	read := console.New()
	read.Read(c.String())
	r := Read(Source{Job: "orchard", Console: read})
	var got []string
	for _, b := range r.Builds {
		got = append(got, fmt.Sprintf("%s wanted %d", b.Page, b.Cache.Wanted))
	}
	if !reflect.DeepEqual(got, []string{"apple wanted 4", "apple~2 wanted 4"}) {
		t.Errorf("got %q", got)
	}
}

// A mock console's clock starts at the zero time; Jenkins says the stage began wait milliseconds before its first step.
func TestAStageThatWaitedForItsMachineBeginsWhenItsWorkDid(t *testing.T) {
	c := &mock.Console{}
	branch(c)
	c.Step(6, c.Stage(4, 3, "compile (apple)", "bigbox"), mock.Bitbake(true)...)
	read := console.New()
	read.Read(c.String())
	asked := console.Time(time.Time{}.UnixMilli())
	for wait, want := range map[console.Time]int64{25_000: 25_000, 5_000: 0} {
		r := Read(Source{Job: "orchard", Build: Build{Result: "SUCCESS"}, Console: read,
			Reported: []Reported{{ID: "4", Status: "SUCCESS", Started: asked - wait + 3000, Duration: 1}}})
		if got := r.Builds[0].WaitedMs; got != want {
			t.Errorf("a wait of %d ms is shown as %d", wait, got)
		}
	}
}
