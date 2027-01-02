package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
)

// held is a run that was seen unfinished. It alone is saved by the loop that follows it, until its end is stored.
type held struct {
	store.Key
	reading *reading
	source  runs.Source
	// loaded says that the storage has told what it has of it.
	loaded bool
	// whole says that it was seen from its start, and seen that it has been read at all.
	whole, seen bool
	// saved is its standing when it was saved last.
	saved string
	// messages are those of commits that other runs told, by commit.
	messages map[string]string
	// begun is closed after the first round.
	begun chan struct{}
	made  *made

	// What failed in the last round, as tell has it: trouble in saving the run, untold in asking for messages, unmade in
	// reading the files of its builds.
	trouble, untold, unmade string

	// Live guards all that follows, which is what the pages are told.
	run *boundary.Run
	// known is what the storage and the rounds before have of it.
	known *store.Run
	// unread is why Jenkins did not give this unfinished run in the last round.
	unread string
	// on are its parts on each machine that it uses.
	on map[string][]string
	// output is what the test that is on has printed, by test run.
	output map[string]boundary.TestOutput
}

// follow starts to follow a run, until its end is stored. Until it is read, all that is said of it is that it goes on.
func (l *Live) follow(ctx context.Context, run store.Key) *held {
	h := &held{Key: run, reading: newReading(patience), known: &store.Run{}, made: newMade(), begun: make(chan struct{}), messages: map[string]string{}}
	h.reading.console.Watched = true
	h.source = runs.Source{Job: run.Job, Console: h.reading.console}
	h.source.Build = runs.Build{Number: run.Number, Building: true, Timestamp: console.Time(run.Started.UnixMilli())}
	h.run = &h.read().Run
	h.run.Jenkins = new(l.jenkins.Page(run.Job, run.Number))
	l.held[run] = h
	l.loops.Go(func() {
		ctx, done := context.WithCancel(ctx)
		defer done()
		once := sync.OnceFunc(func() { close(h.begun) })
		// Whoever waits for the first round also goes on when the program ends before it.
		defer once()
		for ctx.Err() == nil {
			l.mu.Lock()
			probed := l.probed
			l.mu.Unlock()
			l.round(ctx, done, h)
			once()
			// Right after a probe the machines and the run are of one moment. A probe that hangs holds nothing up.
			select {
			case <-ctx.Done():
			case <-probed:
			case <-time.After(patience):
			}
		}
	})
	return h
}

// read puts the run together from what was read last, as it stands now.
func (h *held) read() *runs.Reading {
	h.source.Run, h.source.At = strconv.Itoa(h.Number), console.Time(time.Now().UnixMilli())
	return new(runs.Read(h.source))
}

// round brings a run up to date and saves it when it stands otherwise than before; done is called once its end is stored.
func (l *Live) round(ctx context.Context, done func(), h *held) {
	machines, queue := l.around(h.Key)
	from, err := h.reading.more(ctx, l.jenkins, h.Job, h.Number)
	if err == nil {
		h.source, h.source.Machines, h.source.Queue = from, machines, queue
		h.whole = h.whole || !h.seen && time.Since(h.Started) <= early
		h.seen = true
	}
	stored, wrong := l.stored(ctx, h)
	read := h.read()
	run := &read.Run
	cut := l.complete(ctx, h, run, stored, err == nil)
	now := record(h.Key, run)
	now.Details, now.Layers = richer(stored.Details, h.known.Details), overlaid(stored.Layers, h.known.Layers)
	if h.seen {
		l.detailed(ctx, h, read, cut)
		now.Details, now.Graphs = richer(now.Details, h.made.details), maps.Clone(h.made.graphs)
		now.Layers = overlaid(now.Layers, h.made.layers)
	}
	// An error here never marks the run as deleted (docs/ARCHITECTURE.md, Reading Jenkins and bakery).
	unread := h.unread
	tell(&unread, fmt.Sprintf("%s #%d is not read", h.Job, h.Number), optional(err))
	l.set(func() {
		h.run, h.known = run, &now
		h.unread, h.on, h.output = unread, read.On, read.Output
	})
	if stands := standing(run) + fmt.Sprint(h.made.as); wrong == nil && stands != h.saved {
		if wrong = l.save(ctx, now); wrong == nil {
			h.saved = stands
			if now.Ended != nil {
				done()
			}
		}
	}
	tell(&h.trouble, fmt.Sprintf("%s #%d is not stored", h.Job, h.Number), wrong)
}

