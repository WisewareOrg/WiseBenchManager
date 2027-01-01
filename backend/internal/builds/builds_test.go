package builds

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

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
