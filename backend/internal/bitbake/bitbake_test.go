package bitbake

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

func TestReadTakesWhatBitBakePrinted(t *testing.T) {
	c := Read(mock.KernelBuild())

	if c.Started != console.Time(mock.Start.Add(10*time.Second).UnixMilli()) || c.Last-c.Started != 100_000 || c.Machine != "board-64" {
		t.Errorf("started %d, last %d, for %s", c.Started, c.Last, c.Machine)
	}
	// The layer meta-local is outside git, so it has no revision.
	layers := map[string]string{"meta": "111", "meta-poky": "111", "meta-yocto-bsp": "111", "meta-ours": "222"}
	if !maps.Equal(c.Layers, layers) {
		t.Errorf("layers %v, want %v", c.Layers, layers)
	}
	if want := (boundary.Lookups{Wanted: 9, Found: 6}); *c.Lookups != want {
		t.Errorf("lookups %+v", *c.Lookups)
	}
	if *c.Tasks != (Count{Done: 4, Total: 9}) {
		t.Errorf("counted %v", *c.Tasks)
	}
	got := []string{}
	for _, x := range slices.Concat(c.Ran, c.Restored) {
		got = append(got, strings.Join([]string{x.Recipe, x.Version, x.Name}, " "))
	}
	want := []string{
		"lib 2-3 package", "linux-board 6.1+git compile", "image 1.0 rootfs", "tool-native 1.0 package",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("tasks %q", got)
	}
}

// The closing lines are BitBake's own, from bb/runqueue.py.
func TestReadTakesTheClosingCount(t *testing.T) {
	const start = "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and "
	for end, failed := range map[string]int{"all succeeded.": 0, "1 failed.": 1, "3 failed.": 3} {
		o := mock.Output{}
		o.At(0, "Parsing recipes...done.", start+end)
		c := Read(o)
		want := &Summary{Attempted: 4, NotRerun: 2, Failed: failed}
		if !reflect.DeepEqual(c.Summary, want) {
			t.Errorf("%s: %+v", end, c.Summary)
		}
	}
}

