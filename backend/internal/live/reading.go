package live

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// reading is what has been read of a run so far.
type reading struct {
	console *console.Console
	read    upstream.Chunk
	// limit is how long Jenkins may take for each thing asked of it.
	limit time.Duration
	// steps are those of the stages that failed or were stopped, by the id of the stage.
	steps map[string][]runs.ReportedStep
	// stages are all that Jenkins has told of, each as it was told of last, by its id.
	stages map[string]runs.Reported
}

func newReading(limit time.Duration) *reading {
	return &reading{
		limit: limit, console: console.New(), steps: map[string][]runs.ReportedStep{}, stages: map[string]runs.Reported{},
	}
}

// more reads what a run has added since the last time. It gives upstream.ErrNotFound when Jenkins no longer has the run.
func (r *reading) more(ctx context.Context, jenkins upstream.Jenkins, job string, number int) (runs.Source, error) {
	at := fmt.Sprintf("%s/%d", upstream.JobPath(job), number)
	from := runs.Source{Job: job, Console: r.console}
	if err := r.ask(ctx, jenkins, at+"/api/json?tree=number,result,building,timestamp,duration,actions[remoteUrls],artifacts[relativePath]", &from.Build); err != nil {
		return from, err
	}
	if !from.Build.Building {
		from.Report = &steps.Report{}
		err := r.ask(ctx, jenkins, at+"/testReport/api/json?tree=suites[enclosingBlocks,properties[image_commit],"+
			"cases[className,name,status,duration,errorDetails,errorStackTrace,properties]]", from.Report)
		if optional(err) != nil {
			return from, err
		}
	}
	if err := r.printed(ctx, jenkins, job, number); optional(err) != nil {
		return from, err
	}
	var err error
	if from.Reported, err = r.staged(ctx, jenkins, at); err != nil {
		return from, err
	}
	return from, optional(r.ask(ctx, jenkins, at+"/wfapi/artifacts", &from.Sizes))
}

// ask reads one answer in JSON.
func (r *reading) ask(ctx context.Context, jenkins upstream.Jenkins, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, r.limit)
	defer cancel()
	return jenkins.JSON(ctx, path, into)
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
		limited, cancel := context.WithTimeout(ctx, r.limit)
		chunk, err := jenkins.Console(limited, job, number, r.read)
		cancel()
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

// staged reads how Jenkins says each stage stands, and once the steps of each that failed or was stopped. An answer can
// lack a stage for a moment, which then stands as it did.
func (r *reading) staged(ctx context.Context, jenkins upstream.Jenkins, at string) ([]runs.Reported, error) {
	var described struct {
		Stages []runs.Reported `json:"stages"`
	}
	if err := r.ask(ctx, jenkins, at+"/wfapi/describe", &described); optional(err) != nil {
		return nil, err
	}
	for _, s := range described.Stages {
		if s.Status == "FAILED" || s.Status == "ABORTED" {
			if _, known := r.steps[s.ID]; !known {
				var stage runs.Reported
				if err := r.ask(ctx, jenkins, at+"/execution/node/"+s.ID+"/wfapi/describe", &stage); optional(err) != nil {
					return nil, err
				}
				r.steps[s.ID] = stage.Steps
			}
			s.Steps = r.steps[s.ID]
		}
		r.stages[s.ID] = s
	}
	return slices.Collect(maps.Values(r.stages)), nil
}
