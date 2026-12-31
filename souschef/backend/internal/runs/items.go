package runs

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
)

// Item is what a build and a test run have in common.
type Item struct {
	Job    string `json:"job"`
	Number int    `json:"number"`
	// Board is the board type; null when it cannot be told.
	Board *string     `json:"board"`
	State steps.State `json:"state"`
	// Label is what the pipeline calls it, and RunsOn the agent label it said it needs.
	Label  string  `json:"label"`
	RunsOn *string `json:"runsOn"`
	// Order is its place among the steps the pipeline declared for the board type.
	Order int `json:"order"`
	// StoppedAt says where it stopped when it did so before its work began.
	StoppedAt *string      `json:"stoppedAt"`
	Started   console.Time `json:"startedAt"`
	Waited    int64        `json:"waitedMs"`
	Ended     console.Time `json:"endedAt"`
	Duration  *int64       `json:"durationMs"`
	Agent     *string      `json:"agent"`
	Commit    *string      `json:"commit"`
	Message   *string      `json:"commitMessage"`
	// Verdict says in words where it is or how it ended.
	Verdict string `json:"verdict"`
	// Progress is from 0 to 100, and null when there is nothing to count.
	Progress *float64 `json:"progress"`
	// RunRunning says that the Jenkins run it is part of still goes on.
	RunRunning bool `json:"runRunning"`

	stage int
}

// BuildItem is one image built for one board type.
type BuildItem struct {
	Item
	Tasks *Tasks `json:"tasks"`
	Cache *Cache `json:"cache"`
	// Image is the file the run archived for the board type.
	Image *Artifact `json:"image"`
	Steps []int     `json:"stepIds"`
	// Tests are the directories of the test runs on this image.
	Tests []string `json:"tests"`
}

// Tasks is how far BitBake has counted.
type Tasks struct {
	steps.Count
	Running int `json:"running"`
}

// Cache is what a build wanted from the cache over all its BitBake calls.
type Cache struct {
	// HitRate is from 0 to 1, and null when nothing was wanted.
	HitRate *float64    `json:"hitRate"`
	Wanted  int         `json:"wanted"`
	Reused  int         `json:"reused"`
	Missed  int         `json:"missed"`
	Push    *steps.Push `json:"push"`
}

// TestItem is one pytest session against one image.
type TestItem struct {
	Item
	// Dir is the directory pytest was pointed at, with ~2 added for a second session on it. It is in the page's address.
	Dir string `json:"dir"`
	// Step is null when the stage stopped before pytest started.
	Step    *int     `json:"stepId"`
	Counts  Counts   `json:"counts"`
	Failing []Named  `json:"failing"`
	Cells   []Cell   `json:"cells"`
	Current *Current `json:"current"`
}

// Counts is how the tests of a run went; Total is null while the suite has not said.
type Counts struct {
	Passed  int  `json:"passed"`
	Failed  int  `json:"failed"`
	Skipped int  `json:"skipped"`
	Done    int  `json:"done"`
	Total   *int `json:"total"`
}

// Named is a test as the pages name it.
type Named struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Tag  *string `json:"tag"`
}

// Cell is one test in the strip a list draws.
type Cell struct {
	State string `json:"state"`
	Took  *int64 `json:"ms"`
}

// Current is the test that runs now.
type Current struct {
	Name    string       `json:"name"`
	Tag     *string      `json:"tag"`
	Started console.Time `json:"startedAt"`
}

// Coming is a declared step that has not started.
type Coming struct {
	Job     string       `json:"job"`
	Number  int          `json:"number"`
	Board   string       `json:"board"`
	Step    string       `json:"step"`
	Kind    string       `json:"kind"`
	Label   string       `json:"label"`
	Order   int          `json:"order"`
	RunsOn  *string      `json:"runsOn"`
	Started console.Time `json:"startedAt"`
	// Reason says in words what it waits for.
	Reason string `json:"reason"`
	Holder Holder `json:"holder"`
}

