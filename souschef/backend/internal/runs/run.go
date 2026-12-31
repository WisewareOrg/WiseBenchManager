// Package runs turns a Jenkins run into the builds and test runs in it. It knows no project's names: what a step is
// called, where it runs and what it follows come from the plan the pipeline printed; a run that printed none shows
// under what Jenkins and pytest call things.
package runs

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/words"
)

// waited is the shortest wait for a machine that is shown, in milliseconds.
const waited = 20_000

// Build is a run as Jenkins reports it.
type Build struct {
	Number    int          `json:"number"`
	Result    string       `json:"result"`
	Building  bool         `json:"building"`
	Timestamp console.Time `json:"timestamp"`
	Actions   []struct {
		Revision struct {
			Commit string `json:"SHA1"`
		} `json:"lastBuiltRevision"`
	} `json:"actions"`
}

// Reported is a stage as Jenkins' own summary has it.
type Reported struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Status   string       `json:"status"`
	Started  console.Time `json:"startTimeMillis"`
	Duration int64        `json:"durationMillis"`
}

// Source is everything a run is read from.
type Source struct {
	Job       string
	Build     Build
	Reported  []Reported
	Artifacts []boundary.Artifact
	Report    *steps.Report
	Console   *console.Console
}

// Run is a Jenkins run: its stages, and the builds and test runs in them.
type Run struct {
	Job       string
	Number    int
	Started   console.Time
	Running   bool
	Artifacts []boundary.Artifact
	Builds    []*boundary.BuildItem
	Tests     []*boundary.TestRunItem
	Coming    []boundary.ComingItem

	revision console.Revision
	plan     []lane
	stages   []stage
	parts    []part
}

// part is a build or a test run as an entry of the plan sees it.
type part struct {
	*boundary.Item
	kind  boundary.Kind
	stage int
}

type stage struct {
	console.Stage
	// lane is the board type the stage works on; empty when it cannot be told.
	lane    string
	state   boundary.State
	started console.Time
	// from is when its work began: after the wait for a machine, when there was one.
	from   console.Time
	waited int64
	ended  console.Time
	steps  []steps.Step
}

var reportedStates = map[string]boundary.State{
	"SUCCESS": boundary.StatePassed, "FAILED": boundary.StateFailed, "UNSTABLE": boundary.StateUnstable,
	"ABORTED": boundary.StateAborted, "IN_PROGRESS": boundary.StateRunning, "PAUSED_PENDING_INPUT": boundary.StateRunning,
	"NOT_EXECUTED": boundary.StateSkipped,
}

// Read reads a run.
func Read(from Source) *Run {
	b := from.Build
	r := &Run{
		Job: from.Job, Number: b.Number, Started: b.Timestamp, Running: b.Building, Artifacts: from.Artifacts,
		revision: from.Console.Revision, plan: readPlan(from.Console.Plan),
	}
	for _, a := range b.Actions {
		r.revision.Commit = cmp.Or(r.revision.Commit, a.Revision.Commit)
	}
	stages := from.Console.Stages(!b.Building)
	branched := slices.ContainsFunc(stages, func(s console.Stage) bool { return s.Branch != "" })
	var lanes []string
	for _, s := range stages {
		read := readStage(from, s, branched)
		r.stages = append(r.stages, read)
		if read.lane != "" && !slices.Contains(lanes, read.lane) {
			lanes = append(lanes, read.lane)
		}
	}
	// A stage that names no board type, in a run that has only one, is of that one.
	if len(lanes) == 1 {
		for i := range r.stages {
			r.stages[i].lane = lanes[0]
		}
	}
	r.items(lanes)
	return r
}

// summaryOf is what Jenkins' own summary says of a stage, found by its id or else by its name.
func summaryOf(from Source, s console.Stage) (Reported, bool) {
	at := slices.IndexFunc(from.Reported, func(w Reported) bool { return w.ID == strconv.Itoa(s.ID) })
	if at < 0 {
		at = slices.IndexFunc(from.Reported, func(w Reported) bool { return w.Name == s.Name })
	}
	if at < 0 {
		return Reported{}, false
	}
	return from.Reported[at], true
}

// shown is a stage's state as far as the console tells before its steps are read.
func shown(s console.Stage, reached bool) boundary.State {
	switch {
	case !reached && s.Ended:
		return boundary.StateNotreached
	case reached && s.Skipped:
		return boundary.StateSkipped
	case reached && s.Ended:
		return boundary.StatePassed
	}
	return boundary.StateRunning
}

