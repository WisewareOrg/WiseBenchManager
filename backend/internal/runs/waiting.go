package runs

import (
	"slices"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/words"
)

// unstarted adds the parts that have not started: the declared steps, or the stages without a machine in a run that
// declared none. A step will not start any more once its lane or the run has ended, or when it follows a build that made
// nothing or a step that will not start either.
func (r *run) unstarted() {
	for _, l := range r.plan {
		ended := !r.Build.Building || r.Console.Closed(l.Lane)
		made := map[string]*part{}
		for i := range l.Steps {
			d := &l.Steps[i]
			if d.part == nil {
				d.part = &part{kind: d.Kind, key: d.key, label: d.Label, lane: l.Lane, makes: d.Makes, state: boundary.PartStateNotrun}
				var follows []*part
				for _, id := range d.After {
					if f := made[id]; f != nil {
						follows = append(follows, f)
					}
				}
				if !ended && !slices.ContainsFunc(follows, (*part).bars) {
					d.part.state, d.part.holder = boundary.PartStateWaiting, unfinished(follows)
					if d.part.holder == nil {
						d.part.holder = r.holder(l.Lane, r.take(l.Lane), d.RunsOn)
					}
				}
				r.parts = append(r.parts, d.part)
			}
			made[d.ID] = d.part
		}
	}
	if len(r.plan) > 0 {
		return
	}
	for _, s := range r.pending {
		p := &part{kind: r.next(s.lane), key: r.named(s), label: words.Stage(s.Name), lane: s.lane, state: boundary.PartStateWaiting}
		if p.kind == build {
			p.label = "Build"
		}
		p.holder = r.holder(s.lane, s.Name, "")
		r.parts = append(r.parts, p)
	}
}

// bars says whether what follows the part will not start.
func (p *part) bars() bool {
	return p.state == boundary.PartStateNotrun ||
		p.kind == build && (p.state == boundary.PartStateFailed || p.state == boundary.PartStateStopped)
}

// unfinished is the wait for those of the parts that have not ended; nil when all have.
func unfinished(follows []*part) *boundary.Holder {
	var keys []string
	for _, f := range follows {
		if f.state == boundary.PartStateWaiting || f.state == boundary.PartStateRunning {
			keys = append(keys, f.key)
		}
	}
	if keys == nil {
		return nil
	}
	return &boundary.Holder{Kind: boundary.HolderKindPart, Parts: keys, Machines: []boundary.HolderMachine{}}
}

// take takes the next stage of a lane that has no machine out of those that are pending, and gives its name; empty when
// there is none.
func (r *run) take(lane string) string {
	i := slices.IndexFunc(r.pending, func(s *stage) bool { return s.lane == lane })
	if i < 0 {
		return ""
	}
	name := r.pending[i].Name
	r.pending = slices.Delete(r.pending, i, i+1)
	return name
}

// holder is what a stage of a lane waits for: the machines it needs when none of them is free, else what Jenkins says.
func (r *run) holder(lane, stage, needs string) *boundary.Holder {
	out := &boundary.Holder{
		Kind: boundary.HolderKindJenkins, Text: r.why(stage, lane), Parts: []string{}, Machines: []boundary.HolderMachine{},
	}
	free := false
	for _, m := range r.Machines {
		if m.Name != needs && !slices.Contains(m.Labels, needs) {
			continue
		}
		free = free || !m.Offline && !m.Busy
		out.Machines = append(out.Machines, boundary.HolderMachine{
			Name: m.Name, Offline: m.Offline, Job: boundary.Known(m.Job), Run: boundary.Known(m.Run), Part: boundary.Known(m.Part),
		})
	}
	if free {
		out.Machines = []boundary.HolderMachine{}
	}
	if len(out.Machines) > 0 {
		out.Kind = boundary.HolderKindMachine
	}
	return out
}

// why is what Jenkins' queue says of the first of some labels that it has; empty when it cannot be told which words are
// meant.
func (r *run) why(labels ...string) string {
	for _, label := range labels {
		var fit []Waiting
		for _, w := range r.Queue {
			if w.Label == label && label != "" {
				fit = append(fit, w)
			}
		}
		if len(fit) == 1 {
			return fit[0].Why
		}
		if len(fit) > 1 {
			return ""
		}
	}
	return ""
}

// nameless gives the words of the run's only item, when it names nothing, to the only part that can be meant.
func (r *run) nameless() {
	var held []*boundary.Holder
	for _, p := range r.parts {
		if p.holder != nil && p.holder.Kind != boundary.HolderKindPart {
			held = append(held, p.holder)
		}
	}
	if len(held) == 1 && len(r.Queue) == 1 && r.Queue[0].Label == "" {
		held[0].Text = r.Queue[0].Why
	}
}
