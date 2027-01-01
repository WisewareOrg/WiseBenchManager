package live

import (
	"context"
	"errors"
	"fmt"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// reading is what has been read of a run so far.
type reading struct {
	console *console.Console
	read    upstream.Chunk
	// steps are those of the stages that failed or were stopped, by the id of the stage.
	steps map[string][]runs.ReportedStep
}

func newReading() *reading {
	return &reading{console: console.New(), steps: map[string][]runs.ReportedStep{}}
}

// more reads what a run has added since the last time. It gives upstream.ErrNotFound when Jenkins no longer has the run.
func (r *reading) more(ctx context.Context, jenkins upstream.Jenkins, job string, number int) (runs.Source, error) {
	at := fmt.Sprintf("%s/%d", upstream.JobPath(job), number)
	from := runs.Source{Job: job, Console: r.console}
	if err := jenkins.JSON(ctx, at+"/api/json?tree=number,result,building,timestamp,duration,actions[remoteUrls],artifacts[relativePath]", &from.Build); err != nil {
		return from, err
	}
	if !from.Build.Building {
		from.Report = &steps.Report{}
		err := jenkins.JSON(ctx, at+"/testReport/api/json?tree=suites[enclosingBlocks,properties[image_commit],"+
			"cases[className,name,status,duration,errorDetails,errorStackTrace]]", from.Report)
		if optional(err) != nil {
			return from, err
		}
	}
	if err := r.printed(ctx, jenkins, job, number); optional(err) != nil {
		return from, err
	}
	var err error
	if from.Reported, err = r.stages(ctx, jenkins, at); err != nil {
		return from, err
	}
	return from, optional(jenkins.JSON(ctx, at+"/wfapi/artifacts", &from.Sizes))
}

// optional leaves out what a run does not have.
func optional(err error) error {
	if errors.Is(err, upstream.ErrNotFound) {
		return nil
	}
	return err
}

// printed reads what a run has printed since the last time.
func (r *reading) printed(ctx context.Context, jenkins upstream.Jenkins, job string, number int) error {
	for {
		chunk, err := jenkins.Console(ctx, job, number, r.read)
		if err != nil {
			return err
		}
		more := chunk.Next > r.read.Next
		if more {
			r.console.Read(chunk.HTML)
		}
		chunk.HTML = ""
		r.read = chunk
		// A run that goes on says that more is to come even when all that there is has been read.
		if !more || !chunk.More {
			return nil
		}
	}
}

// stages reads how Jenkins says each stage stands, and once the steps of each that failed or was stopped.
func (r *reading) stages(ctx context.Context, jenkins upstream.Jenkins, at string) ([]runs.Reported, error) {
	var described struct {
		Stages []runs.Reported `json:"stages"`
	}
	if err := jenkins.JSON(ctx, at+"/wfapi/describe", &described); optional(err) != nil {
		return nil, err
	}
	for i := range described.Stages {
		s := &described.Stages[i]
		if s.Status != "FAILED" && s.Status != "ABORTED" {
			continue
		}
		if _, known := r.steps[s.ID]; !known {
			var stage runs.Reported
			if err := jenkins.JSON(ctx, at+"/execution/node/"+s.ID+"/wfapi/describe", &stage); optional(err) != nil {
				return nil, err
			}
			r.steps[s.ID] = stage.Steps
		}
		s.Steps = r.steps[s.ID]
	}
	return described.Stages, nil
}
