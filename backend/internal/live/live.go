// Package live holds what the pages show and keeps it current from Jenkins. Its answers do not wait for Jenkins.
package live

import (
	"cmp"
	"context"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	// period is how often Jenkins is asked.
	period = 3 * time.Second
	// patience is how long Jenkins may take for the list of runs, and for each thing that is asked of an unfinished run.
	patience = 4 * time.Second
)

// Live holds what the pages show. Four kinds of loop keep it current, and none waits for another: one lists the runs,
// one for each unfinished run follows it, one takes the ended ones into the storage, and one reads the build caches.
type Live struct {
	jenkins upstream.Jenkins
	// bakery is nil when there is none.
	bakery *upstream.Bakery
	past   *store.Store
	loops  sync.WaitGroup
	// first is closed once Jenkins has been asked once, and once sees to it that this happens once.
	first chan struct{}
	once  sync.Once

	mu      sync.Mutex
	changed chan struct{}
	// probed is closed when the next probe is over.
	probed  chan struct{}
	health  boundary.Health
	good    console.Time
	history int
	// stores goes up whenever something of a run is stored, be it a mark or a run that goes on.
	stores int
	// listed is nil until there is a list.
	listed *listing
	yard   yard
	// held are the runs that were seen unfinished, until their end is stored.
	held map[store.Key]*held
	// known is what is stored of each run, as far as this is known.
	known map[store.Key]store.Known
	// ended is when the end of a run was stored, of those since the start of the program.
	ended map[store.Key]time.Time
	// unkept says why figures could not be kept the last time, by their run; without a run it is of what Jenkins deleted,
	// or of what the storage was asked at the start.
	unkept map[store.Key]string

	// caches are nil until bakery has said once which there are, and unlisted is why it did not the last time.
	caches   map[upstream.Cache]stock
	unlisted string
	// screens counts the open ones that show what goes on, and watched is closed while there is one.
	screens int
	watched chan struct{}
}

// New makes a Live that reads Jenkins and bakery and keeps the past in the storage.
func New(jenkins upstream.Jenkins, bakery *upstream.Bakery, past *store.Store) *Live {
	return &Live{
		jenkins: jenkins, bakery: bakery, past: past,
		first: make(chan struct{}), changed: make(chan struct{}), probed: make(chan struct{}), watched: make(chan struct{}),
		health: boundary.Health{Error: new("Jenkins has not answered yet")},
		held:   map[store.Key]*held{}, known: map[store.Key]store.Known{}, ended: map[store.Key]time.Time{},
		unkept: map[store.Key]string{},
	}
}

// Run keeps everything current until the context ends.
func (l *Live) Run(ctx context.Context) {
	taken := intake{Live: l, open: map[store.Key]store.Run{}, unread: map[store.Key]string{}, unsaved: map[store.Key]store.Run{}, refused: map[store.Key]bool{}}
	// The intake needs a list to begin with.
	l.probe(ctx)
	l.loops.Go(func() { every(ctx, l.probe) })
	l.loops.Go(func() { every(ctx, taken.pass) })
	l.loops.Go(func() { l.tend(ctx) })
	l.loops.Wait()
}

// every does something again and again, with a wait between, until the context ends.
func every(ctx context.Context, do func(context.Context)) {
	for ctx.Err() == nil {
		do(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(period):
		}
	}
}

// firstOf is the first of several errors: after that the database refuses the rest. It is empty when there is none.
func firstOf(err error) string {
	if err == nil {
		return ""
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}

// tell logs a trouble, unless it is the one that was told last.
func tell(last *string, what string, err error) {
	now := firstOf(err)
	if now != *last && now != "" {
		log.Printf("%s: %s", what, now)
	}
	*last = now
}

// set changes what is held and tells whoever waits for a change.
func (l *Live) set(change func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change()
	close(l.changed)
	l.changed = make(chan struct{})
}

// Changed is closed at the next change.
func (l *Live) Changed() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.changed
}

// Stores is how often something of a run has been stored since the start. What the storage gave of a run holds until it
// goes up.
func (l *Live) Stores() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stores
}

// First waits until Jenkins has been asked once for the runs, and for each unfinished one, or the context ends.
func (l *Live) First(ctx context.Context) {
	select {
	case <-l.first:
	case <-ctx.Done():
	}
}

