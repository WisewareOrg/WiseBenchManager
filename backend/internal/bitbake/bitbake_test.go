package bitbake

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// did are the tasks of a call, each with its recipe, the version of that, its name and what became of it.
func did(c *Call) []string {
	out := []string{}
	for state, tasks := range map[string][]Task{"ran": c.Ran, "came from the cache": c.Restored, "goes on": c.Running} {
		for _, x := range tasks {
			became := state
			if x.Failed {
				became = "failed"
			}
			out = append(out, fmt.Sprintf("%s %s %s %s", x.Recipe, x.Version, x.Name, became))
		}
	}
	slices.Sort(out)
	return out
}

func TestReadTakesWhatBitBakePrinted(t *testing.T) {
	c := Read(mock.KernelBuild())

	test.Same(t, "when it started", c.Started, console.Time(mock.Start.Add(10*time.Second).UnixMilli()))
	test.Same(t, "how long it went on, in ms", int(c.Last-c.Started), 100_000)
	test.Same(t, "the machine", c.Machine, "board-64")
	// The layer meta-local is outside git, so it has no revision.
	test.Same(t, "the layers", c.Layers, map[string]string{"meta": "111", "meta-poky": "111", "meta-yocto-bsp": "111", "meta-ours": "222"})
	test.Same(t, "the lookups", *c.Lookups, boundary.Lookups{Wanted: 9, Found: 6})
	test.Same(t, "the count", *c.Tasks, Count{Done: 4, Total: 9})
	test.Same(t, "the tasks", did(c), []string{
		"image 1.0 rootfs ran", "lib 2-3 package ran", "linux-board 6.1+git compile ran", "tool-native 1.0 package came from the cache",
	})
}

func TestWhatACallDid(t *testing.T) {
	// The closing lines are BitBake's own, from bb/runqueue.py.
	const closes = "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and "
	for name, c := range map[string]struct {
		prints func(o *mock.Output)
		did    []string
		// failed is how many tasks failed by the closing count; nil where there is none.
		failed *int
		// lasts is how long the call went on, in seconds.
		lasts int
	}{
		"it was cut off": {
			prints: func(o *mock.Output) {
				o.Task("lib-1-r0", "compile", 1, 5, "Failed")
				o.At(5, "NOTE: recipe other-1-r0: task do_compile: Started")
			},
			did: []string{"lib 1 compile failed", "other 1 compile goes on"}, lasts: 5,
		},
		"a task cannot be restored, and one is skipped": {
			prints: func(o *mock.Output) {
				o.Task("lib-1-r0", "package_setscene", 1, 2, "Failed")
				o.Task("lib-1-r0", "package", 2, 3, "Succeeded")
				o.Task("app-1-r0", "compile", 3, 4, "Skipped")
			},
			did: []string{"lib 1 package ran"}, lasts: 4,
		},
		"a task ends that was never seen to start": {
			prints: func(o *mock.Output) { o.At(1, "NOTE: recipe lib-1-r0: task do_compile: Succeeded") },
			did:    []string{}, lasts: 1,
		},
		"it closes, and nothing failed": {
			prints: func(o *mock.Output) { o.At(2, closes+"all succeeded.") },
			did:    []string{}, failed: new(0), lasts: 2,
		},
		"it closes, and a task failed": {
			prints: func(o *mock.Output) { o.At(2, closes+"1 failed.") },
			did:    []string{}, failed: new(1), lasts: 2,
		},
		"it has a closing note": {
			prints: func(o *mock.Output) { o.At(5, "Summary: There was 1 WARNING message.") },
			did:    []string{}, lasts: 5,
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := mock.Output{}
			o.At(0, "Parsing recipes...done.")
			c.prints(&o)

			got := Read(o)

			test.Same(t, "the tasks", did(got), c.did)
			test.Same(t, "how long it went on, in ms", int(got.Last-got.Started), c.lasts*1000)
			var failed *int
			if got.Summary != nil {
				failed = &got.Summary.Failed
			}
			test.Same(t, "how many it says failed", test.OrDash(failed), test.OrDash(c.failed))
		})
	}
}

func TestACallIsFoundByWhatItPrints(t *testing.T) {
	const wraps = "2030-01-02 03:04:15 - INFO     - "
	for name, line := range map[string]string{
		"its version":       `BB_VERSION           = "2.8.1"`,
		"its count":         "NOTE: Running task 2 of 9 (/w/layer/recipes/lib_1.0.bb:do_compile)",
		"its cache summary": "Initialising tasks...Sstate summary: Wanted 9 Local 5 Mirrors 1 Missed 3 Current 7 (66% match, 81% complete)",
	} {
		for how, before := range map[string]string{"plain": "", "through a tool that wraps BitBake": wraps} {
			o := mock.Output{}
			o.At(0, before+"Loading cache...done.", before+line)
			if calls := Calls(o); len(calls) != 1 {
				t.Errorf("%s, %s: %d calls, want 1", name, how, len(calls))
			}
		}
	}
}

