package runs

import (
	"fmt"
	"slices"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	shared "github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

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
