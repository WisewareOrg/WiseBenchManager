package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// relist is how long after a list of all runs the next one follows.
const relist = 10 * time.Minute

// intake brings every run that has ended into the storage, but for those that are still followed.
type intake struct {
	*Live
	// recalled says that the storage has told which runs it has.
	recalled bool
	// open are the ended runs of which something is still to be read.
	open map[store.Key]store.Run
	// unsaved are the runs that could not be stored the last time. Nothing else is read until they are.
	unsaved map[store.Key]store.Run
	// refused are the runs that the storage refuses for their data. They are not read again until Souschef starts again.
	refused map[store.Key]bool
	// unmarked are the marks that could not be stored the last time.
	unmarked []store.Gone
	// unread is why an ended run could not be read the last time, and trouble what the last pass failed on.
	unread  map[store.Key]string
	trouble string
	// relisted is when a list of all runs was last marked.
	relisted time.Time
}

// pass takes in all the runs that it can read.
func (i *intake) pass(ctx context.Context) {
	tell(&i.trouble, "runs are not taken in", i.all(ctx))
}

// all goes through the open runs, the oldest first and those that failed the last time at the end. Before each one it
// marks what Jenkins no longer has, so that a slow run does not hold that up.
func (i *intake) all(ctx context.Context) error {
	if err := i.recall(ctx); err != nil {
		return err
	}
	if err := i.again(ctx); err != nil {
		return err
	}
	if time.Since(i.relisted) >= relist {
		whole, err := list(ctx, i.jenkins, 0)
		if err != nil {
			return err
		}
		if err := i.look(ctx, whole); err != nil {
			return err
		}
		i.relisted = time.Now()
	}
	tried := map[store.Key]bool{}
	for {
		i.mu.Lock()
		listed, answers := i.listed, i.health.Ok
		i.mu.Unlock()
		if !answers {
			return nil
		}
		err := i.look(ctx, listed)
		if err == nil {
			next := slices.SortedFunc(maps.Values(i.open), func(a, b store.Run) int {
				return cmp.Or(cmp.Compare(min(1, len(i.unread[a.Key])), min(1, len(i.unread[b.Key]))), a.Started.Compare(b.Started))
			})
			next = slices.DeleteFunc(next, func(run store.Run) bool { return tried[run.Key] })
			if len(next) == 0 {
				return nil
			}
			tried[next[0].Key] = true
			err = i.take(ctx, next[0])
		}
		if err != nil {
			return err
		}
	}
}

// recall reads once which runs are stored, and goes on with those that were unfinished.
func (i *intake) recall(ctx context.Context) error {
	if i.recalled {
		return nil
	}
	stored, err := i.past.Known(ctx)
	var unfinished []store.Key
	for _, known := range stored {
		if known.Complete {
			continue
		}
		run, unread := i.past.Load(ctx, known.Key)
		err = errors.Join(err, unread)
		if run != nil && run.Ended == nil {
			unfinished = append(unfinished, run.Key)
		}
	}
	i.keeps(store.Key{}, err)
	if err != nil {
		return err
	}
	i.set(func() {
		for _, known := range stored {
			i.known[known.Key] = known
		}
		for _, run := range unfinished {
			if i.held[run] == nil {
				i.follow(ctx, run)
			}
		}
	})
	i.recalled = true
	return nil
}

// again stores what could not be stored the last time.
func (i *intake) again(ctx context.Context) error {
	err := i.mark(ctx, i.unmarked)
	for _, run := range i.unsaved {
		err = errors.Join(err, i.store(ctx, run))
	}
	return err
}

// store stores a run, or holds it until that can be done. One that is refused for its data is let go, since it would hold up
// the others for good.
func (i *intake) store(ctx context.Context, run store.Run) error {
	err := i.save(ctx, run)
	if _, refused := errors.AsType[*store.RefusedError](err); refused {
		log.Print("a run is not taken in: ", firstOf(err))
		i.refused[run.Key] = true
		delete(i.open, run.Key)
		err = nil
	}
	if err != nil {
		i.unsaved[run.Key] = run
	} else {
		delete(i.unsaved, run.Key)
	}
	return err
}

// look marks what a list no longer has, or has again, and stores each ended run that is new with its state.
func (i *intake) look(ctx context.Context, listed *listing) error {
	err := i.mark(ctx, i.marks(listed))
	if err != nil {
		return err
	}
	for _, run := range i.find(listed) {
		err = errors.Join(err, i.store(ctx, run))
	}
	return err
}