// The warnings are BitBake 2.8's own, which says of such a fetch neither that it failed nor that it ended.
func TestAnOutputThatCannotBeFetchedIsMadeInstead(t *testing.T) {
	for name, c := range map[string]struct {
		// fails is the recipe whose package cannot be fetched, as BitBake prints it, and folder where its logs are.
		fails, folder, file string
		// others are the fetches that are on beside it.
		others []string
	}{
		"nothing else is fetched":           {"rauc-1.15.2-r0", "rauc/1.15.2", "rauc_1.15.2", nil},
		"the version has an epoch":          {"u-boot-1_2025.04-r0", "u-boot/2025.04", "u-boot_2025.04", nil},
		"the name begins like another's":    {"rauc-1.15.2-r0", "rauc/1.15.2", "rauc_1.15.2", []string{"rauc-conf-1.0-r0 package_setscene"}},
		"another's name begins like it":     {"rauc-conf-1.0-r0", "rauc-conf/1.0", "rauc-conf_1.0", []string{"rauc-1.15.2-r0 package_setscene"}},
		"it is also fetched for the host":   {"lib-native-1.0-r0", "lib-native/1.0", "lib_1.0", []string{"lib-1.0-r0 package_setscene"}},
		"another output of it is fetched":   {"rauc-1.15.2-r0", "rauc/1.15.2", "rauc_1.15.2", []string{"rauc-1.15.2-r0 package_qa_setscene"}},
		"the version has a hyphen and more": {"linux-board-1_6.1-rc2+git-r0", "linux-board/6.1-rc2+git", "linux-board_6.1", nil},
	} {
		t.Run(name, func(t *testing.T) {
			o := mock.Output{}
			o.At(0, "Loading cache...done.", "NOTE: Running setscene task 1 of 9 (/w/layer/recipes/"+c.file+".bb:do_package_setscene)")
			for _, on := range append([]string{c.fails + " package_setscene"}, c.others...) {
				pf, step, _ := strings.Cut(on, " ")
				o.At(1, "NOTE: recipe "+pf+": task do_"+step+": Started")
			}
			o.At(2, "WARNING: "+c.fails+" do_package_setscene: No sstate archive obtainable, will run full task instead.",
				"WARNING: tool-1.0-r0 do_compile: tool says 2",
				"WARNING: Logfile for failed setscene task is /w/tmp/work/apple-poky-linux/"+c.folder+"/temp/log.do_package_setscene.1200")
			given := Read(o)
			o.At(3, "WARNING: Setscene task (/w/layer/recipes/"+c.file+".bb:do_package_setscene) failed with exit code '1' - real task will be run instead")
			o.Task(c.fails, "package", 60, 90, "Succeeded")
			made := Read(o)

			steps := func(tasks []Task) []string {
				var out []string
				for _, x := range tasks {
					out = append(out, x.PF+" "+x.Name)
				}
				return out
			}
			for when, call := range map[string]*Call{"once it has given the fetch up": given, "once the real step has run": made} {
				if on := steps(call.Running); !slices.Equal(on, c.others) {
					t.Errorf("%s %q are on, want %q", when, on, c.others)
				}
				if len(call.Restored) != 0 {
					t.Errorf("%s %q came from the cache, want nothing", when, steps(call.Restored))
				}
			}
			if len(given.Ran) != 0 {
				t.Errorf("before the real step %q ran, want nothing", steps(given.Ran))
			}
			if ran := steps(made.Ran); !slices.Equal(ran, []string{c.fails + " package"}) {
				t.Fatalf("%q ran, want the real step alone", ran)
			}
			if x := made.Ran[0]; x.Failed || x.End-x.Start != 30_000 {
				t.Errorf("the real step took %d ms, failed %v, want 30000 ms and no failure", x.End-x.Start, x.Failed)
			}
		})
	}
}

func TestTheNameAndTheVersionOfARecipe(t *testing.T) {
	for name, c := range map[string]struct {
		// files are the recipe files that the call names, and prints is how it prints the recipe.
		files           []string
		prints          string
		recipe, version string
	}{
		"a cross compiler":                        {[]string{"gcc-cross_13.5"}, "gcc-cross-aarch64-13.5.0-r0", "gcc-cross-aarch64", "13.5.0"},
		"a cross compiler beside the compiler":    {[]string{"gcc_13.5", "gcc-cross_13.5"}, "gcc-cross-aarch64-13.5.0-r0", "gcc-cross-aarch64", "13.5.0"},
		"a cross compiler for the SDK":            {[]string{"gcc-crosssdk_13.5"}, "gcc-crosssdk-x86_64-pokysdk-linux-13.5.0-r0", "gcc-crosssdk-x86_64-pokysdk-linux", "13.5.0"},
		"a source with its version in its name":   {[]string{"gcc-source_13.5"}, "gcc-source-13.5.0-13.5.0-r0", "gcc-source-13.5.0", "13.5.0"},
		"for the SDK, with a version in its name": {[]string{"glib-2.0_2.78.6"}, "nativesdk-glib-2.0-1_2.78.6-r0", "nativesdk-glib-2.0", "2.78.6"},
		"no version and no file":                  {nil, "plain-r0", "plain", ""},
	} {
		t.Run(name, func(t *testing.T) {
			o := mock.Output{}
			o.At(0, "Parsing recipes...done.")
			for _, file := range c.files {
				o.At(0, "NOTE: Running task 1 of 9 (/w/layer/recipes/"+file+".bb:do_compile)")
			}
			o.Task(c.prints, "compile", 1, 2, "Succeeded")

			got := Read(o).Ran[0]

			test.Same(t, "the name", got.Recipe, c.recipe)
			test.Same(t, "the version", got.Version, c.version)
		})
	}
}

