// Package live holds what the pages show and keeps it current from Jenkins and bakery in one loop. Requests are
// answered from here and never wait for either, except to read again a finished run's console.
package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

const (
	// period is how often Jenkins is asked, and cachePeriod bakery.
	period      = 3 * time.Second
	cachePeriod = time.Minute
	// depth is how many runs of a job are shown, and opened how many finished consoles are kept at hand.
	depth  = 30
	opened = 3
)

// Health says whether an upstream answers.
type Health struct {
	OK    bool    `json:"ok"`
	Error *string `json:"error"`
	// At is when the data shown was read, while the upstream does not answer.
	At console.Time `json:"at"`
}

// Agent is a machine of Jenkins.
type Agent struct {
	Name   string   `json:"name"`
	Labels []string `json:"labels"`
	// State is busy, idle or offline.
	State   string   `json:"state"`
	Reason  *string  `json:"offlineReason"`
	Running *Running `json:"running"`
}

// Running is the run a machine works on.
type Running struct {
	Job     string `json:"job"`
	Number  int    `json:"number"`
	Display string `json:"display"`
}

// Queued is a run that waits in Jenkins' queue.
type Queued struct {
	ID    int          `json:"id"`
	Job   string       `json:"job"`
	Why   string       `json:"why"`
	Since console.Time `json:"since"`
	Stuck bool         `json:"stuck"`
}

type key struct {
	job    string
	number int
}

// held is a run as far as it has been read.
type held struct {
	run     *runs.Run
	console *console.Console
	report  *steps.Report
	read    upstream.Chunk
}

// Live holds what the pages show.
type Live struct {
	jenkins upstream.Jenkins
	bakery  *upstream.Bakery
	// links are the addresses a browser reaches Jenkins and bakery at.
	links Links

	mu      sync.Mutex
	runs    map[key]*held
	agents  []Agent
	queue   []Queued
	health  Health
	good    console.Time
	caches  CacheState
	changed chan struct{}
	first   chan struct{}
	// open holds the consoles of finished runs read again, the oldest first.
	open []key
}

// Links are the addresses a browser reaches the upstreams at; empty for no link.
type Links struct{ Jenkins, Bakery string }

// New makes a Live; bakery is nil when there is none.
func New(jenkins upstream.Jenkins, bakery *upstream.Bakery, links Links) *Live {
	l := &Live{
		jenkins: jenkins, bakery: bakery, links: links, runs: map[key]*held{}, health: Health{OK: true},
		changed: make(chan struct{}), first: make(chan struct{}), agents: []Agent{}, queue: []Queued{},
	}
	l.caches = CacheState{Health: Health{Error: new("Bakery is not configured")}}
	if bakery != nil {
		l.caches = CacheState{Health: Health{OK: true}, Link: known(links.Bakery)}
	}
	return l
}

