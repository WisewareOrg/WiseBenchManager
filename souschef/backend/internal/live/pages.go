package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// ErrUnknown means nothing of that name is held.
var ErrUnknown = errors.New("nothing of that name is held")

// NoBoard is how an address names a board type that cannot be told.
const NoBoard = "unknown"

// Snapshot is what every page needs: all the builds and test runs, the machines and the queue.
type Snapshot struct {
	Jenkins Health `json:"jenkins"`
	// Bakery is null when there is none.
	Bakery *Health           `json:"bakery"`
	Agents []Agent           `json:"agents"`
	Queue  []Queued          `json:"queue"`
	Builds []*runs.BuildItem `json:"builds"`
	Tests  []*runs.TestItem  `json:"tests"`
	Coming []runs.Coming     `json:"coming"`
}

// Other is another build or test run of the same Jenkins run.
type Other struct {
	Kind    string      `json:"kind"`
	Label   string      `json:"label"`
	Board   *string     `json:"board"`
	Dir     *string     `json:"dir"`
	Verdict string      `json:"verdict"`
	State   steps.State `json:"state"`
}

// BuildPage is what the page of one build shows.
type BuildPage struct {
	Build  *runs.BuildItem  `json:"build"`
	Steps  []*steps.Step    `json:"steps"`
	Tests  []*runs.TestItem `json:"tests"`
	Coming []runs.Coming    `json:"coming"`
	Others []Other          `json:"others"`
	Link   *string          `json:"jenkinsLink"`
}

// TestPage is what the page of one test run shows.
type TestPage struct {
	Run *runs.TestItem `json:"run"`
	// Step is null when the stage stopped before pytest started, and Build when the run built no image.
	Step   *steps.Step     `json:"step"`
	Build  *runs.BuildItem `json:"build"`
	Others []Other         `json:"others"`
	Link   *string         `json:"jenkinsLink"`
}

// Topic is what a page asks to be kept current: core, caches, build:<job>#<number>:<board> or
// test:<job>#<number>:<board>:<directory>. An unknown one is nil.
func (l *Live) Topic(name string) any {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch name {
	case "core":
		return l.snapshot()
	case "caches":
		return l.caches
	}
	kind, rest, _ := strings.Cut(name, ":")
	at := strings.LastIndex(rest, "#")
	if at < 0 {
		return nil
	}
	parts := strings.SplitN(rest[at+1:], ":", 3)
	number, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil
	}
	h := l.runs[key{rest[:at], number}]
	switch {
	case h == nil:
	case kind == "build" && len(parts) == 2:
		if p := l.buildPage(h.run, parts[1]); p != nil {
			return p
		}
	case kind == "test" && len(parts) == 3:
		if p := l.testPage(h.run, parts[1], parts[2]); p != nil {
			return p
		}
	}
	return nil
}

func (l *Live) snapshot() Snapshot {
	s := Snapshot{
		Jenkins: l.health, Agents: l.agents, Queue: l.queue, Builds: []*runs.BuildItem{}, Tests: []*runs.TestItem{},
		Coming: []runs.Coming{},
	}
	if l.bakery != nil {
		s.Bakery = &l.caches.Health
	}
	for _, r := range l.newest() {
		s.Builds = append(s.Builds, r.Builds...)
		s.Tests = append(s.Tests, r.Tests...)
		s.Coming = append(s.Coming, r.Coming...)
	}
	slices.SortStableFunc(s.Builds, func(a, b *runs.BuildItem) int { return cmp.Compare(b.Started, a.Started) })
	slices.SortStableFunc(s.Tests, func(a, b *runs.TestItem) int { return cmp.Compare(b.Started, a.Started) })
	return s
}

// newest lists the runs held, the newest first.
func (l *Live) newest() []*runs.Run {
	var out []*runs.Run
	for _, h := range l.runs {
		out = append(out, h.run)
	}
	slices.SortFunc(out, func(a, b *runs.Run) int {
		return cmp.Or(cmp.Compare(b.Started, a.Started), cmp.Compare(b.Number, a.Number), cmp.Compare(a.Job, b.Job))
	})
	return out
}

func onBoard(board *string, name string) bool {
	return board == nil && name == NoBoard || board != nil && *board == name
}

func (l *Live) link(r *runs.Run) *string {
	if l.links.Jenkins == "" {
		return nil
	}
	return new(fmt.Sprintf("%s%s/%d/", strings.TrimRight(l.links.Jenkins, "/"), upstream.JobPath(r.Job), r.Number))
}

// others lists the run's builds and test runs, without the ones that skip picks.
func others(r *runs.Run, skip func(Other) bool) []Other {
	out := []Other{}
	for _, b := range r.Builds {
		out = append(out, Other{"build", b.Label, b.Board, nil, b.Verdict, b.State})
	}
	for _, t := range r.Tests {
		out = append(out, Other{"test", t.Label, t.Board, &t.Dir, t.Verdict, t.State})
	}
	return slices.DeleteFunc(out, skip)
}

func (l *Live) buildPage(r *runs.Run, board string) *BuildPage {
	i := slices.IndexFunc(r.Builds, func(b *runs.BuildItem) bool { return onBoard(b.Board, board) })
	if i < 0 {
		return nil
	}
	p := &BuildPage{Build: r.Builds[i], Steps: []*steps.Step{}, Tests: []*runs.TestItem{}, Coming: []runs.Coming{}, Link: l.link(r)}
	for _, id := range p.Build.Steps {
		p.Steps = append(p.Steps, r.Step(id))
	}
	for _, t := range r.Tests {
		if onBoard(t.Board, board) {
			p.Tests = append(p.Tests, t)
		}
	}
	for _, c := range r.Coming {
		if c.Board == board && c.Kind == "test" {
			p.Coming = append(p.Coming, c)
		}
	}
	p.Others = others(r, func(o Other) bool { return o.Kind == "build" && onBoard(o.Board, board) })
	return p
}

