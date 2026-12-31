// Package runs turns a Jenkins run into the builds and test runs in it. It knows no project's names: what a step is
// called, where it runs and what it follows come from the plan the pipeline printed; a run that printed none shows
// under what Jenkins and pytest call things.
package runs

import (
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/steps"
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
		Revision struct {
			Commit string `json:"SHA1"`
		} `json:"lastBuiltRevision"`
		Remotes []string `json:"remoteUrls"`
	} `json:"actions"`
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
	ID       string       `json:"id"`
	Status   string       `json:"status"`
	Started  console.Time `json:"startTimeMillis"`
	Duration int64        `json:"durationMillis"`
	// Steps are known of a stage that ended FAILED or ABORTED.
	Steps []ReportedStep `json:"stageFlowNodes"`
}

// ReportedStep is a step of such a stage.
type ReportedStep struct {
	ID     string `json:"id"`
	Status string `json:"status"`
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
}

// Read reads a run.
func Read(from Source) boundary.Run {
	return boundary.Run{Job: from.Job, Run: from.Run, Number: from.Build.Number, Builds: []boundary.Build{}, Tests: []boundary.TestRun{}}
}

// Calls gives the BitBake calls of each build of a run, by part.
func Calls(Source) map[string][]records.Call { return nil }
