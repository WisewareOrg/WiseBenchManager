package builds

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// mockFiles is the archives of the runs: each gives what it is set to, and counts how often it is asked for.
type mockFiles struct {
	text  string
	err   error
	cut   bool
	reads int
}

func (m *mockFiles) Artifact(context.Context, string, int, string) (io.ReadCloser, int64, error) {
	m.reads++
	if m.cut {
		return io.NopCloser(io.MultiReader(strings.NewReader(m.text), iotest.ErrReader(io.ErrUnexpectedEOF))), 0, m.err
	}
	return io.NopCloser(strings.NewReader(m.text)), 0, m.err
}

// compiling is a call that compiled each recipe for so many seconds.
func compiling(seconds map[string]int) []records.Call {
	o := mock.Output{}
	o.At(0, "Loading cache...done.")
	for recipe, s := range seconds {
		o.Task(recipe+"-1.0-r0", "compile", 0, s, "Succeeded")
	}
	return []records.Call{{Step: 1, Call: bitbake.Read(o)}}
}

func TestABuildStandsAmongTheOthersOfItsBoard(t *testing.T) {
	list, read := []Build{
		{Job: "j", Number: 4, Page: "b", Calls: compiling(map[string]int{"kernel": 9})},
		{Job: "j", Number: 3, Page: "a", Calls: compiling(map[string]int{"kernel": 40, "tool": 2})},
		{Job: "j", Number: 2, Page: "a", Calls: compiling(map[string]int{"kernel": 20})},
		{Job: "j", Number: 1, Page: "a", Calls: compiling(map[string]int{"kernel": 30, "app": 5})},
	}, false
	k := New(func() ([]Build, bool) { return list, read }, nil, "")
	k.Refresh(t.Context())
	if got := k.Of("j", 3, "a").Status; got != boundary.RecordStatusPending || k.Missing() != nil {
		t.Errorf("before Jenkins was read: %s, missing %v", got, k.Missing())
	}
	read = true
	k.Refresh(t.Context())

	a := k.Of("j", 3, "a").Ready
	last := boundary.LastBuild{Job: "j", Number: 3, Page: "a"}
	want := []boundary.Missing{
		{Recipe: "kernel", Built: 3, Of: 3, SpentMs: 40_000, Last: last, How: new(boundary.HowCompiled)},
		{Recipe: "tool", Built: 1, Of: 3, SpentMs: 2000, Last: last, How: new(boundary.HowCompiled)},
	}
	if !reflect.DeepEqual(a.Built, want) {
		t.Errorf("built %+v", a.Built)
	}
	if a.Layers.Number != 2 || a.Layers.DurationMs != 20_000 || !slices.Equal(a.EarlierCompiled, []int{1, 2}) {
		t.Errorf("compared with %+v, earlier %v", a.Layers, a.EarlierCompiled)
	}
	if got := k.Of("j", 5, "a").Status; got != boundary.RecordStatusNone {
		t.Errorf("a build that is not over: %s", got)
	}
	again := []boundary.Missing{{Recipe: "kernel", Built: 4, Of: 4, SpentMs: 99_000, Last: boundary.LastBuild{Job: "j", Number: 4, Page: "b"}}}
	if got := k.Missing(); !reflect.DeepEqual(got, again) {
		t.Errorf("missing %+v", got)
	}
}

func TestABuildShowsWhateverItsFilesAre(t *testing.T) {
	for name, c := range map[string]struct {
		files mockFiles
		reads int
	}{
		"a damaged archive is read once":            {mockFiles{text: "damaged"}, 1},
		"one that Jenkins fails to give is retried": {mockFiles{err: errors.New("Jenkins is unreachable")}, 3},
		"one that breaks off is retried":            {mockFiles{text: "damaged", cut: true}, 3},
	} {
		b := Build{Job: "j", Number: 1, Page: "a", Calls: compiling(map[string]int{"kernel": 3})}
		k := New(func() ([]Build, bool) { return []Build{b}, true }, &c.files, "")
		for _, b.Archived = range []bool{false, false, true, true, true} {
			k.Refresh(t.Context())
			if got := k.Of("j", 1, "a").Status; got != boundary.RecordStatusReady {
				t.Errorf("%s: %s", name, got)
			}
		}
		if c.files.reads != c.reads {
			t.Errorf("%s: %d reads", name, c.files.reads)
		}
	}
}

