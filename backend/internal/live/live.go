// Package live holds what the pages show and keeps it current from Jenkins. Its answers do not wait for Jenkins.
package live

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	// period is how often Jenkins is asked.
	period = 3 * time.Second
	// depth is how many runs of a job are held.
	depth = 30
)

// key tells one run from every other. A job that was made again counts from 1 again.
type key struct {
	job     string
	number  int
	started int64
}

// held is a run as far as it has been read.
type held struct {
	reading *reading
	run     boundary.Run
	files   []artifact
	// calls are the BitBake calls of each build of a run that has ended, by part.
	calls map[string][]records.Call
}

type artifact struct {
	Path string `json:"path"`
}

// Live holds what the pages show.
type Live struct {
	jenkins upstream.Jenkins

	mu     sync.Mutex
	runs   map[key]*held
	health boundary.Health
	good   console.Time
	// history counts the past runs that were stored.
	history int
	changed chan struct{}
	first   chan struct{}
	// unread holds why a run could not be read in the last pass.
	unread map[key]string
}

// New makes a Live.
func New(jenkins upstream.Jenkins) *Live {
	return &Live{
		jenkins: jenkins, runs: map[key]*held{}, health: boundary.Health{Error: new("Jenkins has not answered yet")},
		changed: make(chan struct{}), first: make(chan struct{}), unread: map[key]string{},
	}
}

// Run keeps everything current until the context ends.
func (l *Live) Run(ctx context.Context) {
	once := sync.OnceFunc(func() { close(l.first) })
	Every(ctx, period, func(ctx context.Context) {
		err := l.refresh(ctx)
		l.set(func() {
			if err == nil {
				l.good = console.Time(time.Now().UnixMilli())
			}
			l.health = healthOf(err, l.good)
		})
		once()
	})
}

