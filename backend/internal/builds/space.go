// Package builds says what fills the build caches.
package builds

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// spaceAge is how long one listing of bakery's objects is good for; it holds tens of thousands.
const spaceAge = 10 * time.Minute

// Weigh adds the objects up by the recipe and task their names carry:
// sstate:<recipe>:<target>:<version>:<revision>:<architecture>:<format>:<hash>_<task>.<suffix>.
func Weigh(objects []upstream.Object) boundary.Space {
	type sum struct {
		bytes   int64
		objects int
		tasks   map[string]map[string]bool
	}
	by, s := map[string]*sum{}, boundary.Space{Recipes: []boundary.Weight{}, Objects: len(objects)}
	for _, o := range objects {
		s.Bytes += o.Size
		_, name, _ := strings.Cut(o.Key, "sstate:")
		parts := strings.Split(name, ":")
		if len(parts) < 7 {
			continue
		}
		w := by[parts[0]]
		if w == nil {
			w = &sum{tasks: map[string]map[string]bool{}}
			by[parts[0]] = w
		}
		w.bytes += o.Size
		w.objects++
		hash, task, _ := strings.Cut(parts[6], "_")
		task, _, _ = strings.Cut(task, ".")
		task = parts[1] + " " + task
		if w.tasks[task] == nil {
			w.tasks[task] = map[string]bool{}
		}
		w.tasks[task][hash] = true
	}
	for recipe, w := range by {
		versions := 0
		for _, hashes := range w.tasks {
			versions = max(versions, len(hashes))
		}
		s.Recipes = append(s.Recipes, boundary.Weight{Recipe: recipe, Bytes: w.bytes, Objects: w.objects, Versions: versions})
	}
	slices.SortFunc(s.Recipes, func(a, b boundary.Weight) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Recipe, b.Recipe))
	})
	return s
}

// Scale lists bakery's objects and keeps the sum for a while.
type Scale struct {
	Objects func(context.Context) ([]upstream.Object, error)

	mu   sync.Mutex
	last boundary.Space
}

// Weigh is the newest sum, made again when the last one is old.
func (s *Scale) Weigh(ctx context.Context) (boundary.Space, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(time.UnixMilli(int64(s.last.At))) < spaceAge {
		return s.last, nil
	}
	objects, err := s.Objects(ctx)
	if err != nil {
		return boundary.Space{}, err
	}
	s.last = Weigh(objects)
	s.last.At = console.Time(time.Now().UnixMilli())
	return s.last, nil
}