// Holder is what holds a coming step: a step above it (after), its own turn (turn) or a failure (skipped).
type Holder struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// known is a text, or null when it is empty.
func known(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// items finds the builds and the test runs in the stages, names them from the plan and lists what is still to come.
func (r *Run) items(lanes []string) {
	for i := range r.stages {
		r.add(&r.stages[i], lanes)
	}
	r.name()
	for _, t := range r.Tests {
		t.Verdict = cmp.Or(t.Verdict, t.verdict())
		if i := slices.IndexFunc(r.Builds, func(b *BuildItem) bool { return same(b.Board, t.Board) }); i >= 0 {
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
	if s.state == steps.StateNotReached || s.Agent == "" && len(s.steps) == 0 && !first {
		return
	}
	builds := slices.ContainsFunc(s.steps, func(x steps.Step) bool { return x.BitBake != nil })
	tests := false
	for i := range s.steps {
		if s.steps[i].Pytest != nil {
			r.Tests = append(r.Tests, r.session(s, &s.steps[i], !tests && !builds))
			tests = true
		}
	}
	if builds || !tests && r.next(s.lane, first) == kindBuild {
		r.Builds = append(r.Builds, r.build(s, lanes))
	} else if !tests {
		r.Tests = append(r.Tests, r.unstarted(s))
	}
}

// next is the kind of the declared step that follows those already found; without one, a lane's first stage is a build.
func (r *Run) next(lane string, first bool) string {
	have := 0
	for _, b := range r.Builds {
		if b.Board != nil && *b.Board == lane || b.Board == nil && lane == "" {
			have++
		}
	}
	for _, t := range r.Tests {
		if t.Board != nil && *t.Board == lane || t.Board == nil && lane == "" {
			have++
		}
	}
	if d := r.declared(lane); have < len(d) {
		return d[have].Kind
	}
	if first {
		return kindBuild
	}
	return kindTest
}

func (r *Run) item(s *stage) Item {
	revision := r.revision
	if s.Revision.Commit != "" {
		revision = console.Revision{Commit: s.Revision.Commit, Message: cmp.Or(s.Revision.Message, revision.Message)}
	}
	return Item{
		Job: r.Job, Number: r.Number, Board: known(s.lane), Started: s.from, Waited: s.waited, Agent: known(s.Agent),
		Commit: known(revision.Commit), Message: known(revision.Message), RunRunning: r.Running, stage: s.ID,
	}
}

// lasted sets the duration once both ends are known.
func (i *Item) lasted() {
	if i.Ended != 0 && i.Started != 0 {
		i.Duration = new(int64(i.Ended - i.Started))
	}
}

// unfinished is the state of a stage that did none of the work it was for.
func (s *stage) unfinished() steps.State {
	if s.state == steps.StateRunning || s.state == steps.StateAborted {
		return s.state
	}
	return steps.StateFailed
}

func (s *stage) stoppedAt() string {
	if len(s.steps) == 0 {
		return "Stopped before its first step"
	}
	last := s.steps[len(s.steps)-1]
	for _, x := range slices.Backward(s.steps) {
		if x.State == steps.StateFailed || x.State == steps.StateAborted {
			last = x
			break
		}
	}
	return "Stopped at " + stepName(last.Command)
}

func (r *Run) build(s *stage, lanes []string) *BuildItem {
	b := &BuildItem{Item: r.item(s), Tests: []string{}, Steps: []int{}}
	b.Label = "Build"
	b.Cache = r.cache(s.lane)
	b.Image = r.image(s.lane, lanes)
	var bake []steps.Step
	var pushes []int
	var last console.Time
	for _, x := range s.steps {
		switch {
		case x.BitBake != nil:
			bake = append(bake, x)
			b.Steps = append(b.Steps, x.ID)
		case x.Push != nil:
			pushes = append(pushes, x.ID)
		default:
			continue
		}
		last = max(last, x.Last)
	}
	b.Steps = append(b.Steps, pushes...)
	b.State = s.unfinished()
	if len(bake) > 0 {
		b.State = worst(bake)
	}
	var now *steps.BitBake
	for _, x := range bake {
		if x.State == steps.StateRunning {
			now = x.BitBake
		}
	}
	if now != nil && now.Tasks != nil {
		b.Tasks = &Tasks{*now.Tasks, len(now.Running)}
		b.Progress = new(percent(now.Tasks.Done, now.Tasks.Total))
	}
	if b.State != steps.StateRunning {
		b.Ended = cmp.Or(last, s.ended)
		b.lasted()
	}
	b.say(s, bake, now)
	return b
}

// say puts in words where the build is or how it ended.
func (b *BuildItem) say(s *stage, bake []steps.Step, now *steps.BitBake) {
	stopped := b.State == steps.StateFailed || b.State == steps.StateAborted
	switch {
	case stopped && len(bake) == 0:
		b.Verdict = s.stoppedAt()
		b.StoppedAt = &b.Verdict
	case len(bake) == 0 && s.Agent == "" && len(s.steps) == 0:
		b.Verdict = "Waiting for the machine"
	case len(bake) == 0:
		b.Verdict = "Getting ready to build"
	case now != nil:
		b.Verdict = building(now)
	case b.State == steps.StateFailed:
		b.Verdict = failed(bake)
	case b.State == steps.StateAborted:
		b.Verdict = s.stoppedAt()
	default:
		b.Verdict = "Built"
		if b.Cache.HitRate != nil {
			b.Verdict = fmt.Sprintf("Built, %.0f%% from the cache", *b.Cache.HitRate*100)
		}
	}
}

func building(now *steps.BitBake) string {
	switch {
	case now.Tasks != nil:
		return fmt.Sprintf("Building, %.0f%% of tasks done", math.Floor(percent(now.Tasks.Done, now.Tasks.Total)))
	case now.Setscene != nil:
		return "Restoring from the cache"
	}
	return "BitBake is " + now.Phase
}

func failed(bake []steps.Step) string {
	i := slices.IndexFunc(bake, func(x steps.Step) bool { return x.State == steps.StateFailed })
	if n := len(bake[i].BitBake.Failed); n > 0 {
		return "BitBake: " + plural(n, "task") + " failed"
	}
	return "BitBake: " + plural(bake[i].BitBake.ErrorCount, "error")
}

// cache adds up what a board type's build wanted; null when it ran no BitBake.
func (r *Run) cache(lane string) *Cache {
	var c *Cache
	var push *steps.Push
	for _, s := range r.stages {
		if s.lane != lane {
			continue
		}
		for _, x := range s.steps {
			if push == nil {
				push = x.Push
			}
			if x.BitBake == nil {
				continue
			}
			if c == nil {
				c = &Cache{}
			}
			if n := x.BitBake.Sstate; n != nil {
				c.Wanted += n.Wanted
				c.Reused += n.Local + n.Mirrors
				c.Missed += n.Missed
			}
		}
	}
	if c != nil {
		c.Push = push
		if c.Wanted > 0 {
			c.HitRate = new(float64(c.Reused) / float64(c.Wanted))
		}
	}
	return c
}

// image is the first file archived for a board type: any file when the run has only one, else the first that names it.
// A file that names two board types, one within the other, is of the longer.
func (r *Run) image(lane string, lanes []string) *Artifact {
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

// cell is an outcome as the pages draw it.
func cell(outcome string) string {
	switch outcome {
	case steps.Errored, steps.Failed:
		return steps.Failed
	case steps.XFailed, steps.Skipped:
		return steps.Skipped
	case steps.Going:
		return steps.Going
	}
	return steps.Passed
}

// session is the test run of one pytest step.
func (r *Run) session(s *stage, x *steps.Step, first bool) *TestItem {
	suite := cmp.Or(suiteOf(x.Command), "tests")
	t := &TestItem{Item: r.item(s), Dir: suite, Step: &x.ID, Failing: []Named{}, Cells: []Cell{}}
	for n := 2; slices.ContainsFunc(r.Tests, func(o *TestItem) bool { return same(o.Board, t.Board) && o.Dir == t.Dir }); n++ {
		t.Dir = suite + "~" + strconv.Itoa(n)
	}
	t.Label = words(suite) + " tests"
	t.State, t.Started, t.Ended = x.State, x.Started, x.Ended
	if !first {
		t.Waited = 0
	}
	t.lasted()
	list := map[string]int{}
	if len(x.Pytest.Tests) > 0 {
		t.listed(x, list)
	} else {
		t.unlisted(x.Pytest, list)
	}
	t.Failing = t.Failing[:min(5, len(t.Failing))]
	t.count(x.Pytest, list)
	return t
}

// listed takes the tests a run names, and counts them by how they are drawn.
func (t *TestItem) listed(x *steps.Step, list map[string]int) {
	for _, test := range x.Pytest.Tests {
		state := cell(test.Outcome)
		list[state]++
		name, tag := testName(test.ID)
		if state == steps.Failed {
			t.Failing = append(t.Failing, Named{test.ID, name, tag})
		}
		c := Cell{state, test.Took}
		if state == steps.Going {
			if t.Current == nil {
				t.Current = &Current{name, tag, test.Started}
			}
			if x.State != steps.StateRunning {
				// It was cut off with its run.
				c.State = steps.Skipped
			} else if test.Started != 0 {
				c.Took = new(time.Now().UnixMilli() - int64(test.Started))
			}
		}
		t.Cells = append(t.Cells, c)
	}
}

// unlisted takes the results per file and the failures of a run that names no tests.
func (t *TestItem) unlisted(p *steps.Pytest, list map[string]int) {
	for _, f := range p.Files {
		for _, outcome := range f.Results {
			list[cell(outcome)]++
			t.Cells = append(t.Cells, Cell{State: cell(outcome)})
		}
	}
	for _, u := range p.Unnamed {
		// A failure's heading is Class.test; the class is left out.
		head, _, _ := strings.Cut(u.Name, "[")
		name, tag := testName(u.Name[strings.LastIndex(head, ".")+1:])
		t.Failing = append(t.Failing, Named{u.Name, name, tag})
	}
}

// count takes the suite's own numbers where it gave them, else what was counted.
func (t *TestItem) count(p *steps.Pytest, list map[string]int) {
	t.Counts = Counts{Passed: list[steps.Passed], Failed: list[steps.Failed], Skipped: list[steps.Skipped]}
	t.Counts.Done = len(t.Cells) - list[steps.Going]
	if p.Counts != nil {
		t.Counts.Failed = p.Counts["failed"] + p.Counts["error"]
		t.Counts.Total = new(len(t.Cells))
		for word, into := range map[string]*int{"passed": &t.Counts.Passed, "skipped": &t.Counts.Skipped} {
			if n, said := p.Counts[word]; said {
				*into = n
			}
		}
	}
	if p.Selected > 0 {
		t.Counts.Total = &p.Selected
	}
	if t.State == steps.StateRunning && t.Counts.Total != nil && *t.Counts.Total > 0 {
		t.Progress = new(percent(t.Counts.Done, *t.Counts.Total))
	}
}

// unstarted is a test run whose stage has not come to pytest, or stopped before it.
func (r *Run) unstarted(s *stage) *TestItem {
	t := &TestItem{Item: r.item(s), Dir: slug(s.Name), Failing: []Named{}, Cells: []Cell{}}
	t.Label, t.State, t.Ended = stageLabel(s.Name), s.unfinished(), s.ended
	t.lasted()
	if t.State != steps.StateRunning {
		t.Verdict = s.stoppedAt()
		t.StoppedAt = &t.Verdict
		return t
	}
	t.Verdict = "Getting ready"
	if n := len(s.steps); n > 0 {
		t.Verdict += ": " + stepName(s.steps[n-1].Command)
	}
	return t
}

func (t *TestItem) verdict() string {
	total := "?"
	if t.Counts.Total != nil {
		total = strconv.Itoa(*t.Counts.Total)
	}
	switch t.State {
	case steps.StateRunning:
		text := fmt.Sprintf("%s, %d of %s done", capital(t.Label), t.Counts.Done, total)
		if t.Counts.Failed > 0 {
			text += fmt.Sprintf(", %d failed", t.Counts.Failed)
		}
		return text
	case steps.StateAborted:
		return fmt.Sprintf("%s stopped, %d of %s done", capital(t.Label), t.Counts.Done, total)
	case steps.StateFailed:
		if t.Counts.Total == nil {
			total = strconv.Itoa(t.Counts.Done)
		}
		return fmt.Sprintf("%d of %s %s failed", t.Counts.Failed, total, strings.ToLower(t.Label))
	default:
		return plural(t.Counts.Passed, "test") + " passed"
	}
}

// named is an item with the kind it has in the plan.
type named struct {
	*Item
	kind string
}

// of lists a board type's builds and test runs, the earliest first.
func (r *Run) of(board *string) []named {
	var out []named
	for _, b := range r.Builds {
		if same(b.Board, board) {
			out = append(out, named{&b.Item, kindBuild})
		}
	}
	for _, t := range r.Tests {
		if same(t.Board, board) {
			out = append(out, named{&t.Item, kindTest})
		}
	}
	slices.SortStableFunc(out, func(a, b named) int {
		return cmp.Or(cmp.Compare(a.Started, b.Started), cmp.Compare(a.stage, b.stage))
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
		for position, x := range r.of(known(s.lane)) {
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
			x.Label, x.RunsOn, x.Order = declared[at].Label, known(declared[at].RunsOn), at
		}
	}
}

// coming lists the declared steps that have not started, and what holds each.
func (r *Run) coming() {
	for _, l := range r.plan {
		declared := r.declared(l.Lane)
		states := make([]steps.State, len(declared))
		for _, x := range r.of(&l.Lane) {
			if x.Order < len(states) {
				states[x.Order] = x.State
			}
		}
		broke := slices.Index(states, steps.StateFailed)
		for i, d := range declared {
			if states[i] != "" {
				continue
			}
			c := Coming{
				Job: r.Job, Number: r.Number, Board: l.Lane, Step: d.ID, Kind: d.Kind, Label: d.Label, Order: i,
				RunsOn: known(d.RunsOn), Started: r.Started,
			}
			var waits []string
			for j, o := range declared {
				if j != i && slices.Contains(d.After, o.ID) && (states[j] == "" || states[j] == steps.StateRunning) {
					waits = append(waits, strings.ToLower(o.Label))
				}
			}
			switch {
			case broke >= 0 && broke < i:
				c.Reason = "Will not run"
				c.Holder = Holder{"skipped", "will not run, the " + strings.ToLower(declared[broke].Label) + " failed"}
			case len(waits) > 0:
				c.Reason = "Waits for its " + strings.Join(waits, " and ")
				c.Holder = Holder{"after", "after the " + waits[len(waits)-1]}
			case d.RunsOn != "":
				c.Reason = "Waits for a machine labelled " + d.RunsOn
				c.Holder = Holder{"turn", c.Reason}
			default:
				c.Reason = "Waits for its turn"
				c.Holder = Holder{"turn", c.Reason}
			}
			r.Coming = append(r.Coming, c)
		}
	}
}