func readStage(from Source, s console.Stage, branched bool) stage {
	out := stage{Stage: s, lane: s.Branch}
	said, summed := summaryOf(from, s)
	// Jenkins credits the work of parallel branches to whichever stage started last, so a run with branches is read
	// from the console alone.
	summed = summed && !branched
	reached := s.Agent != "" || len(s.Steps) > 0
	out.state = shown(s, reached)
	if reached && summed {
		out.state = cmp.Or(reportedStates[said.Status], boundary.StateUnknown)
	}
	first := out.read(from)
	if branched && reached && s.Ended {
		if worst := worst(out.steps); worst == boundary.StateFailed || worst == boundary.StateAborted {
			out.state = worst
		}
	}
	out.started = cmp.Or(said.Started, first, s.First)
	out.from = out.started
	if first != 0 && int64(first-out.started) > waited {
		out.from, out.waited = first, int64(first-out.started)
	}
	if reached && out.state != boundary.StateRunning {
		out.ended = s.Last
		if summed {
			out.ended = said.Started + console.Time(said.Duration)
		}
	}
	return out
}

// read reads the stage's steps, and gives the time the first of them began.
func (s *stage) read(from Source) console.Time {
	open := s.state == boundary.StateRunning
	var first console.Time
	for i, x := range s.Steps {
		step := steps.Read(x, open && i == len(s.Steps)-1, from.Build.Result == "ABORTED")
		step.Complete(from.Report)
		s.steps = append(s.steps, step)
		if step.BitBake != nil {
			s.lane = cmp.Or(s.lane, step.BitBake.Machine)
		}
		if step.Started != 0 {
			first = min(cmp.Or(first, step.Started), step.Started)
		}
	}
	return first
}

// worst is the state that tells most of the steps.
func worst(list []steps.Step) boundary.State {
	for _, s := range []boundary.State{
		boundary.StateFailed, boundary.StateAborted, boundary.StateRunning, boundary.StateUnstable, boundary.StateUnknown,
	} {
		if slices.ContainsFunc(list, func(x steps.Step) bool { return x.State == s }) {
			return s
		}
	}
	return boundary.StatePassed
}

// Step is one step of the run.
func (r *Run) Step(id int) *steps.Step {
	for i := range r.stages {
		for j := range r.stages[i].steps {
			if s := &r.stages[i].steps[j]; s.ID == id {
				return s
			}
		}
	}
	return nil
}

// lane is what the pipeline said it would run for one board type.
type lane struct {
	Lane  string    `json:"lane"`
	Steps []planned `json:"steps"`
}

type planned struct {
	ID     string        `json:"id"`
	Kind   boundary.Kind `json:"kind"`
	Label  string        `json:"label"`
	RunsOn string        `json:"runs_on"`
	// After holds the ids of the steps it follows; the one above it when the pipeline says nothing.
	After []string `json:"after"`
}

// readPlan reads the pipeline's own statement of what it runs; one that is not in the expected shape counts as none.
func readPlan(text string) []lane {
	var plan struct {
		Lanes []lane `json:"lanes"`
	}
	if text == "" || json.Unmarshal([]byte(text), &plan) != nil {
		return nil
	}
	for _, l := range plan.Lanes {
		for i := range l.Steps {
			s := &l.Steps[i]
			s.Label = cmp.Or(s.Label, words.Capital(strings.NewReplacer("_", " ", "-", " ").Replace(s.ID)))
			if s.After == nil && i > 0 {
				s.After = []string{l.Steps[i-1].ID}
			}
			s.After = shownBefore(l.Steps[:i], s.After)
		}
	}
	return plan.Lanes
}

// shownBefore puts in the place of each step that the pages do not show the steps which that one follows.
func shownBefore(above []planned, after []string) []string {
	var out []string
	for _, id := range after {
		i := slices.IndexFunc(above, func(p planned) bool { return p.ID == id })
		if i >= 0 && above[i].Kind != boundary.KindBuild && above[i].Kind != boundary.KindTest {
			out = append(out, above[i].After...)
		} else {
			out = append(out, id)
		}
	}
	return out
}

// declared are the builds and tests the plan names for a board type.
func (r *Run) declared(board string) []planned {
	var out []planned
	for _, l := range r.plan {
		if l.Lane != board {
			continue
		}
		for _, s := range l.Steps {
			if s.Kind == boundary.KindBuild || s.Kind == boundary.KindTest {
				out = append(out, s)
			}
		}
		break
	}
	return out
}
