// Package runs turns a Jenkins run into the builds and test runs in it. It knows no project's names: what a step is
// called, where it runs and what it follows come from the plan the pipeline printed; a run that printed none shows
// under what Jenkins and pytest call things.
package runs

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/steps"
)

const (
	// failed and aborted are Jenkins' words for a stage or a step that failed or was stopped.
	failed  = "FAILED"
	aborted = "ABORTED"
	// quiet is how long a part that runs writes nothing until it is silent, in milliseconds.
	quiet = 30 * 60 * 1000
)

// Build is a run as Jenkins reports it.
type Build struct {
	Number    int          `json:"number"`
	Result    string       `json:"result"`
	Building  bool         `json:"building"`
	Timestamp console.Time `json:"timestamp"`
	// Duration is in milliseconds; zero while the run goes on.
	Duration int64 `json:"duration"`
	Actions  []struct {
		Remotes []string `json:"remoteUrls"`
	} `json:"actions"`
	Artifacts []struct {
		Path string `json:"relativePath"`
	} `json:"artifacts"`
}

// Source is the address that the run checked its source out from, without the user and password in it; empty when it
// checked nothing out. Of several checkouts it is the first that Jenkins lists. A shared library that is fetched before
// the source would be taken for the source.
func (b Build) Source() string {
	for _, action := range b.Actions {
		if len(action.Remotes) > 0 {
			return withoutUser(action.Remotes[0])
		}
	}
	return ""
}

func withoutUser(address string) string {
	scheme, rest, found := strings.Cut(address, "://")
	if !found {
		return address
	}
	host, _, _ := strings.Cut(rest, "/")
	return scheme + "://" + rest[strings.LastIndex(host, "@")+1:]
}

// Ended is how a run ended by what Jenkins says of it.
func Ended(result string) boundary.PartState {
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

// Reported is a stage as Jenkins' own summary has it.
type Reported struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Steps are known of a stage that broke off.
	Steps []ReportedStep `json:"stageFlowNodes"`
}

// BrokeOff says that the stage failed or was stopped, and so that Jenkins is asked for its steps.
func (r Reported) BrokeOff() bool { return r.Status == failed || r.Status == aborted }

// ReportedStep is a step of such a stage.
type ReportedStep struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// Size is how big a file is that the run kept, in bytes.
type Size struct {
	Path string `json:"path"`
	Size *int64 `json:"size"`
}

// Source is everything a run is read from.
type Source struct {
	Job string
	// Run is what the run goes by in addresses.
	Run      string
	Build    Build
	Reported []Reported
	Report   *steps.Report
	Console  *console.Console
	// Sizes can lack some of the files.
	Sizes []Size
	// At is when this is asked, which decides what is silent.
	At console.Time
	// Machines are the machines that can run something, in Jenkins' order, and Queue what of this run waits in its queue.
	Machines []Machine
	Queue    []Waiting
}

// Machine is a machine, and what uses it; that is empty as far as it is not known.
type Machine struct {
	Name   string
	Labels []string
	// Busy says that it has no room for another stage.
	Offline, Busy  bool
	Job, Run, Part string
}

// Waiting is a stage that waits for a machine: the stage or branch it names, empty where it names none, and Jenkins' words.
type Waiting struct{ Label, Why string }

// run is a run being read.
type run struct {
	Source
	plan  []lane
	parts []*part
	// pending are the stages that have no machine yet.
	pending []*stage
}

// Read reads a run.
func Read(from Source) boundary.Run {
	r := read(from)
	out := boundary.Run{
		Job: from.Job, Run: from.Run, Number: from.Build.Number, Project: cmp.Or(from.Build.Source(), from.Job),
		State: boundary.PartStateRunning, StartedAt: int64(from.Build.Timestamp), Log: boundary.LogStateKept,
		Builds: []boundary.Build{}, Tests: []boundary.TestRun{}, Files: r.files(), FilesGoneEarly: r.goneEarly(),
	}
	if !from.Build.Building {
		out.State, out.EndedAt = Ended(from.Build.Result), from.Build.Timestamp+console.Time(from.Build.Duration)
	}
	for _, p := range r.parts {
		shown := r.shown(p)
		// The parts are in the order they started, a test run before the builds inside it.
		out.Commit = cmp.Or(out.Commit, shown.Commit)
		if p.state == boundary.PartStateFailed && !from.Build.Building {
			out.State = boundary.PartStateFailed
		}
		if p.kind == build {
			out.Builds = append(out.Builds, boundary.Build{Part: shown, BuildPart: p.build()})
		} else {
			out.Tests = append(out.Tests, boundary.TestRun{Part: shown, TestPart: p.tests()})
		}
	}
	return out
}

