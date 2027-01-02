package runs

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/words"
)

// lane is what the pipeline said it would run for one kind of machine.
type lane struct {
	Lane  string    `json:"lane"`
	Steps []planned `json:"steps"`
}

// kind says what a part is.
type kind string

const (
	build kind = "build"
	test  kind = "test"
)

// planned is a step that the pipeline declared.
type planned struct {
	ID    string `json:"id"`
	Kind  kind   `json:"kind"`
	Label string `json:"label"`
	// RunsOn is the label of the machines that it needs, or the name of one; empty when the pipeline says nothing.
	RunsOn string `json:"runs_on"`
	// After holds the ids of the steps it follows; the one above it when the pipeline says nothing.
	After []string `json:"after"`
	// Makes is what a build makes; nil when the pipeline says nothing.
	Makes []product `json:"makes"`

	// key is the name of its part.
	key string
	// part is its part; nil until that is found or added.
	part *part
}

// product is what a build makes, with the files that the run keeps of it.
type product struct {
	boundary.Product
	// Files are patterns of their paths.
	Files []string `json:"files"`
}

// readPlan reads the pipeline's own statement of what it runs; one that is not in the expected shape counts as none.
func readPlan(text string) []lane {
	var plan struct {
		Lanes []lane `json:"lanes"`
	}
	if text == "" || json.Unmarshal([]byte(text), &plan) != nil {
		return nil
	}
	keys := map[string]bool{}
	for i := range plan.Lanes {
		plan.Lanes[i].Steps = plan.Lanes[i].shown(keys)
	}
	return plan.Lanes
}

// shown are the builds and tests among the steps. One that follows a step of another kind follows what that one follows.
// Their keys are added to those that the run has so far.
func (l lane) shown(keys map[string]bool) []planned {
	follows := map[string][]string{}
	var out []planned
	for i, s := range l.Steps {
		if s.After == nil && i > 0 {
			s.After = []string{l.Steps[i-1].ID}
		}
		var after []string
		for _, id := range s.After {
			if through, other := follows[id]; other {
				after = append(after, through...)
			} else {
				after = append(after, id)
			}
		}
		s.After = after
		if s.Kind != build && s.Kind != test {
			follows[s.ID] = after
			continue
		}
		named := map[string]bool{"": true}
		s.Makes = slices.DeleteFunc(s.Makes, func(p product) bool {
			again := named[p.Name]
			named[p.Name] = true
			return again
		})
		s.Label = cmp.Or(s.Label, words.Capital(strings.NewReplacer("_", " ", "-", " ").Replace(s.ID)))
		s.key = unused(l.Lane+"."+s.ID, func(key string) bool { return keys[key] })
		keys[s.key] = true
		out = append(out, s)
	}
	return out
}
