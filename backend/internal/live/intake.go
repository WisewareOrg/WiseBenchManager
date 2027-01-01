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

const (
	// latest is how many runs of a job are listed at least.
	latest = 100
	// relist is how long after a list of all runs the next one follows.
	relist = 10 * time.Minute
)

// Intake brings every run that has ended into the storage.
type Intake struct {
	jenkins upstream.Jenkins
	past    *store.Store
	// stored is called after a past run was stored.
	stored func()

	// known are the runs that are stored; nil until the storage has been read.
	known map[store.Key]store.Known
	// open are the ended runs of which something is still to be read.
	open map[store.Key]store.Run
	// unread holds why a run could not be read the last time, and trouble what the last round failed on.
	unread  map[store.Key]string
	trouble string
	// listed is when a list of all runs was last marked, and newest the highest number of each job in the latest list.
	listed time.Time
	newest map[string]int
}

// NewIntake makes an Intake, which calls stored each time it has stored a past run.
func NewIntake(jenkins upstream.Jenkins, past *store.Store, stored func()) *Intake {
	return &Intake{jenkins: jenkins, past: past, stored: stored, open: map[store.Key]store.Run{}, unread: map[store.Key]string{}}
}

// Run takes runs in until the context ends.
func (i *Intake) Run(ctx context.Context) {
	Every(ctx, period, func(ctx context.Context) {
		trouble := ""
		if err := i.round(ctx); err != nil {
			trouble = err.Error()
		}
		if trouble != i.trouble && trouble != "" {
			log.Print("runs are not taken in: ", trouble)
		}
		i.trouble = trouble
	})
}

// round lists the runs, marks what Jenkins no longer has, stores each new one with its state, and then reads each that is not complete, the oldest first
// and those that failed the last time at the end.
func (i *Intake) round(ctx context.Context) error {
	if err := i.recall(ctx); err != nil {
		return err
	}
	listed, err := i.list(ctx)
	if err != nil {
		return err
	}
	if err := i.mark(ctx, listed); err != nil {
		return err
	}
	if listed.whole {
		i.listed = time.Now()
	}
	open := slices.SortedFunc(maps.Values(i.open), func(a, b store.Run) int {
		return cmp.Or(cmp.Compare(min(1, len(i.unread[a.Key])), min(1, len(i.unread[b.Key]))), a.Started.Compare(b.Started))
	})
	for _, run := range open {
		if _, stored := i.known[run.Key]; !stored {
			if err := i.save(ctx, run); err != nil {
				return err
			}
		}
	}
	for _, run := range open {
		if err := i.take(ctx, run); err != nil {
			return err
		}
	}
	return nil
}

// recall reads once which runs are stored.
func (i *Intake) recall(ctx context.Context) error {
	if i.known != nil {
		return nil
	}
	stored, err := i.past.Known(ctx)
	if err != nil {
		return err
	}
	i.known = map[store.Key]store.Known{}
	for _, run := range stored {
		i.known[run.Key] = run
	}
	return nil
}

// folder is a job, or a folder of jobs.
type folder struct {
	Name string `json:"fullName"`
	Runs []struct {
		Number   int    `json:"number"`
		Result   string `json:"result"`
		Building bool   `json:"building"`
		Started  int64  `json:"timestamp"`
		Ms       int64  `json:"duration"`
		Files    []struct {
			Path string `json:"relativePath"`
		} `json:"artifacts"`
	} `json:"allBuilds"`
	Jobs []folder `json:"jobs"`
}

// listing is what one list of Jenkins had.
type listing struct {
	// whole says that it left no run out.
	whole bool
	// files are the paths of the files of each run.
	files map[store.Key][]string
	// since is the start of the oldest run of a job beyond which the list may have left some out.
	since map[string]time.Time
}

// list lists the runs, all of them every now and then and the latest otherwise, and finds the ended ones that are not
// complete.
func (i *Intake) list(ctx context.Context) (listing, error) {
	out := listing{time.Since(i.listed) >= relist, map[store.Key][]string{}, map[string]time.Time{}}
	fields := "fullName,allBuilds[number,result,building,timestamp,duration,artifacts[relativePath]]"
	most := 0
	if !out.whole {
		most = i.reach()
		fields += fmt.Sprintf("{0,%d}", most)
	}
	tree := fields
	for range 3 {
		tree = fields + ",jobs[" + tree + "]"
	}
	var root folder
	if err := i.jenkins.JSON(ctx, "/api/json?tree=jobs["+tree+"]", &root); err != nil {
		return out, err
	}
	i.newest = map[string]int{}
	i.find(root, most, out)
	return out, nil
}

