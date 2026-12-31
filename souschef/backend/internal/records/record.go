// Package records puts together what a build did: from what BitBake printed, and from the buildstats and buildhistory
// files a run can keep. All of it is text.
package records

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
)

const (
	// bucket is the width of one step of a call's load over time.
	bucket = 5 * time.Second
	// maxIssues bounds what is shown of a build that prints a warning for everything.
	maxIssues = 200
)

// Call is a BitBake call and the id of the step that made it.
type Call struct {
	Step int
	*bitbake.Call
}

// New puts a build's record together from its calls and the files its run kept, which may be none.
func New(calls []Call, files Files, commit *string) *boundary.BuildRecord {
	r := &boundary.BuildRecord{Commit: commit, Calls: []boundary.CallRecord{}}
	recipe := ""
	for _, c := range calls {
		if c.Machine != "" {
			r.Machine = c.Machine
		}
		for _, t := range c.Ran {
			if t.Name == "rootfs" {
				recipe = t.Recipe
			}
		}
		r.Calls = append(r.Calls, record(c, files))
	}
	if n := len(r.Calls); n > 0 && r.Calls[n-1].Outcome == boundary.CallOutcomeSucceeded {
		r.Calls[n-1].Image = files.image(r.Machine, recipe)
	}
	return r
}

func record(c Call, files Files) boundary.CallRecord {
	out := boundary.CallRecord{
		ID: strconv.Itoa(c.Step), Outcome: boundary.CallOutcomeUnfinished, Settings: c.Settings, Layers: c.Layers,
		StartedMs: int64(c.Started), DurationMs: int64(c.Last - c.Started), Sstate: c.Sstate, Tasks: tasks(c.Ran),
		RecipeLayers: map[string]string{}, Restored: map[string]int{}, Issues: []boundary.Issue{},
	}
	if c.Summary != nil {
		out.Outcome = boundary.CallOutcomeSucceeded
		if c.Summary.Failed > 0 {
			out.Outcome = boundary.CallOutcomeFailed
		}
	}
	for _, t := range c.Restored {
		out.Restored[t.Recipe]++
	}
	for _, t := range slices.Concat(c.Ran, c.Restored) {
		if l := c.Layer(t.Recipe); l != "" {
			out.RecipeLayers[t.Recipe] = l
		}
	}
	for _, i := range c.Issues[:min(maxIssues, len(c.Issues))] {
		out.Issues = append(out.Issues, boundary.Issue{
			Level: i.Level, Message: i.Message, Count: i.Count, Recipe: boundary.Known(i.Recipe), Task: boundary.Known(i.Task),
		})
	}
	restored := tasks(c.Restored)
	processor := files.measure(c.Call, out.Tasks, restored)
	out.Load = load(&out, restored, processor)
	for i := range out.Tasks {
		out.Tasks[i].Start -= out.StartedMs
		out.Tasks[i].End -= out.StartedMs
	}
	slices.SortStableFunc(out.Tasks, func(a, b boundary.Task) int { return int(a.Start - b.Start) })
	return out
}

func tasks(list []bitbake.Task) []boundary.Task {
	out := []boundary.Task{}
	for _, t := range list {
		out = append(out, boundary.Task{
			Recipe: t.Recipe, Version: t.Version, Task: t.Name, Start: int64(t.Start), End: int64(t.End), Failed: t.Failed,
		})
	}
	return out
}

// load spreads the tasks and the processor samples, which are by epoch second, over the call's buckets.
func load(c *boundary.CallRecord, restored []boundary.Task, processor map[int64]float64) *boundary.Load {
	if c.DurationMs == 0 {
		return nil
	}
	width := bucket.Milliseconds()
	n := int(c.DurationMs/width) + 1
	busy := make([]float64, n)
	for _, t := range slices.Concat(c.Tasks, restored) {
		for b := max(0, (t.Start-c.StartedMs)/width); b < int64(n) && c.StartedMs+b*width < t.End; b++ {
			from := c.StartedMs + b*width
			busy[b] += float64(min(from+width, t.End)-max(from, t.Start)) / float64(width)
		}
	}
	sum, seen := make([]float64, n), make([]int, n)
	for second, share := range processor {
		if b := (second*1000 - c.StartedMs) / width; b >= 0 && b < int64(n) {
			sum[b] += share
			seen[b]++
		}
	}
	l := &boundary.Load{BucketS: int(bucket.Seconds()), Tasks: busy, Processor: make([]*float64, n)}
	for b := range n {
		l.Tasks[b] = round(busy[b], 100)
		if seen[b] > 0 {
			l.Processor[b] = new(round(sum[b]/float64(seen[b]), 1000))
		}
	}
	return l
}

func round(x, to float64) float64 { return math.Round(x*to) / to }

// Rebuild is a recipe the cache did not hold, or held only in part.
type Rebuild struct {
	How   boundary.How
	Spent int64
}

// Built is the recipes the build had to build or package again, with the task time each took. A recipe taken from the
// cache runs small tasks of its own, but none that count here.
func Built(r *boundary.BuildRecord) map[string]Rebuild {
	out, spent := map[string]Rebuild{}, map[string]int64{}
	for _, c := range r.Calls {
		for _, t := range c.Tasks {
			spent[t.Recipe] += t.End - t.Start
			switch how := out[t.Recipe].How; t.Task {
			case "compile":
				out[t.Recipe] = Rebuild{How: boundary.HowCompiled}
			case "unpack":
				if how != boundary.HowCompiled {
					out[t.Recipe] = Rebuild{How: boundary.HowBuilt}
				}
			case "package", "package_qa", "populate_sysroot":
				if how == "" {
					out[t.Recipe] = Rebuild{How: boundary.HowPackaged}
				}
			}
		}
	}
	for recipe, b := range out {
		out[recipe] = Rebuild{b.How, spent[recipe]}
	}
	return out
}

// Layer is the layer a recipe came from; empty when the console did not say.
func Layer(r *boundary.BuildRecord, recipe string) string {
	for _, c := range r.Calls {
		if l := c.RecipeLayers[recipe]; l != "" {
			return l
		}
	}
	return ""
}

// Duration is the time spent in BitBake, from the start of the first call to the end of the last. The record has one.
func Duration(r *boundary.BuildRecord) int64 {
	last := r.Calls[len(r.Calls)-1]
	return last.StartedMs + last.DurationMs - r.Calls[0].StartedMs
}
