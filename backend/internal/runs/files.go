package runs

import (
	"slices"
	"strconv"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

// files are the files that the run keeps; nil when Jenkins has not been asked for them yet.
func (r *run) files() []boundary.File {
	if r.Build.Artifacts == nil {
		return nil
	}
	out := []boundary.File{}
	for _, a := range r.Build.Artifacts {
		f := boundary.File{Path: a.Path}
		if i := slices.IndexFunc(r.Sizes, func(s Size) bool { return s.Path == a.Path }); i >= 0 {
			f.Size = r.Sizes[i].Size
		}
		out = append(out, f)
	}
	return out
}

// goneEarly says whether a run that has ended keeps no file though a step archived some.
func (r *run) goneEarly() bool {
	return !r.Build.Building && len(r.Build.Artifacts) == 0 && slices.ContainsFunc(r.Console.Steps(), r.archived)
}

// archived says whether a step archived files. One that finds none says so or fails.
func (r *run) archived(s console.Step) bool {
	if s.Command != "archiveArtifacts" || len(s.Lines) == 0 || s.Lines[0].Text != "Archiving artifacts" {
		return false
	}
	for _, l := range s.Lines[1:] {
		if l.Text != "Recording fingerprints" {
			return false
		}
	}
	return !slices.ContainsFunc(r.Reported, func(w Reported) bool {
		return slices.ContainsFunc(w.Steps, func(x ReportedStep) bool {
			return x.ID == strconv.Itoa(s.ID) && (x.Status == failed || x.Status == aborted)
		})
	})
}
