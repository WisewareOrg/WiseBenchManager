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
					d.part.state, d.part.holder = boundary.PartStateWaiting, r.holder(l.Lane, d.RunsOn, follows)
				}
				r.parts = append(r.parts, d.part)
			}
			made[d.ID] = d.part
		}
	}
	for len(r.plan) == 0 && len(r.pending) > 0 {
		s := r.pending[0]
		p := &part{kind: r.next(s.lane), key: r.named(s), label: words.Stage(s.Name), lane: s.lane, state: boundary.PartStateWaiting}
		if p.kind == build {
			p.label = "Build"
		}
		p.holder = r.holder(s.lane, "", nil)
		r.parts = append(r.parts, p)
	}
}

// bars says whether what follows the part will not start.
func (p *part) bars() bool {
	return p.state == boundary.PartStateNotrun ||
		p.kind == build && (p.state == boundary.PartStateFailed || p.state == boundary.PartStateStopped)
}

// holder is what a part of a lane waits for: the parts it follows that have not ended, else the machines it needs when
// none of them is free, else what Jenkins says.
func (r *run) holder(lane, needs string, follows []*part) *boundary.Holder {
	out := &boundary.Holder{Kind: boundary.HolderKindPart, Parts: []string{}, Machines: []boundary.HolderMachine{}}
	for _, f := range follows {
		if f.state == boundary.PartStateWaiting || f.state == boundary.PartStateRunning {
			out.Parts = append(out.Parts, f.key)
		}
	}
	if len(out.Parts) > 0 {
		return out
	}
	out.Kind, out.Text = boundary.HolderKindJenkins, r.why(lane)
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

// why is what Jenkins' queue says of the next stage of a lane that has no machine; empty when it cannot be told which
// words are that stage's.
func (r *run) why(lane string) string {
	labels := []string{lane}
	if i := slices.IndexFunc(r.pending, func(s *stage) bool { return s.lane == lane }); i >= 0 {
		labels = []string{r.pending[i].Name, lane}
		r.pending = slices.Delete(r.pending, i, i+1)
	}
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
