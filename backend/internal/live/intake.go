package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// latest is how many runs of a job are listed once all of them have been.
const latest = 100

// Intake brings every run that has ended into the storage.
type Intake struct {
	jenkins upstream.Jenkins
	past    *store.Store
	// stored is called after a past run was stored.
	stored func()

	// complete says of each stored run whether all of it is stored; nil until the storage has been read.
	complete map[store.Key]bool
	// open are the ended runs of which something is still to be read.
	open map[store.Key]store.Run
	// unread holds why a run could not be read the last time, and trouble what the last round failed on.
	unread  map[store.Key]string
	trouble string
	// listed says that Jenkins has listed all its runs since the start.
	listed bool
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

// round lists the runs, stores each new one with its state, and then reads each that is not complete, the oldest first
// and those that failed the last time at the end.
func (i *Intake) round(ctx context.Context) error {
	if err := i.recall(ctx); err != nil {
		return err
	}
	if err := i.list(ctx); err != nil {
		return err
	}
	open := slices.SortedFunc(maps.Values(i.open), func(a, b store.Run) int {
		return cmp.Or(cmp.Compare(min(1, len(i.unread[a.Key])), min(1, len(i.unread[b.Key]))), a.Started.Compare(b.Started))
	})
	for _, run := range open {
		if _, stored := i.complete[run.Key]; !stored {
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
	if i.complete != nil {
		return nil
	}
	stored, err := i.past.Known(ctx)
	if err != nil {
		return err
	}
	i.complete = map[store.Key]bool{}
	for _, run := range stored {
		i.complete[run.Key] = run.Complete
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
	} `json:"allBuilds"`
	Jobs []folder `json:"jobs"`
}

// list finds the ended runs that are not complete: among all of them the first time, and then among the latest.
func (i *Intake) list(ctx context.Context) error {
	fields := "fullName,allBuilds[number,result,building,timestamp,duration]"
	if i.listed {
		fields += fmt.Sprintf("{0,%d}", latest)
	}
	tree := fields
	for range 3 {
		tree = fields + ",jobs[" + tree + "]"
	}
	var root folder
	if err := i.jenkins.JSON(ctx, "/api/json?tree=jobs["+tree+"]", &root); err != nil {
		return err
	}
	i.listed = true
	i.find(root)
	return nil
}

func (i *Intake) find(in folder) {
	for _, r := range in.Runs {
		started := time.UnixMilli(r.Started).UTC()
		run := store.Run{
			Key:   store.Key{Job: in.Name, Number: r.Number, Started: started},
			Ended: new(started.Add(time.Duration(r.Ms) * time.Millisecond)),
			State: stateOf(r.Result),
		}
		if !r.Building && !i.complete[run.Key] {
			i.open[run.Key] = run
		}
	}
	for _, j := range in.Jobs {
		i.find(j)
	}
}

// stateOf is how a run ended, by what Jenkins says of it.
func stateOf(result string) boundary.PartState {
	switch result {
	case "SUCCESS":
		return boundary.PartStatePassed
	case "FAILURE", "UNSTABLE":
		return boundary.PartStateFailed
	case "ABORTED":
		return boundary.PartStateStopped
	}
	return boundary.PartStateUnknown
}

// take reads the rest of a run and stores it. A run that cannot be read stays open; one that Jenkins no longer has does
// not. Only a storage that fails is an error.
func (i *Intake) take(ctx context.Context, run store.Run) error {
	stored, err := i.past.Load(ctx, run.Key)
	if err != nil {
		return err
	}
	source, err := i.source(ctx, run.Key)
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
	run.Project, run.Complete = cmp.Or(source, stored.Project), true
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
		i.complete[run.Key] = run.Complete
		i.stored()
	}
	return err
}

// source is the address that a run checked its source out from, without the user and password in it; empty when it
// checked nothing out. Of several checkouts it is the first that Jenkins lists. A shared library that is fetched before
// the source would be taken for the source.
func (i *Intake) source(ctx context.Context, run store.Key) (string, error) {
	var build struct {
		Actions []struct {
			Remotes []string `json:"remoteUrls"`
		} `json:"actions"`
	}
	path := fmt.Sprintf("%s/%d/api/json?tree=actions[remoteUrls]", upstream.JobPath(run.Job), run.Number)
	if err := i.jenkins.JSON(ctx, path, &build); err != nil {
		return "", err
	}
	for _, action := range build.Actions {
		if len(action.Remotes) > 0 {
			return withoutUser(action.Remotes[0]), nil
		}
	}
	return "", nil
}

func withoutUser(address string) string {
	scheme, rest, found := strings.Cut(address, "://")
	if !found {
		return address
	}
	host, _, _ := strings.Cut(rest, "/")
	return scheme + "://" + rest[strings.LastIndex(host, "@")+1:]
}
