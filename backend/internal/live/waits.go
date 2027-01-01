package live

import (
	"cmp"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
)

const (
	// early is how soon after its start a run has to be seen for its waits to be known from the start.
	early = 10 * time.Second
	// countdown begins Jenkins' words for a time that runs down.
	countdown = "In the quiet period"
)

// ownParts are the parts of a run that can wait: all but the builds inside a test.
func ownParts(builds []boundary.Build, tests []boundary.TestRun) []*boundary.Part {
	var out []*boundary.Part
	for i := range builds {
		if builds[i].Inside == nil {
			out = append(out, &builds[i].Part)
		}
	}
	for i := range tests {
		out = append(out, &tests[i].Part)
	}
	return out
}

// waitsOf are the waits of each part of a run, by the part.
func waitsOf(run *store.Run) map[string][]boundary.Wait {
	out := map[string][]boundary.Wait{}
	for _, p := range ownParts(run.Builds, run.Tests) {
		out[p.Key] = p.Waits
	}
	return out
}

// joined adds to the waits that were stored those that were seen since. What held a part when it was seen again can be
// what held it before.
func joined(stored, seen map[string][]boundary.Wait) map[string][]boundary.Wait {
	for key, waits := range seen {
		all, known := stored[key]
		if !known {
			stored[key] = waits
			continue
		}
		for _, w := range waits {
			if n := len(all); n > 0 && all[n-1].Until == 0 {
				if goesOn(&all[n-1].Holder, w.Holder) {
					all[n-1].Until = w.Until
					continue
				}
				all[n-1].Until = console.Time(w.From)
			}
			all = append(all, w)
		}
		stored[key] = all
	}
	return stored
}

// waited gives each part of a run what it has waited for: what was known of it before, and what holds it now. Whole says
// that the run was seen from its start. A part that was not seen before it started has no list.
func waited(run *boundary.Run, before map[string][]boundary.Wait, whole bool, now console.Time) {
	// The first wait of a run that was seen from its start begins with it.
	from := now
	if whole {
		from = console.Time(run.StartedAt)
	}
	for _, p := range ownParts(run.Builds, run.Tests) {
		if old, known := before[p.Key]; known {
			p.Waits = slices.Clone(old)
		} else if whole {
			p.Waits = []boundary.Wait{}
		}
		holds(p, from, now)
	}
}

// holds takes what holds a part now into its waits; first is when its first wait begins.
func holds(p *boundary.Part, first, now console.Time) {
	var open *boundary.Wait
	if n := len(p.Waits); n > 0 {
		first = now
		if p.Waits[n-1].Until == 0 {
			open = &p.Waits[n-1]
		}
	}
	// What is stored of a part that waits names no holder but that of its open wait.
	if p.Holder == nil && open != nil && p.State == boundary.PartStateWaiting {
		p.Holder = &open.Holder
	}
	switch {
	case p.Holder == nil && open != nil:
		open.Until = max(cmp.Or(p.StartedAt, now), console.Time(open.From))
	case p.Holder != nil && (open == nil || !goesOn(&open.Holder, *p.Holder)):
		if open != nil {
			open.Until = now
		}
		p.Waits = append(p.Waits, boundary.Wait{From: int64(first), Holder: *p.Holder})
	}
}

// goesOn says whether what holds a part now is what held it before, which then takes up what is new of it. Jenkins' words
// tell one cause from the next only where nothing else does, and not when they come, go or count down. The part that uses
// a machine is no other one while it is not known.
func goesOn(held *boundary.Holder, now boundary.Holder) bool {
	if held.Kind != now.Kind || !slices.Equal(held.Parts, now.Parts) || len(held.Machines) != len(now.Machines) {
		return false
	}
	machines := slices.Clone(now.Machines)
	for i, was := range held.Machines {
		part := cmp.Or(machines[i].Part, was.Part)
		machines[i].Part, was.Part = part, cmp.Or(was.Part, part)
		if !reflect.DeepEqual(machines[i], was) {
			return false
		}
	}
	if now.Kind == boundary.HolderKindJenkins && now.Text != held.Text && now.Text != "" && held.Text != "" &&
		(!strings.HasPrefix(now.Text, countdown) || !strings.HasPrefix(held.Text, countdown)) {
		return false
	}
	held.Machines, held.Text = machines, cmp.Or(now.Text, held.Text)
	return true
}