func (l *Live) testPage(r *runs.Run, board, dir string) *TestPage {
	t := testOf(r, board, dir)
	if t == nil {
		return nil
	}
	p := &TestPage{Run: t, Link: l.link(r)}
	if i := slices.IndexFunc(r.Builds, func(b *runs.BuildItem) bool { return onBoard(b.Board, board) }); i >= 0 {
		p.Build = r.Builds[i]
	}
	if t.Step != nil {
		p.Step = l.earlier(r.Step(*t.Step), r, board, dir)
	}
	p.Others = others(r, func(o Other) bool { return onBoard(o.Board, board) && (o.Kind == "build" || *o.Dir == dir) })
	return p
}

func testOf(r *runs.Run, board, dir string) *runs.TestItem {
	for _, t := range r.Tests {
		if onBoard(t.Board, board) && t.Dir == dir {
			return t
		}
	}
	return nil
}

// earlier adds to each failed test how it went in the last run of the same suite on the same board that ran it.
func (l *Live) earlier(s *steps.Step, r *runs.Run, board, dir string) *steps.Step {
	bad := func(outcome string) bool { return outcome == steps.Failed || outcome == steps.Errored }
	if !slices.ContainsFunc(s.Pytest.Tests, func(t steps.Test) bool { return bad(t.Outcome) }) {
		return s
	}
	found := map[string]*steps.Earlier{}
	for _, o := range l.newest() {
		t := testOf(o, board, dir)
		if o.Started >= r.Started || t == nil || t.Step == nil {
			continue
		}
		for _, test := range o.Step(*t.Step).Pytest.Tests {
			if found[test.ID] == nil {
				found[test.ID] = &steps.Earlier{Job: o.Job, Number: o.Number, Failed: bad(test.Outcome)}
			}
		}
	}
	step, suite := *s, *s.Pytest
	suite.Tests = slices.Clone(suite.Tests)
	for i, t := range suite.Tests {
		if bad(t.Outcome) {
			suite.Tests[i].Earlier = found[t.ID]
		}
	}
	step.Pytest = &suite
	return &step
}

// reopen gives a run with its console, reading that again from Jenkins when the run is over. The run is locked until
// done is called.
func (l *Live) reopen(ctx context.Context, job string, number int) (h *held, done func(), err error) {
	k := key{job, number}
	l.mu.Lock()
	h = l.runs[k]
	if h == nil {
		l.mu.Unlock()
		return nil, nil, ErrUnknown
	}
	if h.console != nil {
		return h, l.mu.Unlock, nil
	}
	l.mu.Unlock()
	again := &held{run: h.run, console: console.New()}
	if again.report, err = l.report(ctx, k); err != nil {
		return nil, nil, err
	}
	if err := l.console(ctx, k, again); err != nil {
		return nil, nil, err
	}
	l.mu.Lock()
	if l.runs[k] == h {
		l.runs[k] = again
		l.open = append(l.open, k)
		if len(l.open) > opened {
			if old := l.runs[l.open[0]]; old != nil {
				l.runs[l.open[0]] = &held{run: old.run}
			}
			l.open = l.open[1:]
		}
	}
	return again, l.mu.Unlock, nil
}

// Log is a part of a console.
type Log struct {
	// Scope is the command of the step whose output it is, or empty for the whole console.
	Scope string `json:"scope"`
	Total int    `json:"total"`
	Text  string `json:"text"`
}

// Log is the console of a run, or of one of its steps, cut to its last lines when most is not zero.
func (l *Live) Log(ctx context.Context, job string, number, step, most int) (Log, error) {
	h, done, err := l.reopen(ctx, job, number)
	if err != nil {
		return Log{}, err
	}
	defer done()
	lines := h.console.Text(step)
	out := Log{Total: len(lines)}
	if s := h.run.Step(step); s != nil {
		out.Scope = s.Command
	}
	if most > 0 {
		lines = lines[max(0, len(lines)-most):]
	}
	out.Text = strings.Join(lines, "\n")
	return out, nil
}

// Output is what one test printed, from a line on, and its failure.
type Output struct {
	Lines   []string `json:"lines"`
	Total   int      `json:"total"`
	Failure []string `json:"failure"`
}

// Output is what one test of a run printed after its first lines.
func (l *Live) Output(ctx context.Context, job string, number int, board, dir, test string, after int) (Output, error) {
	h, done, err := l.reopen(ctx, job, number)
	if err != nil {
		return Output{}, err
	}
	defer done()
	t := testOf(h.run, board, dir)
	if t == nil || t.Step == nil {
		return Output{}, ErrUnknown
	}
	for _, stage := range h.console.Stages(!h.run.Running) {
		for _, s := range stage.Steps {
			if s.ID != *t.Step {
				continue
			}
			step := steps.Read(s, h.run.Running, false)
			step.Complete(h.report)
			lines, failure, ok := step.Output(test, h.report)
			if !ok {
				return Output{}, ErrUnknown
			}
			after = min(max(after, 0), len(lines))
			return Output{append([]string{}, lines[after:]...), len(lines), append([]string{}, failure...)}, nil
		}
	}
	return Output{}, ErrUnknown
}