func TestReadOfACallThatWasCutOff(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	o.Task("lib-1-r0", "compile", 1, 5, "Failed")
	o.At(1, "NOTE: recipe other-1-r0: task do_compile: Started")
	c := Read(o)
	if len(c.Ran) != 1 || !c.Ran[0].Failed || c.Ran[0].Recipe != "lib" || len(c.Running) != 1 || c.Running[0].Recipe != "other" {
		t.Errorf("ran %+v, running %+v", c.Ran, c.Running)
	}
	if c.Summary != nil {
		t.Errorf("summary %v", c.Summary)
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

func TestReadKeepsTheTimeOfBitBakesOwnClosingNotes(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	o.At(5, "Summary: There was 1 WARNING message.")
	if c := Read(o); c.Last-c.Started != 5000 {
		t.Errorf("the call lasted %d ms", c.Last-c.Started)
	}
}

func TestATaskThatDidNotRunIsNotCounted(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	o.Task("lib-1-r0", "package_setscene", 1, 2, "Failed")
	o.Task("lib-1-r0", "package", 2, 3, "Succeeded")
	o.Task("app-1-r0", "compile", 1, 2, "Skipped")
	c := Read(o)
	if len(c.Restored) != 0 || len(c.Ran) != 1 || c.Ran[0].Name != "package" || len(c.Running) != 0 {
		t.Errorf("restored %+v, ran %+v, running %+v", c.Restored, c.Ran, c.Running)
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

func TestARecipeWithNoVersionKeepsItsWholeName(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	o.Task("plain-r0", "compile", 1, 2, "Succeeded")
	if r := Read(o).Ran[0]; r.Recipe != "plain" || r.Version != "" {
		t.Errorf("recipe %q version %q", r.Recipe, r.Version)
	}
}

func TestTheEndOfATaskThatWasNeverSeenToStartIsLeftOut(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.", "NOTE: recipe lib-1-r0: task do_compile: Succeeded")
	if c := Read(o); len(c.Ran) != 0 || len(c.Restored) != 0 || len(c.Running) != 0 {
		t.Errorf("ran %+v, restored %+v, running %+v", c.Ran, c.Restored, c.Running)
	}
}

// twoFailed is what BitBake 2.8.1 printed when two steps failed beside a third that kept talking (`bitbake -k lib
// lib-native tool`); most of the warnings and of the closing lines are left out.
const twoFailed = `Loading cache...done.
NOTE: recipe tool-1.0-r0: task do_compile: Started
NOTE: recipe lib-native-1.0-r0: task do_compile: Started
NOTE: recipe lib-1.0-r0: task do_compile: Started
WARNING: tool-1.0-r0 do_compile: tool says 2
and more of it
ERROR: lib-native-1.0-r0 do_compile: the first patch does not apply
hunk 2 of 3
WARNING: tool-1.0-r0 do_compile: tool says 3
and more of it
ERROR: lib-native-1.0-r0 do_compile: the second patch does not apply
ERROR: lib-native-1.0-r0 do_compile: nothing was applied
ERROR: Logfile of failure stored in: /w/tmp/work/apple-poky-linux/lib-native/1.0/temp/log.do_compile.3607012
NOTE: recipe lib-native-1.0-r0: task do_compile: Failed
ERROR: Task (/w/layer/recipes/lib-native_1.0.bb:do_compile) failed with exit code '1'
ERROR: lib-1.0-r0 do_compile: ExecutionError('/w/tmp/work/apple-poky-linux/lib/1.0/temp/run.do_compile.3607013', 1, None, None)
ERROR: Logfile of failure stored in: /w/tmp/work/apple-poky-linux/lib/1.0/temp/log.do_compile.3607013
Log data follows:
| DEBUG: Executing shell function do_compile
| CC lib.o
| lib.c:7: error: no such thing
| WARNING: /w/tmp/work/apple-poky-linux/lib/1.0/temp/run.do_compile.3607013:68 exit 1 from 'exit 1'
NOTE: recipe lib-1.0-r0: task do_compile: Failed
ERROR: Task (/w/layer/recipes/lib_1.0.bb:do_compile) failed with exit code '1'
WARNING: tool-1.0-r0 do_compile: tool says 13
and more of it
NOTE: recipe tool-1.0-r0: task do_compile: Succeeded
NOTE: Tasks Summary: Attempted 4 tasks of which 0 didn't need to be rerun and 2 failed.

Summary: 2 tasks failed:
  /w/layer/recipes/lib-native_1.0.bb:do_compile
    log: /w/tmp/work/apple-poky-linux/lib-native/1.0/temp/log.do_compile.3607012
Summary: There were 4 ERROR messages, returning a non-zero exit code.`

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
	two := map[string]string{
		"lib-native compile": "the first patch does not apply\nhunk 2 of 3\nthe second patch does not apply\nnothing was applied",
		"lib compile": "ExecutionError('/w/tmp/work/apple-poky-linux/lib/1.0/temp/run.do_compile.3607013', 1, None, None)\n" +
			"DEBUG: Executing shell function do_compile\nCC lib.o\nlib.c:7: error: no such thing\n" +
			"WARNING: /w/tmp/work/apple-poky-linux/lib/1.0/temp/run.do_compile.3607013:68 exit 1 from 'exit 1'",
		"tool compile": "-",
	}
	for name, c := range map[string]struct {
		prints string
		// want is the reason of each step that ran; `-` where it gave none.
		want map[string]string
	}{
		"one step failed": {
			begins + "ERROR: lib-1.0-r0 do_compile: no such thing\n" + fails, map[string]string{"lib compile": "no such thing"},
		},
		"two steps failed, and a third one talked":    {twoFailed, two},
		"the same, through a tool that wraps BitBake": {wraps + strings.ReplaceAll(twoFailed, "\n", "\n"+wraps), two},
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
				got[x.Recipe+" "+x.Name] = "-"
				if x.Reason != nil {
					got[x.Recipe+" "+x.Name] = *x.Reason
				}
			}

			if !maps.Equal(got, c.want) {
				t.Errorf("reasons:\n got %q\nwant %q", got, c.want)
			}
		})
	}
}
