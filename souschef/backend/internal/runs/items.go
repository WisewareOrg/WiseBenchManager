package runs

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/words"
)

// NoBoard stands in an address for a board type that cannot be told.
const NoBoard = "unknown"

// items finds the builds and the test runs in the stages, names them from the plan and lists what is still to come.
func (r *Run) items(lanes []string) {
	for i := range r.stages {
		r.add(&r.stages[i], lanes)
	}
	r.name()
	for _, t := range r.Tests {
		t.Verdict = cmp.Or(t.Verdict, verdict(t))
		if i := slices.IndexFunc(r.Builds, func(b *boundary.BuildItem) bool { return same(b.Board, t.Board) }); i >= 0 {
			r.Builds[i].Tests = append(r.Builds[i].Tests, t.Dir)
		}
	}
	if r.Running {
		r.coming()
	}
}

func same(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// add lists what a stage is: a build, one test run for each pytest session, or, when it did neither yet, what the plan
// says comes next.
func (r *Run) add(s *stage, lanes []string) {
	first := !slices.ContainsFunc(r.stages, func(x stage) bool {
		return x.lane == s.lane && x.ID < s.ID && len(x.steps) > 0
	})
	if s.state == boundary.StateNotreached || s.Agent == "" && len(s.steps) == 0 && !first {
		return
	}
	builds := slices.ContainsFunc(s.steps, func(x steps.Step) bool { return x.BitBake != nil })
	tests := false
	for i := range s.steps {
		if s.steps[i].Pytest != nil {
			r.test(s, r.session(s, &s.steps[i], !tests && !builds))
			tests = true
		}
	}
	if builds || !tests && r.next(s.lane, first) == boundary.KindBuild {
		b := r.build(s, lanes)
		b.Page = unused(cmp.Or(s.lane, NoBoard), func(page string) bool {
			return slices.ContainsFunc(r.Builds, func(o *boundary.BuildItem) bool { return o.Page == page })
		})
		r.Builds = append(r.Builds, b)
		r.parts = append(r.parts, part{&b.Item, boundary.KindBuild, s.ID})
	} else if !tests {
		r.test(s, r.unstarted(s))
	}
}

func (r *Run) test(s *stage, t *boundary.TestRunItem) {
	t.Dir = unused(t.Dir, func(dir string) bool {
		return slices.ContainsFunc(r.Tests, func(o *boundary.TestRunItem) bool { return same(o.Board, t.Board) && o.Dir == dir })
	})
	r.Tests = append(r.Tests, t)
	r.parts = append(r.parts, part{&t.Item, boundary.KindTest, s.ID})
}

// unused is the name, or, when it is taken, the name with ~2 or the next number that is free.
func unused(name string, taken func(string) bool) string {
	out := name
	for n := 2; taken(out); n++ {
		out = name + "~" + strconv.Itoa(n)
	}
	return out
}

// next is the kind of the declared step that follows those already found; without one, a lane's first stage is a build.
func (r *Run) next(lane string, first bool) boundary.Kind {
	if d, have := r.declared(lane), len(r.of(boundary.Known(lane))); have < len(d) {
		return d[have].Kind
	}
	if first {
		return boundary.KindBuild
	}
	return boundary.KindTest
}

func (r *Run) item(s *stage) boundary.Item {
	revision := r.revision
	if s.Revision.Commit != "" {
		revision = console.Revision{Commit: s.Revision.Commit, Message: cmp.Or(s.Revision.Message, revision.Message)}
	}
	return boundary.Item{
		Job: r.Job, Number: r.Number, Board: boundary.Known(s.lane), StartedAt: s.from, WaitedMs: s.waited,
		Agent: boundary.Known(s.Agent), Commit: boundary.Known(revision.Commit),
		CommitMessage: boundary.Known(revision.Message), RunRunning: r.Running,
	}
}

// end sets when an item ended, and how long it took when its start is known too.
func end(i *boundary.Item, at console.Time) {
	i.EndedAt = at
	if at != 0 && i.StartedAt != 0 {
		i.DurationMs = new(int64(at - i.StartedAt))
	}
}

// unfinished is the state of a stage that did none of the work it was for.
func (s *stage) unfinished() boundary.State {
	if s.state == boundary.StateRunning || s.state == boundary.StateAborted {
		return s.state
	}
	return boundary.StateFailed
}

func (s *stage) stoppedAt() string {
	if len(s.steps) == 0 {
		return "Stopped before its first step"
	}
	last := s.steps[len(s.steps)-1]
	for _, x := range slices.Backward(s.steps) {
		if x.State == boundary.StateFailed || x.State == boundary.StateAborted {
			last = x
			break
		}
	}
	return "Stopped at " + words.Command(last.Command)
}

func (r *Run) build(s *stage, lanes []string) *boundary.BuildItem {
	b := &boundary.BuildItem{Item: r.item(s), BuildPart: boundary.BuildPart{Tests: []string{}, StepIds: []int{}}}
	b.Label = "Build"
	b.Image = r.image(s.lane, lanes)
	var bake []steps.Step
	var pushes []int
	var last console.Time
	var push *boundary.CachePush
	for _, x := range s.steps {
		switch {
		case x.BitBake != nil:
			bake = append(bake, x)
			b.StepIds = append(b.StepIds, x.ID)
		case x.Push != nil:
			pushes, push = append(pushes, x.ID), cmp.Or(push, x.Push)
		default:
			continue
		}
		last = max(last, x.Last)
	}
	b.StepIds = append(b.StepIds, pushes...)
	b.State = s.unfinished()
	if len(bake) > 0 {
		b.State, b.Cache = worst(bake), cache(bake, push)
	}
	var now *bitbake.Call
	for _, x := range bake {
		if x.State == boundary.StateRunning {
			now = x.BitBake
		}
	}
	if now != nil && now.Tasks != nil {
		b.Tasks = &boundary.TaskCount{Done: now.Tasks.Done, Total: now.Tasks.Total, Running: len(now.Running)}
		b.Progress = new(percent(now.Tasks.Done, now.Tasks.Total))
	}
	if b.State != boundary.StateRunning {
		end(&b.Item, cmp.Or(last, s.ended))
	}
	b.Verdict = built(b, s, bake, now)
	if len(bake) == 0 && b.State != boundary.StateRunning {
		b.StoppedAt = &b.Verdict
	}
	return b
}

func percent(part, whole int) float64 { return float64(part) / float64(max(whole, 1)) * 100 }

// built puts in words where the build is or how it ended.
func built(b *boundary.BuildItem, s *stage, bake []steps.Step, now *bitbake.Call) string {
	switch {
	case b.State == boundary.StateAborted, len(bake) == 0 && b.State == boundary.StateFailed:
		return s.stoppedAt()
	case len(bake) == 0 && s.Agent == "" && len(s.steps) == 0:
		return "Waiting for the machine"
	case len(bake) == 0:
		return "Getting ready to build"
	case now != nil && now.Tasks != nil:
		return fmt.Sprintf("Building, %.0f%% of tasks done", math.Floor(percent(now.Tasks.Done, now.Tasks.Total)))
	case now != nil && now.Setscene != nil:
		return "Restoring from the cache"
	case now != nil:
		return "BitBake is " + string(now.Phase)
	case b.State == boundary.StateFailed:
		return failed(bake)
	case b.Cache.HitRate != nil:
		return fmt.Sprintf("Built, %.0f%% from the cache", *b.Cache.HitRate*100)
	}
	return "Built"
}

// failed counts what went wrong in the BitBake calls: the tasks that failed, else the errors.
func failed(bake []steps.Step) string {
	tasks, errors := 0, 0
	for _, x := range bake {
		for _, t := range x.BitBake.Ran {
			if t.Failed {
				tasks++
			}
		}
		for _, i := range x.BitBake.Issues {
			if i.Level == "ERROR" {
				errors++
			}
		}
	}
	switch {
	case tasks > 0:
		return "BitBake: " + words.Plural(tasks, "task") + " failed"
	case errors > 0:
		return "BitBake: " + words.Plural(errors, "error")
	}
	return "BitBake failed"
}

// cache adds up what the BitBake calls of a build wanted.
func cache(bake []steps.Step, push *boundary.CachePush) *boundary.CacheUse {
	c := &boundary.CacheUse{Push: push}
	for _, x := range bake {
		if n := x.BitBake.Sstate; n != nil {
			c.Wanted += n.Wanted
			c.Reused += n.Local + n.Mirrors
			c.Missed += n.Missed
		}
	}
	if c.Wanted > 0 {
		c.HitRate = new(float64(c.Reused) / float64(c.Wanted))
	}
	return c
}

// image is the first file archived for a board type: any file when the run has only one, else the first that names it.
// A file that names two board types, one within the other, is of the longer.
func (r *Run) image(lane string, lanes []string) *boundary.Artifact {
	for i, a := range r.Artifacts {
		if strings.HasPrefix(a.Path, "records/") {
			continue
		}
		longer := func(o string) bool {
			return len(o) > len(lane) && strings.Contains(o, lane) && strings.Contains(a.Path, o)
		}
		if len(lanes) < 2 || lane == "" || strings.Contains(a.Path, lane) && !slices.ContainsFunc(lanes, longer) {
			return &r.Artifacts[i]
		}
	}
	return nil
}

// session is the test run of one pytest step.
func (r *Run) session(s *stage, x *steps.Step, first bool) *boundary.TestRunItem {
	suite := cmp.Or(words.Suite(x.Command), "tests")
	t := emptyTest(r.item(s), suite)
	t.StepID, t.Label = &x.ID, words.Name(suite)+" tests"
	t.State, t.StartedAt = x.State, x.Started
	end(&t.Item, x.Ended)
	if !first {
		t.WaitedMs = 0
	}
	if len(x.Pytest.Tests) > 0 {
		listed(t, x)
	} else {
		unlisted(t, x.Pytest)
	}
	t.Failing = t.Failing[:min(5, len(t.Failing))]
	count(t, x.Pytest)
	return t
}

func emptyTest(i boundary.Item, dir string) *boundary.TestRunItem {
	return &boundary.TestRunItem{
		Item: i, TestPart: boundary.TestPart{Dir: dir, Failing: []boundary.NamedTest{}, Cells: []boundary.Cell{}},
	}
}

// listed takes the tests a run names.
func listed(t *boundary.TestRunItem, x *steps.Step) {
	for _, test := range x.Pytest.Tests {
		_, name, tag := words.Test(test.ID)
		c := boundary.Cell{State: steps.Cell(test.Outcome), Ms: test.Took}
		switch c.State {
		case boundary.CellStateFailed:
			t.Failing = append(t.Failing, boundary.NamedTest{ID: test.ID, Name: name, Tag: tag})
		case boundary.CellStateRunning:
			t.Current = &boundary.CurrentTest{Name: name, Tag: tag, StartedAt: test.Started}
			if test.Started != 0 {
				c.Ms = new(time.Now().UnixMilli() - int64(test.Started))
			}
		case boundary.CellStatePassed, boundary.CellStateSkipped:
		}
		t.Cells = append(t.Cells, c)
	}
}

// unlisted takes the results per file and the failures of a run that names no tests.
func unlisted(t *boundary.TestRunItem, p *steps.Pytest) {
	for _, f := range p.Files {
		for _, outcome := range f.Results {
			t.Cells = append(t.Cells, boundary.Cell{State: steps.Cell(outcome)})
		}
	}
	for _, u := range p.Unnamed {
		t.Failing = append(t.Failing, u.Named())
	}
}

// count takes the suite's own numbers where it gave them, else counts what is drawn.
func count(t *boundary.TestRunItem, p *steps.Pytest) {
	drawn := map[boundary.CellState]int{}
	for i := range t.Cells {
		c := &t.Cells[i]
		drawn[c.State]++
		if c.State == boundary.CellStateRunning && t.State != boundary.StateRunning {
			// It was cut off with its run.
			*c = boundary.Cell{State: boundary.CellStateSkipped}
		}
	}
	n := &t.Counts
	n.Passed, n.Failed = drawn[boundary.CellStatePassed], drawn[boundary.CellStateFailed]
	n.Skipped, n.Done = drawn[boundary.CellStateSkipped], len(t.Cells)-drawn[boundary.CellStateRunning]
	if p.Counts != nil {
		n.Failed = p.Counts["failed"] + p.Counts["error"]
		for word, into := range map[string]*int{"passed": &n.Passed, "skipped": &n.Skipped} {
			if said, ok := p.Counts[word]; ok {
				*into = said
			}
		}
		n.Total = new(max(len(t.Cells), n.Passed+n.Failed+n.Skipped))
	}
	if p.Selected > 0 {
		n.Total = &p.Selected
	}
	if t.State == boundary.StateRunning && n.Total != nil {
		t.Progress = new(percent(n.Done, *n.Total))
	}
}

// unstarted is a test run whose stage has not come to pytest, or stopped before it.
func (r *Run) unstarted(s *stage) *boundary.TestRunItem {
	t := emptyTest(r.item(s), cmp.Or(words.Slug(s.Name), "stage"))
	t.Label, t.State = words.Stage(s.Name), s.unfinished()
	end(&t.Item, s.ended)
	if t.State != boundary.StateRunning {
		t.Verdict = s.stoppedAt()
		t.StoppedAt = &t.Verdict
		return t
	}
	t.Verdict = "Getting ready"
	if n := len(s.steps); n > 0 {
		t.Verdict += ": " + words.Command(s.steps[n-1].Command)
	}
	return t
}

func verdict(t *boundary.TestRunItem) string {
	total := "?"
	if t.Counts.Total != nil {
		total = strconv.Itoa(*t.Counts.Total)
	}
	switch t.State { //nolint:exhaustive // the other states are of a session that ended well
	case boundary.StateRunning:
		text := fmt.Sprintf("%s, %d of %s done", words.Capital(t.Label), t.Counts.Done, total)
		if t.Counts.Failed > 0 {
			text += fmt.Sprintf(", %d failed", t.Counts.Failed)
		}
		return text
	case boundary.StateAborted:
		return fmt.Sprintf("%s stopped, %d of %s done", words.Capital(t.Label), t.Counts.Done, total)
	case boundary.StateFailed:
		if t.Counts.Total == nil {
			total = strconv.Itoa(t.Counts.Done)
		}
		return fmt.Sprintf("%d of %s %s failed", t.Counts.Failed, total, strings.ToLower(t.Label))
	}
	return words.Plural(t.Counts.Passed, "test") + " passed"
}

// of lists a board type's builds and test runs, the earliest first.
func (r *Run) of(board *string) []part {
	out := slices.DeleteFunc(slices.Clone(r.parts), func(p part) bool { return !same(p.Board, board) })
	slices.SortStableFunc(out, func(a, b part) int {
		return cmp.Or(cmp.Compare(a.StartedAt, b.StartedAt), cmp.Compare(a.stage, b.stage))
	})
	return out
}

// name takes each item's label, agent label and place from the plan, matched by kind in the order they ran.
func (r *Run) name() {
	done := map[string]bool{}
	for _, s := range r.stages {
		if done[s.lane] {
			continue
		}
		done[s.lane] = true
		declared := r.declared(s.lane)
		used := make([]bool, len(declared))
		for position, x := range r.of(boundary.Known(s.lane)) {
			at := 0
			for at < len(declared) && (used[at] || declared[at].Kind != x.kind) {
				at++
			}
			if at == len(declared) {
				// What the plan does not name comes after all that it does.
				x.Order = 100 + position
				continue
			}
			used[at] = true
			x.Label, x.RunsOn, x.Order = declared[at].Label, boundary.Known(declared[at].RunsOn), at
		}
	}
}

// coming lists the declared steps that have not started, and what holds each.
func (r *Run) coming() {
	for _, l := range r.plan {
		declared := r.declared(l.Lane)
		states := make([]boundary.State, len(declared))
		for _, x := range r.of(&l.Lane) {
			if x.Order < len(states) {
				states[x.Order] = x.State
			}
		}
		for i, d := range declared {
			if states[i] != "" {
				continue
			}
			c := boundary.ComingItem{
				Job: r.Job, Number: r.Number, Board: l.Lane, Step: d.ID, Kind: d.Kind, Label: d.Label, Order: i,
				RunsOn: boundary.Known(d.RunsOn), StartedAt: r.Started,
			}
			c.Reason, c.Holder = holds(declared, states, i)
			r.Coming = append(r.Coming, c)
		}
	}
}

// holds says what a declared step that has not started waits for.
func holds(declared []planned, states []boundary.State, i int) (reason string, by boundary.Holder) {
	if broke := brokenBefore(declared, states, i); broke != "" {
		return "Will not run", boundary.Holder{Kind: boundary.HolderKindSkipped, Text: "will not run, the " + broke + " failed"}
	}
	var waits []string
	for j, o := range declared[:i] {
		if slices.Contains(declared[i].After, o.ID) && (states[j] == "" || states[j] == boundary.StateRunning) {
			waits = append(waits, strings.ToLower(o.Label))
		}
	}
	if n := len(waits); n > 0 {
		return "Waits for its " + strings.Join(waits, " and "),
			boundary.Holder{Kind: boundary.HolderKindAfter, Text: "after the " + waits[n-1]}
	}
	reason = "Waits for its turn"
	if on := declared[i].RunsOn; on != "" {
		reason = "Waits for a machine labelled " + on
	}
	return reason, boundary.Holder{Kind: boundary.HolderKindTurn, Text: reason}
}

// brokenBefore is the failed step that one follows, directly or through others that have not started; empty for none.
func brokenBefore(declared []planned, states []boundary.State, i int) string {
	for j, o := range declared[:i] {
		if !slices.Contains(declared[i].After, o.ID) {
			continue
		}
		if states[j] == boundary.StateFailed {
			return strings.ToLower(o.Label)
		}
		if broke := brokenBefore(declared, states, j); states[j] == "" && broke != "" {
			return broke
		}
	}
	return ""
}
