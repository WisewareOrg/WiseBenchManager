package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// ErrUnknown means nothing of that name is held.
var ErrUnknown = errors.New("nothing of that name is held")

// Topic is what a stream keeps current for a page: core, caches, build:<job>#<number>:<page> or
// test:<job>#<number>:<board>:<directory>. One that is unknown is nil.
func (l *Live) Topic(name string) any {
	switch name {
	case "core":
		return l.Overview()
	case "caches":
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.caches
	}
	// Jenkins allows neither # nor : in the name of a job.
	kind, rest, _ := strings.Cut(name, ":")
	job, rest, _ := strings.Cut(rest, "#")
	at := strings.SplitN(rest, ":", 3)
	number, err := strconv.Atoi(at[0])
	if err != nil {
		return nil
	}
	if kind == "build" && len(at) == 2 {
		if p, err := l.Build(job, number, at[1]); err == nil {
			return p
		}
	}
	if kind == "test" && len(at) == 3 {
		if p, err := l.Tests(job, number, at[1], at[2]); err == nil {
			return p
		}
	}
	return nil
}

// Overview is all that is held, the newest first.
func (l *Live) Overview() boundary.Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.snapshot()
}

func (l *Live) snapshot() boundary.Snapshot {
	s := boundary.Snapshot{
		Jenkins: l.health, Agents: l.agents, Queue: l.queue, Builds: []boundary.BuildItem{}, Tests: []boundary.TestRunItem{},
		Coming: []boundary.ComingItem{}, Unread: []boundary.UnreadRun{},
	}
	for k, why := range l.unread {
		s.Unread = append(s.Unread, boundary.UnreadRun{Job: k.job, Number: k.number, Error: why})
	}
	slices.SortFunc(s.Unread, func(a, b boundary.UnreadRun) int {
		return cmp.Or(cmp.Compare(b.Number, a.Number), cmp.Compare(a.Job, b.Job))
	})
	if l.bakery != nil {
		s.Bakery = new(l.caches.Health)
	}
	for _, r := range l.newest() {
		for _, b := range r.Builds {
			s.Builds = append(s.Builds, *b)
		}
		for _, t := range r.Tests {
			s.Tests = append(s.Tests, *t)
		}
		s.Coming = append(s.Coming, r.Coming...)
	}
	slices.SortStableFunc(s.Builds, func(a, b boundary.BuildItem) int { return cmp.Compare(b.StartedAt, a.StartedAt) })
	slices.SortStableFunc(s.Tests, func(a, b boundary.TestRunItem) int { return cmp.Compare(b.StartedAt, a.StartedAt) })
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

// boardOf is a board type as an address has it.
func boardOf(board *string) string { return *cmp.Or(board, new(runs.NoBoard)) }

func (l *Live) link(r *runs.Run) *string {
	return new(fmt.Sprintf("%s%s/%d/", strings.TrimRight(l.links.Jenkins, "/"), upstream.JobPath(r.Job), r.Number))
}

// others lists the run's builds and test runs, without the ones that skip picks.
func others(r *runs.Run, skip func(boundary.OtherItem) bool) []boundary.OtherItem {
	out := []boundary.OtherItem{}
	for _, b := range r.Builds {
		out = append(out, boundary.OtherItem{
			Kind: boundary.KindBuild, Label: b.Label, Board: b.Board, At: b.Page, Verdict: b.Verdict, State: b.State,
		})
	}
	for _, t := range r.Tests {
		out = append(out, boundary.OtherItem{
			Kind: boundary.KindTest, Label: t.Label, Board: t.Board, At: t.Dir, Verdict: t.Verdict, State: t.State,
		})
	}
	return slices.DeleteFunc(out, skip)
}

// run is a run that is held, or one in which there is nothing.
func (l *Live) run(job string, number int) *runs.Run {
	return cmp.Or(l.runs[key{job, number}], &held{run: &runs.Run{}}).run
}

// Build is what the page of one build shows.
func (l *Live) Build(job string, number int, page string) (*boundary.BuildPage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.run(job, number)
	i := slices.IndexFunc(r.Builds, func(b *boundary.BuildItem) bool { return b.Page == page })
	if i < 0 {
		return nil, ErrUnknown
	}
	p := &boundary.BuildPage{
		Build: *r.Builds[i], Steps: []boundary.StepView{}, Tests: []boundary.TestRunItem{}, Coming: []boundary.ComingItem{},
		JenkinsLink: l.link(r),
	}
	board := boardOf(p.Build.Board)
	for _, id := range p.Build.StepIds {
		p.Steps = append(p.Steps, r.Step(id).View())
	}
	for _, t := range r.Tests {
		if boardOf(t.Board) == board && slices.Contains(p.Build.Tests, t.Dir) {
			p.Tests = append(p.Tests, *t)
		}
	}
	for _, c := range r.Coming {
		if c.Board == board && c.Kind == boundary.KindTest {
			p.Coming = append(p.Coming, c)
		}
	}
	p.Others = others(r, func(o boundary.OtherItem) bool { return o.Kind == boundary.KindBuild && o.At == page })
	return p, nil
}

// Tests is what the page of one test run shows.
func (l *Live) Tests(job string, number int, board, dir string) (*boundary.TestPage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.run(job, number)
	t := testOf(r, board, dir)
	if t == nil {
		return nil, ErrUnknown
	}
	p := &boundary.TestPage{Run: *t, JenkinsLink: l.link(r)}
	if i := slices.IndexFunc(r.Builds, func(b *boundary.BuildItem) bool { return boardOf(b.Board) == board }); i >= 0 {
		p.Build = r.Builds[i]
	}
	if t.StepID != nil {
		p.Step = new(r.Step(*t.StepID).View())
		l.earlier(p.Step.Pytest, r, board, dir)
	}
	p.Others = others(r, func(o boundary.OtherItem) bool {
		return boardOf(o.Board) == board && (o.Kind == boundary.KindBuild || o.At == dir)
	})
	return p, nil
}

func testOf(r *runs.Run, board, dir string) *boundary.TestRunItem {
	for _, t := range r.Tests {
		if boardOf(t.Board) == board && t.Dir == dir {
			return t
		}
	}
	return nil
}

// earlier adds to each failed test how it went in the last run of the same suite on the same board that ran it.
func (l *Live) earlier(p *boundary.Pytest, r *runs.Run, board, dir string) {
	wanted := map[string]*boundary.TestRow{}
	for i := range p.Tests {
		if t := &p.Tests[i]; t.State == boundary.CellStateFailed {
			wanted[t.ID] = t
		}
	}
	for _, o := range l.newest() {
		t := testOf(o, board, dir)
		if o.Started >= r.Started || t == nil || t.StepID == nil {
			continue
		}
		for _, test := range o.Step(*t.StepID).Pytest.Tests {
			if row := wanted[test.ID]; row != nil && row.Earlier == nil {
				row.Earlier = &boundary.Earlier{
					Job: o.Job, Number: o.Number, Failed: steps.Cell(test.Outcome) == boundary.CellStateFailed,
				}
			}
		}
	}
}

// reopen runs do with a run and its console, which it reads again from Jenkins when the run is over. What is held
// cannot change while do runs, so do must call nothing else of Live.
func (l *Live) reopen(ctx context.Context, job string, number int, do func(*held) error) error {
	k := key{job, number}
	l.mu.Lock()
	h := l.runs[k]
	if h == nil || h.console != nil {
		defer l.mu.Unlock()
		if h == nil {
			return ErrUnknown
		}
		return do(h)
	}
	l.mu.Unlock()
	again := &held{run: h.run, console: console.New(), report: &steps.Report{}}
	if err := l.report(ctx, k, again.report); err != nil {
		return err
	}
	if err := l.console(ctx, k, again); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keep(k, h, again)
	return do(again)
}

// keep holds a finished run with its console, in the place of the same run without, and lets go of the oldest console.
func (l *Live) keep(k key, h, again *held) {
	if l.runs[k] != h {
		return
	}
	l.runs[k] = again
	l.open = append(l.open, k)
	if len(l.open) > opened {
		if old := l.runs[l.open[0]]; old != nil {
			l.runs[l.open[0]] = &held{run: old.run}
		}
		l.open = l.open[1:]
	}
}

// Log is the console of a run, or of one of its steps, cut to its last lines when last is not zero.
func (l *Live) Log(ctx context.Context, job string, number, step, last int) (out boundary.Log, err error) {
	err = l.reopen(ctx, job, number, func(h *held) error {
		lines := h.console.Text(step)
		out.Total = len(lines)
		if s := h.run.Step(step); s != nil {
			out.Scope = s.Command
		}
		if last > 0 {
			lines = lines[max(0, len(lines)-last):]
		}
		out.Text = strings.Join(lines, "\n")
		return nil
	})
	return out, err
}

// Output is what one test of a run printed after its first lines.
func (l *Live) Output(
	ctx context.Context, job string, number int, board, dir, test string, after int,
) (out boundary.Output, err error) {
	err = l.reopen(ctx, job, number, func(h *held) error {
		t := testOf(h.run, board, dir)
		if t == nil || t.StepID == nil {
			return ErrUnknown
		}
		step := steps.Read(h.console.Step(*t.StepID), h.run.Running, false)
		step.Complete(h.report)
		lines, failure, ok := step.Output(test, h.report)
		if !ok {
			return ErrUnknown
		}
		after = min(max(after, 0), len(lines))
		out = boundary.Output{Lines: append([]string{}, lines[after:]...), Total: len(lines), Failure: append([]string{}, failure...)}
		return nil
	})
	return out, err
}