func known(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Run keeps everything current until the context ends.
func (l *Live) Run(ctx context.Context) {
	if l.bakery != nil {
		go every(ctx, cachePeriod, l.refreshCaches)
	}
	once := sync.OnceFunc(func() { close(l.first) })
	every(ctx, period, func(ctx context.Context) {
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

func every(ctx context.Context, wait time.Duration, do func(context.Context)) {
	for ctx.Err() == nil {
		do(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func healthOf(err error, good console.Time) Health {
	if err == nil {
		return Health{OK: true}
	}
	return Health{Error: new(err.Error()), At: good}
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

// First waits until Jenkins has been read once, or the context ends.
func (l *Live) First(ctx context.Context) {
	select {
	case <-l.first:
	case <-ctx.Done():
	}
}

// refresh is one pass: the runs of every job, the machines and the queue, then each run that is not read to its end.
func (l *Live) refresh(ctx context.Context) error {
	listed, err := l.list(ctx)
	if err != nil {
		return err
	}
	if err := l.machines(ctx); err != nil {
		return err
	}
	var failed error
	for _, k := range slices.SortedFunc(maps.Keys(listed), func(a, b key) int {
		return cmp.Or(cmp.Compare(b.number, a.number), cmp.Compare(a.job, b.job))
	}) {
		if err := l.follow(ctx, k); err != nil {
			failed = cmp.Or(failed, err)
		}
	}
	l.set(func() {
		maps.DeleteFunc(l.runs, func(k key, _ *held) bool { return !listed[k] })
	})
	return failed
}

// job is a job, or a folder of jobs.
type job struct {
	Name string `json:"fullName"`
	Runs []struct {
		Number int `json:"number"`
	} `json:"builds"`
	Jobs []job `json:"jobs"`
}

func (l *Live) list(ctx context.Context) (map[key]bool, error) {
	fields := fmt.Sprintf("fullName,builds[number]{0,%d}", depth)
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
				out[key{j.Name, r.Number}] = true
			}
			walk(j.Jobs)
		}
	}
	walk(root.Jobs)
	return out, nil
}

func (l *Live) machines(ctx context.Context) error {
	var nodes struct {
		Computers []struct {
			Name      string `json:"displayName"`
			Offline   bool   `json:"offline"`
			Reason    string `json:"offlineCauseReason"`
			Executors int    `json:"numExecutors"`
			Labels    []struct {
				Name string `json:"name"`
			} `json:"assignedLabels"`
			Work []struct {
				Run *struct {
					URL  string `json:"url"`
					Name string `json:"fullDisplayName"`
				} `json:"currentExecutable"`
			} `json:"executors"`
		} `json:"computer"`
	}
	var queue struct {
		Items []struct {
			ID    int          `json:"id"`
			Why   string       `json:"why"`
			Since console.Time `json:"inQueueSince"`
			Stuck bool         `json:"stuck"`
			Task  struct {
				Name string `json:"name"`
				URL  string `json:"url"`
			} `json:"task"`
		} `json:"items"`
	}
	err := l.jenkins.JSON(ctx, "/computer/api/json?tree=computer[displayName,offline,offlineCauseReason,numExecutors,"+
		"assignedLabels[name],executors[currentExecutable[url,fullDisplayName]]]", &nodes)
	if err != nil {
		return err
	}
	if err := l.jenkins.JSON(ctx, "/queue/api/json?tree=items[id,why,inQueueSince,stuck,task[name,url]]", &queue); err != nil {
		return err
	}
	agents, queued := []Agent{}, []Queued{}
	for _, c := range nodes.Computers {
		if c.Executors == 0 {
			continue
		}
		a := Agent{Name: c.Name, Labels: []string{}, State: "idle"}
		for _, label := range c.Labels {
			if label.Name != c.Name {
				a.Labels = append(a.Labels, label.Name)
			}
		}
		for _, w := range c.Work {
			if w.Run == nil || a.State == "busy" {
				continue
			}
			a.State = "busy"
			if name, number := upstream.JobOf(w.Run.URL); number != 0 {
				a.Running = &Running{name, number, cmp.Or(w.Run.Name, fmt.Sprintf("%s #%d", name, number))}
			}
		}
		if c.Offline {
			a.State, a.Reason = "offline", known(c.Reason)
		}
		agents = append(agents, a)
	}
	for _, q := range queue.Items {
		name, _ := upstream.JobOf(q.Task.URL)
		queued = append(queued, Queued{q.ID, cmp.Or(name, q.Task.Name), q.Why, q.Since, q.Stuck})
	}
	l.set(func() { l.agents, l.queue = agents, queued })
	return nil
}

// follow brings one run up to date; one that is over and read costs nothing.
func (l *Live) follow(ctx context.Context, k key) error {
	l.mu.Lock()
	h := l.runs[k]
	l.mu.Unlock()
	if h != nil && !h.run.Running {
		return nil
	}
	if h == nil {
		h = &held{console: console.New()}
	}
	at := fmt.Sprintf("%s/%d", upstream.JobPath(k.job), k.number)
	from := runs.Source{Job: k.job, Console: h.console}
	err := l.jenkins.JSON(ctx, at+"/api/json?tree=number,result,building,timestamp,actions[lastBuiltRevision[SHA1]]", &from.Build)
	if errors.Is(err, upstream.ErrNotFound) {
		// The list drops a run that is gone; while Jenkins restarts it can say so of one that is not.
		return nil
	}
	if err != nil {
		return err
	}
	var described struct {
		Stages []runs.Reported `json:"stages"`
	}
	if err := optional(l.jenkins.JSON(ctx, at+"/wfapi/describe", &described)); err != nil {
		return err
	}
	from.Reported = described.Stages
	if err := optional(l.jenkins.JSON(ctx, at+"/wfapi/artifacts", &from.Artifacts)); err != nil {
		return err
	}
	if !from.Build.Building {
		if from.Report, err = l.report(ctx, k); err != nil {
			return err
		}
	}
	if err := l.console(ctx, k, h); err != nil {
		return err
	}
	run := runs.Read(from)
	l.set(func() {
		h.run = run
		if !run.Running {
			h.console = nil
		}
		l.runs[k] = h
	})
	return nil
}

// optional leaves out what a run does not have.
func optional(err error) error {
	if errors.Is(err, upstream.ErrNotFound) {
		return nil
	}
	return err
}

func (l *Live) report(ctx context.Context, k key) (*steps.Report, error) {
	r := &steps.Report{}
	return r, optional(l.jenkins.JSON(ctx, fmt.Sprintf(
		"%s/%d/testReport/api/json?tree=suites[cases[className,name,status,duration,errorDetails,errorStackTrace]]",
		upstream.JobPath(k.job), k.number), r))
}

// console reads what a run has printed since the last time.
func (l *Live) console(ctx context.Context, k key, h *held) error {
	for {
		chunk, err := l.jenkins.Console(ctx, k.job, k.number, h.read)
		if err != nil {
			return err
		}
		more := chunk.Next > h.read.Next
		if more {
			l.mu.Lock()
			h.console.Read(chunk.HTML)
			l.mu.Unlock()
		}
		chunk.HTML = ""
		h.read = chunk
		// A run that goes on says that more is to come even when all that there is has been read.
		if !more || !chunk.More {
			return nil
		}
	}
}

// CacheState is what bakery said last.
type CacheState struct {
	Health Health           `json:"health"`
	Data   *upstream.Caches `json:"data"`
	// Link is bakery's own page.
	Link *string `json:"link"`
}

func (l *Live) refreshCaches(ctx context.Context) {
	data, err := l.bakery.Caches(ctx)
	l.set(func() {
		if err == nil {
			l.caches.Data = data
			l.caches.Health = Health{OK: true, At: console.Time(time.Now().UnixMilli())}
			return
		}
		l.caches.Health = Health{Error: new(err.Error()), At: l.caches.Health.At}
	})
}

// Download opens a file of a run that is held and says it archived it.
func (l *Live) Download(job string, number int, path string) (at string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.runs[key{job, number}]
	if h == nil || !slices.ContainsFunc(h.run.Artifacts, func(a runs.Artifact) bool { return a.Path == path }) {
		return "", false
	}
	return path[strings.LastIndex(path, "/")+1:], true
}