func TestWeighAddsUpByRecipe(t *testing.T) {
	object := func(recipe, hash, task string, size int64) upstream.Object {
		return upstream.Object{Key: "00/sstate:" + recipe + ":arch:1.0:r0:arch:12:" + hash + "_" + task + ".tar.zst", Size: size}
	}
	got := Weigh([]upstream.Object{
		object("lib", "a", "package", 10), object("kernel", "a", "package", 100), object("kernel", "b", "package", 200),
		object("kernel", "c", "deploy", 5), {Key: "other", Size: 1},
	})
	want := []boundary.Weight{
		{Recipe: "kernel", Bytes: 305, Objects: 3, Versions: 2}, {Recipe: "lib", Bytes: 10, Objects: 1, Versions: 1},
	}
	if got.Bytes != 316 || got.Objects != 5 || !slices.Equal(got.Recipes, want) {
		t.Errorf("got %+v", got)
	}
}

func TestTheSumOfBakerysObjectsIsKeptForAWhile(t *testing.T) {
	asked := 0
	s := &Scale{Objects: func(context.Context) ([]upstream.Object, error) {
		asked++
		return []upstream.Object{{Key: "00/sstate:lib:a:1:r0:a:12:h_package.tar", Size: 7}}, nil
	}}
	first, err := s.Weigh(t.Context())
	if err != nil || first.Bytes != 7 || time.Since(time.UnixMilli(int64(first.At))) > time.Minute {
		t.Fatalf("%+v, %v", first, err)
	}
	if again, err := s.Weigh(t.Context()); err != nil || again.At != first.At || asked != 1 {
		t.Errorf("asked %d times, %+v, %v", asked, again, err)
	}
}

func TestASumThatCannotBeMadeIsAnError(t *testing.T) {
	down := errors.New("Bakery is unreachable")
	s := &Scale{Objects: func(context.Context) ([]upstream.Object, error) { return nil, down }}
	if _, err := s.Weigh(t.Context()); !errors.Is(err, down) {
		t.Errorf("got %v", err)
	}
}

func TestABuildThatFailedEarlyIsMadeAgainUntilItsRunIsOver(t *testing.T) {
	failing := mock.Output{}
	failing.At(0, "Parsing recipes...done.")
	failing.Task("kernel-1.0-r0", "compile", 0, 4, "Failed")
	over := mock.Output{}
	over.At(0, "Parsing recipes...done.")
	over.Task("kernel-1.0-r0", "compile", 0, 4, "Failed")
	over.Task("lib-1.0-r0", "compile", 0, 6, "Succeeded")
	over.At(7, "NOTE: Tasks Summary: Attempted 2 tasks of which 0 didn't need to be rerun and 1 failed.")

	files := &mockFiles{text: "damaged"}
	b := Build{Job: "j", Number: 1, Page: "a", Archived: true, Calls: []records.Call{{Step: 1, Call: bitbake.Read(failing)}}}
	k := New(func() ([]Build, bool) { return []Build{b}, true }, files, "")
	record := func() boundary.CallRecord {
		k.Refresh(t.Context())
		return k.Of("j", 1, "a").Ready.Record.Calls[0]
	}
	if c := record(); c.Outcome != boundary.CallOutcomeUnfinished || len(c.Tasks) != 1 {
		t.Errorf("while the run goes on: %s with %d tasks", c.Outcome, len(c.Tasks))
	}
	b.Calls, b.Over = []records.Call{{Step: 1, Call: bitbake.Read(over)}}, true
	for pass := range 2 {
		if c := record(); c.Outcome != boundary.CallOutcomeFailed || len(c.Tasks) != 2 {
			t.Errorf("pass %d once the run is over: %s with %d tasks", pass, c.Outcome, len(c.Tasks))
		}
	}
	if files.reads != 1 {
		t.Errorf("the archive was fetched %d times", files.reads)
	}
}