// mark stores what Jenkins no longer has, or has again.
func (i *intake) mark(ctx context.Context, gone []store.Gone) error {
	if len(gone) == 0 {
		return nil
	}
	i.unmarked = gone
	err := i.past.Mark(ctx, gone)
	i.keeps(store.Key{}, err)
	if err != nil {
		return err
	}
	i.unmarked = nil
	i.set(func() {
		i.stores++
		for _, now := range gone {
			run := i.known[now.Key]
			run.Gone = now
			i.known[now.Key] = run
		}
	})
	return nil
}

// marks are the marks that a list changes.
func (i *intake) marks(listed *listing) []store.Gone {
	i.mu.Lock()
	defer i.mu.Unlock()
	var out []store.Gone
	for _, run := range i.known {
		_, there := listed.runs[run.Key]
		if i.held[run.Key] != nil || i.outdated(listed, run.Key) || !there && !listed.lacks(run.Key) {
			continue
		}
		if now := listed.gone(run); now.Log != run.Gone.Log || !slices.Equal(now.Files, run.Gone.Files) {
			out = append(out, now)
		}
	}
	return out
}

// find opens the ended runs of a list that are not stored in full, and gives those that are not stored at all.
func (i *intake) find(listed *listing) []store.Run {
	i.mu.Lock()
	defer i.mu.Unlock()
	var out []store.Run
	for key, as := range listed.runs {
		known, stored := i.known[key]
		if as.Building || known.Complete || i.held[key] != nil || i.refused[key] {
			delete(i.open, key)
			continue
		}
		i.open[key] = store.Run{Key: key, Ended: new(time.UnixMilli(int64(endOf(as)))), State: runs.Ended(as.Result)}
		if !stored {
			out = append(out, i.open[key])
		}
	}
	return out
}

// gone is the mark of a stored run by this list.
func (l *listing) gone(run store.Known) store.Gone {
	kept := map[string]bool{}
	for _, file := range l.runs[run.Key].Artifacts {
		kept[file.Path] = true
	}
	out := store.Gone{Key: run.Key, Log: l.lacks(run.Key), Files: []string{}}
	for _, f := range run.Files {
		if !kept[f.Path] {
			out.Files = append(out.Files, f.Path)
		}
	}
	return out
}

// take reads an ended run whole and stores it. One that cannot be read stays open; one that Jenkins no longer has does
// not. Only a storage that fails is an error.
func (i *intake) take(ctx context.Context, run store.Run) error {
	stored, err := i.past.Load(ctx, run.Key)
	i.keeps(run.Key, err)
	if err != nil {
		return err
	}
	from, err := newReading(time.Minute).more(ctx, i.jenkins, run.Job, run.Number)
	if err != nil && !errors.Is(err, upstream.ErrNotFound) {
		unread := i.unread[run.Key]
		tell(&unread, fmt.Sprintf("%s #%d is not taken in", run.Job, run.Number), err)
		i.unread[run.Key] = unread
		return nil
	}
	if err != nil {
		delete(i.open, run.Key)
		delete(i.unread, run.Key)
		return nil
	}
	read, made := runs.Read(from), newMade()
	keepKnown(&read.Run, stored)
	waited(&read.Run, waitsOf(stored), false, read.Run.EndedAt)
	lacks := i.detail(ctx, time.Minute, &read.Run, read.Calls, made)
	whole := record(run.Key, &read.Run)
	whole.Layers = overlaid(stored.Layers, made.layers)
	whole.Details, whole.Complete = richer(stored.Details, made.details), lacks == nil
	if lacks != nil {
		unread := i.unread[run.Key]
		tell(&unread, fmt.Sprintf("the files of %s #%d are not taken in", run.Job, run.Number), lacks)
		i.unread[run.Key] = unread
		if len(stored.Builds) > 0 {
			return nil
		}
		return i.store(ctx, whole)
	}
	whole.Graphs, whole.Signatures = made.graphs, made.signatures
	err = i.explain(ctx, whole, read.Run.Project, read.Calls)
	i.keeps(run.Key, err)
	if err != nil {
		return err
	}
	delete(i.open, run.Key)
	delete(i.unread, run.Key)
	return i.store(ctx, whole)
}