func TestTheReasonOfEachFailedStep(t *testing.T) {
	const (
		begins = "Loading cache...done.\nNOTE: recipe lib-1.0-r0: task do_compile: Started\n"
		fails  = "NOTE: recipe lib-1.0-r0: task do_compile: Failed\n" +
			"ERROR: Task (/w/layer/recipes/lib_1.0.bb:do_compile) failed with exit code '1'"
		stored = "ERROR: Logfile of failure stored in: /w/tmp/work/apple-poky-linux/lib/1.0/temp/log.do_compile.7\n"
		wraps  = "2030-01-02 03:04:15 - INFO     - "
	)
	var long []string
	for n := range 40 {
		long = append(long, fmt.Sprintf("line %d", n))
	}
	// Two steps fail beside a third that goes on talking.
	two := strings.Join(slices.Concat(
		[]string{"Loading cache...done."},
		mock.TaskStarts(1, 3, "tool", "compile"), mock.TaskStarts(2, 3, "lib-native", "compile"), mock.TaskStarts(3, 3, "lib", "compile"),
		[]string{
			"WARNING: tool-1.0-r0 do_compile: tool says 2", "and more of it",
			"ERROR: lib-native-1.0-r0 do_compile: the first patch does not apply", "hunk 2 of 3",
			"WARNING: tool-1.0-r0 do_compile: tool says 3", "and more of it",
			"ERROR: lib-native-1.0-r0 do_compile: the second patch does not apply",
			"ERROR: Logfile of failure stored in: /w/tmp/work/apple-poky-linux/lib-native/1.0/temp/log.do_compile.6",
			"NOTE: recipe lib-native-1.0-r0: task do_compile: Failed",
			"ERROR: Task (/w/layer/recipes/lib-native_1.0.bb:do_compile) failed with exit code '1'",
			"ERROR: lib-1.0-r0 do_compile: the script stopped",
			stored + "Log data follows:", "| CC lib.o", "| lib.c:7: error: no such thing", "| WARNING: exit 1",
			fails,
			"WARNING: tool-1.0-r0 do_compile: tool says 13", "and more of it",
			mock.TaskEnds("tool", "compile"),
		},
	), "\n")
	ofTwo := map[string]string{
		"lib-native compile": "the first patch does not apply\nhunk 2 of 3\nthe second patch does not apply",
		"lib compile":        "the script stopped\nCC lib.o\nlib.c:7: error: no such thing\nWARNING: exit 1",
		"tool compile":       "-",
	}
	for name, c := range map[string]struct {
		prints string
		// want is the reason of each step that ran; `-` where it gave none.
		want map[string]string
	}{
		"one step failed": {
			begins + "ERROR: lib-1.0-r0 do_compile: no such thing\n" + fails, map[string]string{"lib compile": "no such thing"},
		},
		"two steps failed, and a third one talked":    {two, ofTwo},
		"the same, through a tool that wraps BitBake": {wraps + strings.ReplaceAll(two, "\n", "\n"+wraps), ofTwo},
		"the log has 40 lines": {
			begins + stored + "Log data follows:\n| " + strings.Join(long, "\n| ") + "\n" + fails,
			map[string]string{"lib compile": strings.Join(long, "\n")},
		},
		"the log has an empty line": {
			begins + stored + "Log data follows:\n| one\n| \n| two\n" + fails, map[string]string{"lib compile": "one\n\ntwo"},
		},
		"two steps of one piece of software failed": {
			begins + "NOTE: recipe lib-1.0-r0: task do_package: Started\nERROR: lib-1.0-r0 do_package: of the package\n" +
				"ERROR: lib-1.0-r0 do_compile: of the compiler\nNOTE: recipe lib-1.0-r0: task do_package: Failed\n" + fails,
			map[string]string{"lib compile": "of the compiler", "lib package": "of the package"},
		},
		"the step gave no reason": {begins + stored + fails, map[string]string{"lib compile": "-"}},
		"a step that succeeded printed an error": {
			begins + "ERROR: lib-1.0-r0 do_compile: it can wait\nNOTE: recipe lib-1.0-r0: task do_compile: Succeeded",
			map[string]string{"lib compile": "-"},
		},
		"BitBake failed, and no step did": {"Loading cache...done.\nERROR: Nothing PROVIDES 'lib'", map[string]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			o := mock.Output{}
			o.At(0, strings.Split(c.prints, "\n")...)

			got := map[string]string{}
			for _, x := range Read(o).Ran {
				got[x.Recipe+" "+x.Name] = test.OrDash(x.Reason)
			}

			test.Same(t, "the reasons", got, c.want)
		})
	}
}