// Every does something again and again, with a wait between, until the context ends.
func Every(ctx context.Context, wait time.Duration, do func(context.Context)) {
	for ctx.Err() == nil {
		do(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func healthOf(err error, good console.Time) boundary.Health {
	if err == nil {
		return boundary.Health{Ok: true}
	}
	return boundary.Health{Error: new(err.Error()), At: good}
}

// set changes what is held and tells whoever waits for a change.
func (l *Live) set(change func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change()
	close(l.changed)
	l.changed = make(chan struct{})
}

// Stored tells the open pages that a past run was stored.
func (l *Live) Stored() { l.set(func() { l.history++ }) }

// Changed is closed at the next change.
func (l *Live) Changed() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.changed
}

// First waits until Jenkins has been read once, or the context ends.
func (l *Live) First(ctx context.Context) {
	select {
	case <-l.first:
	case <-ctx.Done():
	}
}

// Topic is what a stream keeps current for a page; one that is unknown is nil.
func (l *Live) Topic(name string) any {
	if name != "status" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// It does not know yet of a figure that cannot be kept.
	return boundary.Status{Jenkins: l.health, Keeping: boundary.Keeping{Ok: true}, History: l.history}
}

// refresh is one pass: the runs of every job, then each run that is not read to its end. A run that cannot be read is
// named in the log, and leaves the others as they are.
func (l *Live) refresh(ctx context.Context) error {
	listed, err := l.list(ctx)
	if err != nil {
		return err
	}
	unread := map[key]string{}
	for _, k := range slices.SortedFunc(maps.Keys(listed), func(a, b key) int {
		return cmp.Or(cmp.Compare(b.started, a.started), cmp.Compare(a.job, b.job))
	}) {
		if err := l.follow(ctx, k); err != nil {
			unread[k] = err.Error()
			if unread[k] != l.unread[k] {
				log.Printf("%s #%d is not read: %v", k.job, k.number, err)
			}
		}
	}
	l.unread = unread
	l.set(func() {
		maps.DeleteFunc(l.runs, func(k key, _ *held) bool { return !listed[k] })
	})
	return nil
}

// job is a job, or a folder of jobs.
type job struct {
	Name string `json:"fullName"`
	Runs []struct {
		Number  int   `json:"number"`
		Started int64 `json:"timestamp"`
	} `json:"builds"`
	Jobs []job `json:"jobs"`
}

func (l *Live) list(ctx context.Context) (map[key]bool, error) {
	fields := fmt.Sprintf("fullName,builds[number,timestamp]{0,%d}", depth)
	tree := fields
	for range 3 {
		tree = fields + ",jobs[" + tree + "]"
	}
	var root job
	if err := l.jenkins.JSON(ctx, "/api/json?tree=jobs["+tree+"]", &root); err != nil {
		return nil, err
	}
	out := map[key]bool{}
	var walk func([]job)
	walk = func(jobs []job) {
		for _, j := range jobs {
			for _, r := range j.Runs {
				out[key{j.Name, r.Number, r.Started}] = true
			}
			walk(j.Jobs)
		}
	}
	walk(root.Jobs)
	return out, nil
}

// follow brings one run up to date; one that is over and read costs nothing.
func (l *Live) follow(ctx context.Context, k key) error {
	l.mu.Lock()
	h := l.runs[k]
	l.mu.Unlock()
	if h != nil && h.reading == nil {
		return nil
	}
	now := held{reading: newReading()}
	if h != nil {
		now.reading = h.reading
	}
	// The list drops a run that is gone; while Jenkins restarts it can say so of one that is not.
	from, err := now.reading.more(ctx, l.jenkins, k.job, k.number)
	if err != nil {
		return optional(err)
	}
	at := fmt.Sprintf("%s/%d/wfapi/artifacts", upstream.JobPath(k.job), k.number)
	if err := l.jenkins.JSON(ctx, at, &now.files); optional(err) != nil {
		return err
	}
	from.Run = strconv.Itoa(k.number)
	now.run = runs.Read(from)
	if !from.Build.Building {
		now.calls, now.reading = runs.Calls(from), nil
	}
	l.set(func() { l.runs[k] = &now })
	return nil
}

// OnNow gives a run that goes on; nil when none goes by that name in its job.
func (l *Live) OnNow(job, run string) *boundary.Run {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, h := range l.runs {
		if k.job == job && h.run.Run == run && h.reading != nil {
			return &h.run
		}
	}
	return nil
}

// Archived says whether a run that is held archived a file.
func (l *Live) Archived(job string, number int, path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, h := range l.runs {
		if k.job == job && k.number == number && h.archived(path) {
			return true
		}
	}
	return false
}

func (h *held) archived(path string) bool {
	return slices.ContainsFunc(h.files, func(a artifact) bool { return a.Path == path })
}

// Finished lists the builds of the runs that have ended, the newest first, once Jenkins has been read.
func (l *Live) Finished() (all []builds.Build, read bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range slices.SortedFunc(maps.Keys(l.runs), func(a, b key) int { return cmp.Compare(b.started, a.started) }) {
		all = append(all, l.runs[k].builds(k)...)
	}
	return all, l.good != 0
}

// builds are the builds of a run that has ended, the newest first.
func (h *held) builds(k key) []builds.Build {
	var out []builds.Build
	// ofMachine is how many builds that are in no test the run has had for each kind of machine.
	ofMachine := map[string]int{}
	for _, b := range h.run.Builds {
		calls, ended := h.calls[b.Key]
		if !ended {
			continue
		}
		build := builds.Build{Job: k.job, Number: k.number, Part: b.Key, Commit: b.Commit, Calls: calls}
		if b.Inside == nil && b.Machine != nil {
			ofMachine[*b.Machine]++
			build.Archive = h.archive(*b.Machine, ofMachine[*b.Machine])
		}
		out = append(out, build)
	}
	slices.Reverse(out)
	return out
}

// archive is where a run kept the files of the nth build for a kind of machine; empty when it kept none.
func (h *held) archive(machine string, n int) string {
	path := "records/" + machine + ".tar.gz"
	if n > 1 {
		path = fmt.Sprintf("records/%s~%d.tar.gz", machine, n)
	}
	if !h.archived(path) {
		return ""
	}
	return path
}
