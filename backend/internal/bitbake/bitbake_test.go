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
	layers := map[string]string{"meta": "main:111", "meta-poky": "main:111", "meta-yocto-bsp": "main:111", "meta-ours": "HEAD:222"}
	if !maps.Equal(c.Layers, layers) {
		t.Errorf("layers %v", c.Layers)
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
