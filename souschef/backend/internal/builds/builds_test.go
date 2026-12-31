package builds

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// mockJenkins holds the log of each build's one step and counts the reads.
type mockJenkins struct {
	logs  map[int]string
	reads int
}

func (m *mockJenkins) StepLog(_ context.Context, _ string, number, _ int) (string, error) {
	m.reads++
	return m.logs[number], nil
}

func (m *mockJenkins) Artifact(context.Context, string, int, string) (io.ReadCloser, error) {
	return nil, upstream.ErrNotFound
}

// compiling is the log of a build that compiled each recipe for so many seconds.
func compiling(seconds map[string]int) string {
	b := &strings.Builder{}
	fmt.Fprintln(b, "[2030-01-02T03:00:00Z] Loading cache...done.")
	for recipe, s := range seconds {
		fmt.Fprintf(b, "[2030-01-02T03:00:00Z] NOTE: recipe %s-1.0-r0: task do_compile: Started\n", recipe)
		fmt.Fprintf(b, "[2030-01-02T03:00:%02dZ] NOTE: recipe %s-1.0-r0: task do_compile: Succeeded\n", s, recipe)
	}
	return b.String()
}

func TestABuildStandsAmongTheOthersOfItsBoard(t *testing.T) {
	jenkins := &mockJenkins{logs: map[int]string{
		1: compiling(map[string]int{"kernel": 30, "app": 5}),
		2: compiling(map[string]int{"kernel": 20}),
		3: compiling(map[string]int{"kernel": 40, "tool": 2}),
		4: compiling(map[string]int{"kernel": 9}),
	}}
	list := []Build{
		{Job: "j", Number: 5, Board: "a", State: "running", Steps: []int{1}},
		{Job: "j", Number: 4, Board: "b", State: "passed", Steps: []int{1}},
		{Job: "j", Number: 3, Board: "a", State: "passed", Steps: []int{1}},
		{Job: "j", Number: 2, Board: "a", State: "passed", Steps: []int{1}},
		{Job: "j", Number: 1, Board: "a", State: "passed", Steps: []int{1}},
	}
	k := New(func(context.Context) ([]Build, error) { return list, nil }, jenkins, "")
	if got := k.Of("j", 3, "a").Status; got != "pending" {
		t.Errorf("before anything was read: %s", got)
	}
	for range 2 {
		if err := k.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if jenkins.reads != 4 {
		t.Errorf("four finished builds took %d reads", jenkins.reads)
	}

	a := k.Of("j", 3, "a")
	last := Last{"j", 3, "a"}
	want := []Missing{
		{Recipe: "kernel", Built: 3, Of: 3, Spent: 40_000, Last: last, How: "compiled"},
		{Recipe: "tool", Built: 1, Of: 3, Spent: 2000, Last: last, How: "compiled"},
	}
	if !slices.Equal(a.Built, want) {
		t.Errorf("built %+v", a.Built)
	}
	if a.Layers.Number != 2 || a.Layers.Duration != 20_000 || !slices.Equal(a.EarlierCompiled, []int{1, 2}) {
		t.Errorf("compared with %+v, earlier %v", a.Layers, a.EarlierCompiled)
	}
	if got := k.Of("j", 5, "a").Status; got != "none" {
		t.Errorf("a running build: %s", got)
	}

	again := []Missing{{Recipe: "kernel", Built: 4, Of: 4, Spent: 99_000, Last: Last{"j", 4, "b"}}}
	if got := k.Missing(); !slices.Equal(got, again) {
		t.Errorf("missing %+v", got)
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
	want := []Weight{{"kernel", 305, 3, 2}, {"lib", 10, 1, 1}}
	if got.Bytes != 316 || got.Objects != 5 || !slices.Equal(got.Recipes, want) {
		t.Errorf("got %+v", got)
	}
}