// Calls gives the BitBake calls of each build of a run, by its part. A build that called BitBake for nothing has an empty list,
// and one that the log does not show has none.
func Calls(from Source) map[string][]*bitbake.Call {
	out := map[string][]*bitbake.Call{}
	for _, p := range read(from).parts {
		out[p.key] = append([]*bitbake.Call{}, p.calls...)
	}
	return out
}

// Layers gives each layer of a build with its revision; nil when none of its BitBake calls lists them.
func Layers(calls []*bitbake.Call) map[string]string {
	for _, c := range calls {
		if len(c.Layers) > 0 {
			return c.Layers
		}
	}
	return nil
}

// On gives the parts of a run that go on, by the name of the machine they are on, and what the test that is on has
// printed in each test run among them. A build inside a test run comes after that test run.
func On(from Source) (parts map[string][]string, output map[string]boundary.TestOutput) {
	parts, output = map[string][]string{}, map[string]boundary.TestOutput{}
	for _, p := range read(from).parts {
		if p.state != boundary.PartStateRunning {
			continue
		}
		parts[p.stage.Agent] = append(parts[p.stage.Agent], p.key)
		if p.kind == test {
			output[p.key] = p.output()
		}
	}
	return parts, output
}

func read(from Source) *run {
	r := &run{Source: from, plan: readPlan(from.Console.Plan)}
	stages := from.Console.Stages(!from.Build.Building)
	for _, s := range stages {
		if at := r.stage(s); at.reached() {
			r.split(at)
		} else if !s.Skipped && !at.over {
			r.pending = append(r.pending, at)
		}
	}
	for _, p := range r.parts {
		p.judge()
	}
	r.unstarted()
	r.nameless()
	return r
}

// stage is a stage of the run and what Jenkins says of it.
type stage struct {
	console.Stage
	// lane is what the pipeline or the parallel branch calls what the stage works on; empty when neither says.
	lane string
	// said is what Jenkins' summary says of it; its status is empty when it says nothing.
	said Reported
	over bool
}

func (r *run) stage(s console.Stage) *stage {
	out := &stage{Stage: s, lane: s.Branch}
	if out.lane == "" && len(r.plan) == 1 {
		out.lane = r.plan[0].Lane
	}
	if i := slices.IndexFunc(r.Reported, func(w Reported) bool { return w.ID == strconv.Itoa(s.ID) }); i >= 0 {
		out.said = r.Reported[i]
	}
	out.over = !r.Build.Building || s.Ended && out.said.Status != "IN_PROGRESS"
	return out
}

// reached says whether the stage was not skipped and has its machine.
func (s *stage) reached() bool {
	return !s.Skipped && (s.Agent != "" || len(s.Steps) > 0)
}

// ends says whether one of the steps ended with a status of Jenkins.
func (s *stage) ends(status string, among []int) bool {
	return slices.ContainsFunc(s.said.Steps, func(x ReportedStep) bool {
		return x.Status == status && slices.ContainsFunc(among, func(id int) bool { return strconv.Itoa(id) == x.ID })
	})
}

// unnamed is the status of a stage that failed or was stopped though none of its steps is said to have been; else empty.
func (s *stage) unnamed() string {
	if s.said.Status != failed && s.said.Status != aborted ||
		slices.ContainsFunc(s.said.Steps, func(x ReportedStep) bool { return x.Status == failed || x.Status == aborted }) {
		return ""
	}
	return s.said.Status
}
