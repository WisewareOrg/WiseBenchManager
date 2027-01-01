package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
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
	// stored is what the storage has of it; nil until the storage has been asked.
	stored *store.Run
	// saved is how it stood when it was saved last, and trouble why it could not be.
	saved, trouble string
	// begun is closed once it has been asked for the first time.
	begun chan struct{}

	// run is what the pages are told, and unread why it could not be read the last time; Live guards both.
	run    *boundary.Run
	unread string
}

// follow starts to follow a run, until its end is stored. Until it is read, all that is said of it is that it goes on.
func (l *Live) follow(ctx context.Context, run store.Key) *held {
	h := &held{Key: run, reading: newReading(patience), begun: make(chan struct{})}
	h.reading.console.Watched = true
	h.source = runs.Source{Job: run.Job, Console: h.reading.console}
	h.source.Build = runs.Build{Number: run.Number, Building: true, Timestamp: console.Time(run.Started.UnixMilli())}
	h.run = h.read()
	l.held[run] = h
	l.loops.Go(func() {
		ctx, done := context.WithCancel(ctx)
		defer done()
		l.round(ctx, done, h)
		close(h.begun)
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(period):
				l.round(ctx, done, h)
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
	from, err := h.reading.more(ctx, l.jenkins, h.Job, h.Number)
	if err == nil {
		h.source = from
	}
	wrong := l.recall(ctx, h)
	run := h.read()
	if h.stored != nil {
		keepKnown(run, h.stored)
	}
	l.mu.Lock()
	listed := l.listed
	l.mu.Unlock()
	if listed != nil && run.EndedAt == 0 {
		if as, there := listed.runs[h.Key]; listed.lacks(h.Key) {
			closed(run, boundary.PartStateUnknown, lastOutput(run))
		} else if err != nil && there && !as.Building {
			closed(run, runs.Ended(as.Result), endOf(as))
		}
	}
	// Jenkins can say for a moment that it has no such run; whether it is gone is for the list to say.
	unread := h.unread
	tell(&unread, fmt.Sprintf("%s #%d is not read", h.Job, h.Number), optional(err))
	l.set(func() { h.run, h.unread = run, unread })
	if stands := standing(run); wrong == nil && stands != h.saved {
		now := record(h.Key, run)
		if wrong = l.past.Save(ctx, now); wrong == nil {
			h.saved, h.stored = stands, &now
			l.kept(now)
			if now.Ended != nil {
				done()
			}
		}
	}
	tell(&h.trouble, fmt.Sprintf("%s #%d is not stored", h.Job, h.Number), wrong)
}

// recall asks the storage once what it has of a run.
func (l *Live) recall(ctx context.Context, h *held) error {
	if h.stored != nil {
		return nil
	}
	stored, err := l.past.Load(ctx, h.Key)
	if errors.Is(err, store.ErrUnknown) {
		stored, err = &store.Run{}, nil
	}
	if err == nil {
		h.stored = stored
	}
	return err
}

// standing is all of a run that is saved as soon as it changes.
func standing(run *boundary.Run) string {
	out := fmt.Sprint(run.State, run.EndedAt)
	for _, b := range run.Builds {
		out += fmt.Sprint(" ", b.Key, b.State)
	}
	for _, t := range run.Tests {
		out += fmt.Sprint(" ", t.Key, t.State)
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

// closed ends a run of which nobody can read how its parts ended. One that had failed so far has failed, and so has then
// the run.
func closed(run *boundary.Run, state boundary.PartState, at console.Time) {
	run.State, run.EndedAt = state, at
	end := func(p *boundary.Part, failed bool) {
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
		end(&t.Part, failed)
	}
}
