package bitbake

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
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
	if want := (boundary.Sstate{Wanted: 9, Local: 5, Mirrors: 1, Missed: 3, Current: 7}); *c.Sstate != want {
		t.Errorf("sstate %+v", *c.Sstate)
	}
	if *c.Setscene != (boundary.Count{Done: 1, Total: 9}) || *c.Tasks != (boundary.Count{Done: 4, Total: 9}) {
		t.Errorf("counted %v and %v", *c.Setscene, *c.Tasks)
	}
	got := []string{}
	for _, x := range slices.Concat(c.Ran, c.Restored) {
		got = append(got, strings.Join([]string{x.Recipe, x.Version, x.Name, c.Layer(x.Recipe)}, " "))
	}
	want := []string{
		"lib 2-3 package meta", "linux-board 6.1+git compile meta-ours", "image 1.0 rootfs meta", "tool-native 1.0 package meta",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("tasks %q", got)
	}
	if len(c.Issues) != 2 || c.Issues[1].Count != 2 || c.Issues[1].Recipe != "lib" || c.Issues[0].Recipe != "" {
		t.Errorf("issues %+v", c.Issues)
	}
}

// The closing lines are BitBake's own, from bb/runqueue.py.
func TestReadTakesTheClosingCount(t *testing.T) {
	const start = "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and "
	for end, failed := range map[string]int{"all succeeded.": 0, "1 failed.": 1, "3 failed.": 3} {
		o := mock.Output{}
		o.At(0, "Parsing recipes...done.", start+end)
		c := Read(o)
		want := &boundary.Summary{Attempted: 4, NotRerun: 2, Failed: failed}
		if !reflect.DeepEqual(c.Summary, want) || c.Phase != boundary.PhaseFinished {
			t.Errorf("%s: %+v while %s", end, c.Summary, c.Phase)
		}
	}
}

func TestReadOfACallThatWasCutOff(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	o.Task("lib-1-r0", "compile", 1, 5, "Failed")
	o.At(1, "NOTE: recipe other-1-r0: task do_compile: Started")
	o.At(6, "ERROR: no", "ERROR: script returned exit code 143")
	c := Read(o)
	if len(c.Ran) != 1 || !c.Ran[0].Failed || c.Ran[0].Recipe != "lib" || len(c.Running) != 1 || c.Running[0].Recipe != "other" {
		t.Errorf("ran %+v, running %+v", c.Ran, c.Running)
	}
	if c.Summary != nil || len(c.Issues) != 1 {
		t.Errorf("summary %v, issues %+v", c.Summary, c.Issues)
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

func TestReadTakesTheNumberOfThreadsBitBakeSays(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.", "NOTE: using 2/8 bitbake threads")
	if got := Read(o).Settings["BB_NUMBER_THREADS"]; got != "8" {
		t.Errorf("threads %q", got)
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
