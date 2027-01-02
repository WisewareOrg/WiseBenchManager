package live

import (
	"context"
	"fmt"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// latest is how many runs of a job are listed at least.
const latest = 100

// listing is what one list of Jenkins had.
type listing struct {
	// asked is when Jenkins was asked for it.
	asked time.Time
	runs  map[store.Key]runs.Build
	// since is the start of the oldest run of a job beyond which the list may have left some out.
	since map[string]time.Time
	// newest is the highest number of each job; zero for one that has no run yet.
	newest map[string]int
}

// lacks says whether Jenkins no longer has a run.
func (l *listing) lacks(run store.Key) bool {
	_, there := l.runs[run]
	return !there && !run.Started.Before(l.since[run.Job])
}

// outdated says that a list tells nothing of a run, whose end was stored after it was asked for.
func (l *Live) outdated(listed *listing, run store.Key) bool {
	stored, ended := l.ended[run]
	return ended && !listed.asked.After(stored)
}

// folder is a job, or a folder of jobs.
type folder struct {
	Name string       `json:"fullName"`
	Runs []runs.Build `json:"allBuilds"`
	Jobs []folder     `json:"jobs"`
}

// list lists the runs, at most so many of each job, or all of them when that is zero.
func list(ctx context.Context, jenkins upstream.Jenkins, most int) (*listing, error) {
	fields := "fullName,allBuilds[number,result,building,timestamp,duration,artifacts[relativePath]]"
	if most > 0 {
		fields += fmt.Sprintf("{0,%d}", most)
	}
	tree := fields
	for range 3 {
		tree = fields + ",jobs[" + tree + "]"
	}
	var root folder
	asked := time.Now()
	if err := jenkins.JSON(ctx, "/api/json?tree=jobs["+tree+"]", &root); err != nil {
		return nil, err
	}
	out := &listing{asked, map[store.Key]runs.Build{}, map[string]time.Time{}, map[string]int{}}
	out.add(root, most)
	return out, nil
}

func (l *listing) add(in folder, most int) {
	// A folder has no list of runs.
	if in.Runs != nil {
		l.newest[in.Name] = 0
	}
	for _, r := range in.Runs {
		run := store.Key{Job: in.Name, Number: r.Number, Started: time.UnixMilli(int64(r.Timestamp)).UTC()}
		l.runs[run] = r
		l.newest[in.Name] = max(l.newest[in.Name], r.Number)
		if len(in.Runs) == most {
			l.since[in.Name] = run.Started
		}
	}
	for _, j := range in.Jobs {
		l.add(j, most)
	}
}

// probe lists the runs and follows each unfinished one that is new. It says whether Jenkins answers.
func (l *Live) probe(ctx context.Context) {
	limited, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	listed, err := list(limited, l.jenkins, l.reach())
	var now yard
	if err == nil {
		now, err = readYard(limited, l.jenkins)
	}
	var found []*held
	l.set(func() {
		close(l.probed)
		l.probed = make(chan struct{})
		if err != nil {
			l.health = boundary.Health{Error: new(err.Error()), At: l.good}
			return
		}
		l.good = console.Time(time.Now().UnixMilli())
		l.health, l.listed, l.yard = boundary.Health{Ok: true}, listed, now
		for run, as := range listed.runs {
			if as.Building && l.held[run] == nil && !l.outdated(listed, run) {
				found = append(found, l.follow(ctx, run))
			}
		}
	})
	l.once.Do(func() {
		l.loops.Go(func() {
			for _, h := range found {
				<-h.begun
			}
			close(l.first)
		})
	})
}

// reach is how many runs of a job have to be listed to have every one that is known to keep files.
func (l *Live) reach() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	most := latest
	for _, run := range l.known {
		if l.listed != nil && len(run.Files) > len(run.Gone.Files) {
			most = max(most, l.listed.newest[run.Job]-run.Number+1)
		}
	}
	return most
}