// complete adds to a run as its console and files tell it what the rounds before, the storage and the list of the runs
// know of it. Read says that Jenkins gave it in this round. It gives the builds that the end cut off.
func (l *Live) complete(ctx context.Context, h *held, run *boundary.Run, stored *store.Run, read bool) []string {
	keepKnown(run, h.known)
	keepKnown(run, stored)
	l.name(ctx, h, run)
	cut := l.asListed(h, run, read)
	waited(run, joined(waitsOf(stored), waitsOf(h.known)), h.whole, h.source.At)
	return cut
}

// detailed makes what the builds of a run did that have ended since the round before; cut are those that the end cut off.
func (l *Live) detailed(ctx context.Context, h *held, read *runs.Reading, cut []string) {
	lacks := l.detail(ctx, patience, &read.Run, read.Calls, h.made)
	tell(&h.unmade, fmt.Sprintf("the files of %s #%d are not read", h.Job, h.Number), lacks)
	forget(h.made.details, cut)
	// The intake alone stores signatures.
	clear(h.made.signatures)
}

// asListed gives a run what the list of the runs knows of it: its page in Jenkins and, where its console does not tell or
// was not read, its end. It gives the builds that the end cut off.
func (l *Live) asListed(h *held, run *boundary.Run, read bool) []string {
	l.mu.Lock()
	listed := l.listed
	l.mu.Unlock()
	if listed == nil || !listed.lacks(h.Key) {
		run.Jenkins = new(l.jenkins.Page(h.Job, h.Number))
	}
	if listed == nil || run.EndedAt != 0 {
		return nil
	}
	cut := building(run)
	if as, there := listed.runs[h.Key]; listed.lacks(h.Key) {
		closed(run, boundary.PartStateUnknown, lastOutput(run))
	} else if !read && there && !as.Building {
		closed(run, runs.Ended(as.Result), endOf(as))
	}
	return cut
}

// name gives the commits that a run did not check out itself the messages that other runs told.
func (l *Live) name(ctx context.Context, h *held, run *boundary.Run) {
	commits := []**boundary.Commit{&run.Commit}
	for i := range run.Tests {
		commits = append(commits, &run.Tests[i].Commit)
	}
	commits = slices.DeleteFunc(commits, func(c **boundary.Commit) bool { return *c == nil || (*c).Message != nil })
	var unknown []string
	for _, c := range commits {
		if _, told := h.messages[(*c).ID]; !told {
			unknown = append(unknown, (*c).ID)
		}
	}
	if len(unknown) > 0 {
		told, err := l.past.Messages(ctx, unknown)
		tell(&h.untold, fmt.Sprintf("the commits of %s #%d have no message", h.Job, h.Number), err)
		maps.Copy(h.messages, told)
	}
	for _, c := range commits {
		// The pages may be reading the one that is there.
		*c = &boundary.Commit{ID: (*c).ID, Message: boundary.Known(h.messages[(*c).ID])}
	}
}

// stored asks the storage what it has of a run, until it has told. In every other round this is empty, since held.known
// has it from then on.
func (l *Live) stored(ctx context.Context, h *held) (*store.Run, error) {
	if h.loaded {
		return &store.Run{}, nil
	}
	stored, err := l.past.Load(ctx, h.Key)
	if errors.Is(err, store.ErrUnknown) {
		err = nil
	}
	l.keeps(h.Key, err)
	h.loaded = err == nil
	return cmp.Or(stored, &store.Run{}), err
}

// standing is all of a run that is saved as soon as it changes.
func standing(run *boundary.Run) string {
	out := fmt.Sprint(run.State, run.EndedAt)
	for _, b := range run.Builds {
		out += fmt.Sprint(" ", b.Key, b.State, len(b.Waits))
	}
	for _, t := range run.Tests {
		out += fmt.Sprint(" ", t.Key, t.State, len(t.Waits))
	}
	return out
}

// record is a run as it is stored.
func record(key store.Key, run *boundary.Run) store.Run {
	out := store.Run{
		Key: key, State: run.State, Commit: run.Commit, Builds: run.Builds, Tests: run.Tests, Files: run.Files,
	}
	if run.Files != nil {
		out.FilesGoneEarly = &run.FilesGoneEarly
	}
	if run.Project != run.Job {
		out.Project = run.Project
	}
	if run.EndedAt != 0 {
		out.Ended = new(time.UnixMilli(int64(run.EndedAt)))
	}
	return out
}

