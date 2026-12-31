package builds

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// spaceAge is how long one listing of bakery's objects is good for; it holds tens of thousands.
const spaceAge = 10 * time.Minute

// Space is what the shared state cache holds, by recipe.
type Space struct {
	At      int64    `json:"at"`
	Bytes   int64    `json:"bytes"`
	Objects int      `json:"objects"`
	Recipes []Weight `json:"recipes"`
}

// Weight is one recipe's share of the cache.
type Weight struct {
	Recipe  string `json:"recipe"`
	Bytes   int64  `json:"bytes"`
	Objects int    `json:"objects"`
	// Versions is how many different results of one of its tasks are held.
	Versions int `json:"versions"`
}

// Weigh adds the objects up by the recipe and task their names carry:
// sstate:<recipe>:<target>:<version>:<revision>:<architecture>:<format>:<hash>_<task>.<suffix>.
func Weigh(objects []upstream.Object) Space {
	type sum struct {
		bytes   int64
		objects int
		tasks   map[string]map[string]bool
	}
	by, s := map[string]*sum{}, Space{Recipes: []Weight{}, Objects: len(objects)}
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
		s.Recipes = append(s.Recipes, Weight{recipe, w.bytes, w.objects, versions})
	}
	slices.SortFunc(s.Recipes, func(a, b Weight) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Recipe, b.Recipe))
	})
	return s
}

// Scale lists bakery's objects and keeps the sum for a while.
type Scale struct {
	Objects func(context.Context) ([]upstream.Object, error)

	mu   sync.Mutex
	last Space
}

// Weigh is the newest sum, made again when the last one is old.
func (s *Scale) Weigh(ctx context.Context) (Space, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(time.UnixMilli(s.last.At)) < spaceAge {
		return s.last, nil
	}
	objects, err := s.Objects(ctx)
	if err != nil {
		return Space{}, err
	}
	s.last = Weigh(objects)
	s.last.At = time.Now().UnixMilli()
	return s.last, nil
}
