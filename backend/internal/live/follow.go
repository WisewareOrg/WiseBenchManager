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
	// source is the latest that was read of it.
	source runs.Source
	// known is all that is known of it from before, and loaded says that the storage has told what it has.
	known  *store.Run
	loaded bool
	// whole says that it was seen from its start, and seen that it has been read at all.
	whole, seen bool
	// saved is how it stood when it was saved last, and trouble why it could not be.
	saved, trouble string
	// messages are those that the storage told, by their commits, and untold why it could not be asked.
	messages map[string]string
	untold   string
	// begun is closed once it has been asked for the first time.
	begun chan struct{}

	// made is what its builds did, as it was made from what is in reading, and unmade why some of it could not be.
	made   *made
	unmade string

	// run is what the pages are told, details what its builds did, layers what they were made from, graphs what their software needs, unread why it could not be read the last time, on
	// its parts on each machine that it uses, and output what the test that is on has printed in each of its test runs. Live
	// guards them.
	run     *boundary.Run
	details map[string]boundary.BuildDetail
	layers  map[string]map[string]string
	graphs  map[string]boundary.Graph
	unread  string
	on      map[string][]string
	output  map[string]boundary.TestOutput
}

// follow starts to follow a run, until its end is stored. Until it is read, all that is said of it is that it goes on.
func (l *Live) follow(ctx context.Context, run store.Key) *held {
	h := &held{Key: run, reading: newReading(patience), known: &store.Run{}, made: newMade(), begun: make(chan struct{}), messages: map[string]string{}}
	h.reading.console.Watched = true
	h.source = runs.Source{Job: run.Job, Console: h.reading.console}
	h.source.Build = runs.Build{Number: run.Number, Building: true, Timestamp: console.Time(run.Started.UnixMilli())}
	h.run = h.read()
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
func (h *held) read() *boundary.Run {
	h.source.Run, h.source.At = strconv.Itoa(h.Number), console.Time(time.Now().UnixMilli())
	run := runs.Read(h.source)
	return &run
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
	stored, wrong := l.recall(ctx, h)
	run := h.read()
	keepKnown(run, h.known)
	keepKnown(run, stored)
	l.name(ctx, h, run)
	cut := l.asListed(h, run, err == nil)
	waited(run, joined(waitsOf(stored), waitsOf(h.known)), h.whole, h.source.At)
	now := record(h.Key, run)
	now.Details, now.Layers = richer(stored.Details, h.known.Details), overlaid(stored.Layers, h.known.Layers)
	if h.seen {
		lacks := l.detail(ctx, patience, h.source, run, h.made)
		tell(&h.unmade, fmt.Sprintf("the files of %s #%d are not read", h.Job, h.Number), lacks)
		forget(h.made.details, cut)
		now.Details, now.Graphs = richer(now.Details, h.made.details), h.made.graphs
		now.Layers = overlaid(now.Layers, h.made.layers)
		// The signatures are large, and only the intake needs them.
		clear(h.made.signatures)
	}
	h.known = &now
	// Jenkins can say for a moment that it has no such run; whether it is gone is for the list to say.
	unread := h.unread
	tell(&unread, fmt.Sprintf("%s #%d is not read", h.Job, h.Number), optional(err))
	on, output := runs.On(h.source)
	l.set(func() {
		h.run, h.details, h.layers, h.graphs = run, now.Details, now.Layers, maps.Clone(now.Graphs)
		h.unread, h.on, h.output = unread, on, output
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

// recall asks the storage once what it has of a run; what it gives is empty at any other time.
func (l *Live) recall(ctx context.Context, h *held) (*store.Run, error) {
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
		// Nobody has read the rest of its log.
		if b.State == boundary.PartStateRunning && len(b.Warnings) == 0 {
			b.Warnings = nil
		}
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