// Topic is what a stream keeps current for every page that asks for it; one that is unknown is nil.
func (l *Live) Topic(name string) any {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch name {
	case "status":
		keeping := boundary.Keeping{Ok: len(l.unkept) == 0}
		if !keeping.Ok {
			keeping.Error = new(slices.Min(slices.Collect(maps.Values(l.unkept))))
		}
		links := boundary.Links{Jenkins: l.jenkins.Public}
		if l.bakery != nil {
			links.Bakery = &l.bakery.Public
		}
		return boundary.Status{Jenkins: l.health, Keeping: keeping, History: l.history, Links: links}
	case "now":
		return l.now()
	}
	return nil
}

// now is what goes on. A run that has ended is not in it, also while its end is not stored yet.
func (l *Live) now() boundary.Now {
	out := boundary.Now{
		Runs: []boundary.Run{}, Queued: []boundary.Queued{}, Unread: []boundary.Unread{},
		Machines: l.machines(), Caches: l.stocks(), Images: l.images(),
	}
	for _, k := range slices.SortedFunc(maps.Keys(l.held), func(a, b store.Key) int {
		return cmp.Or(b.Started.Compare(a.Started), cmp.Compare(a.Job, b.Job))
	}) {
		h := l.held[k]
		if h.run.EndedAt != 0 {
			continue
		}
		out.Runs = append(out.Runs, *h.run)
		// While Jenkins does not answer at all, that is said once and not of each run.
		if h.unread != "" && l.health.Ok {
			out.Unread = append(out.Unread, boundary.Unread{Job: k.Job, Run: h.run.Run, Error: h.unread})
		}
	}
	for _, w := range l.yard.queue {
		if _, job := l.listed.newest[w.job]; job && w.run == "" {
			out.Queued = append(out.Queued, boundary.Queued{Job: w.job, Why: w.Why, Since: w.since})
		}
	}
	return out
}

// OnNow gives a run that goes on, or whose end is not stored yet; nil when none goes by that name in its job. Of two, for
// a job that was made again, it is the newer one.
func (l *Live) OnNow(job, run string) *boundary.Run {
	l.mu.Lock()
	defer l.mu.Unlock()
	if h := l.named(job, run); h != nil {
		return h.run
	}
	return nil
}

// Build gives what a build did of a run that goes on, or whose end is not stored yet, and what its software needs. Both are nil
// when the run has no such build, or the build has not ended. Held says whether there is such a run.
func (l *Live) Build(job, run, part string) (detail *boundary.BuildDetail, needs *boundary.Graph, held bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.named(job, run)
	if h == nil {
		return nil, nil, false
	}
	for _, b := range h.run.Builds {
		if b.Key == part && b.State != boundary.PartStateWaiting && b.State != boundary.PartStateRunning {
			detail := h.known.Details[part]
			detail.Images = append([]boundary.BuildImage{}, detail.Images...)
			detail.Layers = layered(b.Products, h.known.Layers[part])
			return &detail, new(h.known.Graphs[part]), true
		}
	}
	return nil, nil, true
}

// Output gives what the test that is on has printed in a test run that goes on; nil when there is no such test run.
func (l *Live) Output(job, run, part string) *boundary.TestOutput {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.named(job, run)
	if h == nil {
		return nil
	}
	for _, t := range h.run.Tests {
		if output, read := h.output[part]; read && t.Key == part && t.State == boundary.PartStateRunning {
			return &output
		}
	}
	return nil
}

func (l *Live) named(job, run string) *held {
	var out *held
	for k, h := range l.held {
		if k.Job == job && h.run.Run == run && (out == nil || h.run.StartedAt > out.run.StartedAt) {
			out = h
		}
	}
	return out
}

// keeps notes whether the figures of a run could be kept.
func (l *Live) keeps(run store.Key, err error) {
	l.set(func() {
		delete(l.unkept, run)
		if err != nil {
			l.unkept[run] = store.Trouble(err)
		}
	})
}

// save stores a run, and tells the open pages when it is a past one.
func (l *Live) save(ctx context.Context, run store.Run) error {
	err := l.past.Save(ctx, run)
	l.keeps(run.Key, err)
	if err != nil {
		return err
	}
	stored := store.Known{Key: run.Key, Complete: run.Complete, Files: run.Files, Gone: store.Gone{Key: run.Key}}
	for _, f := range run.Files {
		if f.Deleted {
			stored.Gone.Files = append(stored.Gone.Files, f.Path)
		}
	}
	l.set(func() {
		// Saving a run leaves the mark of its log as it was.
		stored.Gone.Log = l.known[run.Key].Gone.Log
		l.known[run.Key] = stored
		l.stores++
		if run.Ended != nil {
			l.history++
			l.ended[run.Key] = time.Now()
			delete(l.held, run.Key)
		}
	})
	return nil
}
