package live

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
)

// ErrUnknown means nothing of that name is held.
var ErrUnknown = errors.New("nothing of that name is held")

// Topic is what a stream keeps current for a page: status, core, build:<job>#<number>:<page> or
// test:<job>#<number>:<board>:<directory>. One that is unknown is nil.
func (l *Live) Topic(name string) any {
	switch name {
	case "status":
		return l.status()
	case "core":
		return l.Overview()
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

// status is what every open page is told. It does not know yet of a figure that cannot be kept.
func (l *Live) status() boundary.Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	return boundary.Status{Jenkins: l.health, Keeping: boundary.Keeping{Ok: true}, History: l.history}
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

// others lists the run's builds and test runs, without the test run of one page and the build it tested.
func others(r *runs.Run, board, dir string) []boundary.OtherItem {
	out := []boundary.OtherItem{}
	for _, b := range r.Builds {
		if boardOf(b.Board) != board {
			out = append(out, boundary.OtherItem{Kind: boundary.KindBuild, Label: b.Label, Board: b.Board, At: b.Page})
		}
	}
	for _, t := range r.Tests {
		if boardOf(t.Board) != board || t.Dir != dir {
			out = append(out, boundary.OtherItem{Kind: boundary.KindTest, Label: t.Label, Board: t.Board, At: t.Dir})
		}
	}
	return out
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
	p := &boundary.TestPage{Run: *t}
	if i := slices.IndexFunc(r.Builds, func(b *boundary.BuildItem) bool { return boardOf(b.Board) == board }); i >= 0 {
		p.Build = r.Builds[i]
	}
	if t.StepID != nil {
		p.Step = new(r.Step(*t.StepID).View())
	}
	p.Others = others(r, board, dir)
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