// reach is how many runs of a job have to be listed to have every one that is known to keep files.
func (i *Intake) reach() int {
	most := latest
	for _, run := range i.known {
		if len(run.Files) > len(run.Gone.Files) {
			most = max(most, i.newest[run.Job]-run.Number+1)
		}
	}
	return most
}

// find goes through a folder of a list that has at most so many runs of each job, or all of them when that is zero.
func (i *Intake) find(in folder, most int, out listing) {
	for _, r := range in.Runs {
		started := time.UnixMilli(r.Started).UTC()
		run := store.Run{
			Key:   store.Key{Job: in.Name, Number: r.Number, Started: started},
			Ended: new(started.Add(time.Duration(r.Ms) * time.Millisecond)),
			State: runs.Ended(r.Result),
		}
		out.files[run.Key] = []string{}
		for _, f := range r.Files {
			out.files[run.Key] = append(out.files[run.Key], f.Path)
		}
		i.newest[in.Name] = max(i.newest[in.Name], r.Number)
		if len(in.Runs) == most {
			out.since[in.Name] = started
		}
		if !r.Building && !i.known[run.Key].Complete {
			i.open[run.Key] = run
		}
	}
	for _, j := range in.Jobs {
		i.find(j, most, out)
	}
}

// mark stores what a list no longer has of the runs that are stored, or has again.
func (i *Intake) mark(ctx context.Context, listed listing) error {
	var changed []store.Gone
	for _, run := range i.known {
		files, there := listed.files[run.Key]
		if !there && run.Started.Before(listed.since[run.Job]) {
			continue
		}
		gone := store.Gone{Key: run.Key, Log: !there, Files: []string{}}
		for _, path := range run.Files {
			if !slices.Contains(files, path) {
				gone.Files = append(gone.Files, path)
			}
		}
		if gone.Log != run.Gone.Log || !slices.Equal(gone.Files, run.Gone.Files) {
			changed = append(changed, gone)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	err := i.past.Mark(ctx, changed)
	if err == nil {
		for _, gone := range changed {
			run := i.known[gone.Key]
			run.Gone = gone
			i.known[gone.Key] = run
		}
	}
	return err
}

// take reads the rest of a run and stores it. A run that cannot be read stays open; one that Jenkins no longer has does
// not. Only a storage that fails is an error.
func (i *Intake) take(ctx context.Context, run store.Run) error {
	stored, err := i.past.Load(ctx, run.Key)
	if err != nil {
		return err
	}
	from, err := newReading().more(ctx, i.jenkins, run.Job, run.Number)
	if errors.Is(err, upstream.ErrNotFound) {
		delete(i.open, run.Key)
		delete(i.unread, run.Key)
		return nil
	}
	if err != nil {
		if i.unread[run.Key] != err.Error() {
			log.Printf("%s #%d is not taken in: %v", run.Job, run.Number, err)
		}
		i.unread[run.Key] = err.Error()
		return nil
	}
	read := runs.Read(from)
	run.Project, run.Complete = cmp.Or(from.Build.Source(), stored.Project), true
	run.State, run.Commit, run.Builds, run.Tests = read.State, read.Commit, read.Builds, read.Tests
	run.Files, run.FilesGoneEarly = read.Files, &read.FilesGoneEarly
	if err := i.save(ctx, run); err != nil {
		return err
	}
	delete(i.open, run.Key)
	delete(i.unread, run.Key)
	return nil
}

func (i *Intake) save(ctx context.Context, run store.Run) error {
	err := i.past.Save(ctx, run)
	if err == nil {
		known := store.Known{Key: run.Key, Complete: run.Complete}
		for _, f := range run.Files {
			known.Files = append(known.Files, f.Path)
		}
		i.known[run.Key] = known
		i.stored()
	}
	return err
}