// keepKnown gives a run what is stored of it and was not found this time: Jenkins can have deleted it since.
func keepKnown(run *boundary.Run, was *store.Run) {
	if run.Project == run.Job {
		run.Project = cmp.Or(was.Project, run.Job)
	}
	run.Commit = cmp.Or(run.Commit, was.Commit)
	if len(run.Builds)+len(run.Tests) == 0 {
		run.Builds, run.Tests = append(run.Builds, was.Builds...), append(run.Tests, was.Tests...)
		for i := range run.Builds {
			unwarned(&run.Builds[i])
		}
		if run.EndedAt != 0 {
			closed(run, run.State, run.EndedAt)
		}
	}
	keepStates(run, was)
	if run.Files == nil {
		run.Files, run.FilesGoneEarly = was.Files, was.FilesGoneEarly != nil && *was.FilesGoneEarly
		return
	}
	for _, f := range was.Files {
		if !slices.ContainsFunc(run.Files, func(o boundary.File) bool { return o.Path == f.Path }) {
			f.Deleted = true
			run.Files = append(run.Files, f)
		}
	}
	run.FilesGoneEarly = run.FilesGoneEarly && len(was.Files) == 0
}

// keepStates lets no part whose end was told be one of which nothing says how it ended. A run is failed with its part.
func keepStates(run *boundary.Run, was *store.Run) {
	ended := map[string]boundary.PartState{}
	for _, b := range was.Builds {
		ended[b.Key] = b.State
	}
	for _, t := range was.Tests {
		ended[t.Key] = t.State
	}
	keep := func(p *boundary.Part) {
		switch state := ended[p.Key]; state {
		case boundary.PartStatePassed, boundary.PartStateFailed, boundary.PartStateStopped:
			if p.State == boundary.PartStateUnknown {
				p.State = state
			}
			if p.State == boundary.PartStateFailed && run.EndedAt != 0 {
				run.State = boundary.PartStateFailed
			}
		}
	}
	for i := range run.Builds {
		keep(&run.Builds[i].Part)
	}
	for i := range run.Tests {
		keep(&run.Tests[i].Part)
	}
}

// endOf is when a run ended by what Jenkins says of it.
func endOf(as runs.Build) console.Time { return as.Timestamp + console.Time(as.Duration) }

// lastOutput is when a part of a run last wrote something; the start of the run when none did.
func lastOutput(run *boundary.Run) console.Time {
	last := console.Time(run.StartedAt)
	for _, b := range run.Builds {
		last = max(last, b.LastOutputAt)
	}
	for _, t := range run.Tests {
		last = max(last, t.LastOutputAt)
	}
	return last
}

// building are the builds of a run that are on.
func building(run *boundary.Run) []string {
	var out []string
	for _, b := range run.Builds {
		if b.State == boundary.PartStateRunning {
			out = append(out, b.Key)
		}
	}
	return out
}

// forget takes away what some builds made again that were on when their run was closed: nobody has read what else they made.
func forget(details map[string]boundary.BuildDetail, builds []string) {
	for _, part := range builds {
		if d, made := details[part]; made {
			d.Outputs, d.Rebuilt = nil, nil
			details[part] = d
		}
	}
}

// unwarned says of a build that is on and has given no warning that this is not known: nobody has read the rest of its log.
func unwarned(b *boundary.Build) {
	if b.State == boundary.PartStateRunning && len(b.Warnings) == 0 {
		b.Warnings = nil
	}
}

// closed ends a run of which nobody can read how its parts ended. One that had failed so far has failed, and so has then
// the run.
func closed(run *boundary.Run, state boundary.PartState, at console.Time) {
	run.State, run.EndedAt = state, at
	end := func(p *boundary.Part, failed bool) {
		p.Holder = nil
		switch p.State {
		case boundary.PartStateWaiting:
			p.State = boundary.PartStateNotrun
		case boundary.PartStateRunning:
			p.State, p.Silent, p.EndedAt = boundary.PartStateUnknown, false, p.LastOutputAt
			if failed {
				p.State = boundary.PartStateFailed
			}
			if p.StartedAt != 0 && p.EndedAt != 0 {
				p.DurationMs = new(int64(p.EndedAt - p.StartedAt))
			}
		}
		if p.State == boundary.PartStateFailed {
			run.State = boundary.PartStateFailed
		}
	}
	for i := range run.Builds {
		b := &run.Builds[i]
		b.Working = []boundary.WorkingStep{}
		unwarned(b)
		end(&b.Part, len(b.Failures) > 0)
	}
	for i := range run.Tests {
		t := &run.Tests[i]
		failed := false
		t.Results = slices.Clone(t.Results)
		for j := range t.Results {
			switch r := &t.Results[j]; r.Outcome {
			case boundary.ResultOutcomeRunning:
				r.Outcome = boundary.ResultOutcomeUnfinished
			case boundary.ResultOutcomeFailed, boundary.ResultOutcomeError:
				failed = true
			}
		}
		t.Printed = nil
		end(&t.Part, failed)
	}
}
