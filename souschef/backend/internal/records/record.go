// Package records reads what a Yocto build leaves behind: BitBake's console output, buildstats and buildhistory. All of
// it is text.
package records

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"
)

// bucket is the width of one step of a call's load over time.
const bucket = 5 * time.Second

// Record is what one build did: its BitBake calls in order.
type Record struct {
	Machine string  `json:"machine"`
	Commit  *string `json:"commit"`
	Calls   []*Call `json:"calls"`
}

// Call is one run of BitBake.
type Call struct {
	ID           string            `json:"id"`
	Outcome      string            `json:"outcome"`
	Settings     map[string]string `json:"settings"`
	Started      int64             `json:"started_ms"`
	Duration     int64             `json:"duration_ms"`
	Sstate       *Sstate           `json:"sstate"`
	RecipeLayers map[string]string `json:"recipe_layers"`
	Tasks        []Task            `json:"tasks"`
	Restored     map[string]int    `json:"restored"`
	Load         *Load             `json:"load"`
	Issues       []*Issue          `json:"issues"`
	Image        *Image            `json:"image"`
	Layers       map[string]string `json:"layers"`

	restores []Task
	files    map[string]string
}

// Sstate is BitBake's own count of what a call wanted from the cache and where it was found.
type Sstate struct {
	Wanted  int `json:"wanted"`
	Local   int `json:"local"`
	Mirrors int `json:"mirrors"`
	Missed  int `json:"missed"`
	Current int `json:"current"`
}

// Task is one task that ran. The measured figures are nil when no buildstats were kept.
type Task struct {
	Recipe, Version, Name string
	Start, End            int64
	Failed                bool
	CPU, RSS, Written     *int64

	pf string
}

// MarshalJSON writes a task as the row the pages read; a build has thousands.
func (t Task) MarshalJSON() ([]byte, error) {
	outcome := 0
	if t.Failed {
		outcome = 1
	}
	return json.Marshal([]any{t.Recipe, t.Version, t.Name, t.Start, t.End, outcome, t.CPU, t.RSS, t.Written})
}

// Load is how many tasks ran at once and how busy the processor was, per bucket of time.
type Load struct {
	BucketS   int        `json:"bucket_s"`
	Tasks     []float64  `json:"tasks"`
	Processor []*float64 `json:"processor"`
}

// Issue is a warning or an error BitBake printed.
type Issue struct {
	Level   string  `json:"level"`
	Message string  `json:"message"`
	Count   int     `json:"count"`
	Recipe  *string `json:"recipe"`
	Task    *string `json:"task"`
}

// New puts a build's record together from its calls and the files its run kept, which may be none.
func New(calls []*Call, files Files, commit *string) *Record {
	r := &Record{Commit: commit, Calls: calls}
	for _, c := range calls {
		if m := c.Settings["MACHINE"]; m != "" {
			r.Machine = m
		}
		processor := files.measure(c)
		c.Load = c.load(processor)
		c.offsets()
	}
	for i, c := range calls {
		if i == len(calls)-1 && c.Outcome == "succeeded" {
			c.Image = files.image(r.Machine, imageRecipe(calls))
		}
	}
	return r
}

// imageRecipe is the recipe whose root filesystem the build made; empty when it made none.
func imageRecipe(calls []*Call) string {
	for _, c := range calls {
		for _, t := range c.Tasks {
			if t.Name == "rootfs" {
				return t.Recipe
			}
		}
	}
	return ""
}

// offsets turns the tasks' times into milliseconds from the start of the call.
func (c *Call) offsets() {
	for i := range c.Tasks {
		c.Tasks[i].Start -= c.Started
		c.Tasks[i].End -= c.Started
	}
	sort.SliceStable(c.Tasks, func(i, j int) bool { return c.Tasks[i].Start < c.Tasks[j].Start })
}

// load spreads the tasks and the processor samples, which are by epoch second, over the call's buckets.
func (c *Call) load(processor map[int64]float64) *Load {
	if c.Duration <= 0 {
		return nil
	}
	width := bucket.Milliseconds()
	n := int(c.Duration/width) + 1
	busy := make([]float64, n)
	for _, t := range append(append([]Task{}, c.Tasks...), c.restores...) {
		for b := max(0, (t.Start-c.Started)/width); b < int64(n) && c.Started+b*width < t.End; b++ {
			from := c.Started + b*width
			busy[b] += float64(min(from+width, t.End)-max(from, t.Start)) / float64(width)
		}
	}
	sum, seen := make([]float64, n), make([]int, n)
	for second, share := range processor {
		if b := (second*1000 - c.Started) / width; b >= 0 && b < int64(n) {
			sum[b] += share
			seen[b]++
		}
	}
	l := &Load{BucketS: int(bucket.Seconds()), Tasks: busy, Processor: make([]*float64, n)}
	for b := range n {
		l.Tasks[b] = round(busy[b], 100)
		if seen[b] > 0 {
			share := round(sum[b]/float64(seen[b]), 1000)
			l.Processor[b] = &share
		}
	}
	return l
}

func round(x, to float64) float64 { return math.Round(x*to) / to }

// Rebuild is a recipe the cache did not hold, or held only in part.
type Rebuild struct {
	// How is "compiled", "built" when it had nothing to compile, or "packaged" when only its packages were made again.
	How   string
	Spent int64
}

// Built is the recipes the build had to build or package again, with the task time each took. A recipe taken from the
// cache runs small tasks of its own, but none that count here.
func (r *Record) Built() map[string]Rebuild {
	out, spent := map[string]Rebuild{}, map[string]int64{}
	for _, c := range r.Calls {
		for _, t := range c.Tasks {
			spent[t.Recipe] += t.End - t.Start
			switch t.Name {
			case "compile":
				out[t.Recipe] = Rebuild{How: "compiled"}
			case "unpack":
				if out[t.Recipe].How != "compiled" {
					out[t.Recipe] = Rebuild{How: "built"}
				}
			case "package", "package_qa", "populate_sysroot":
				if out[t.Recipe].How == "" {
					out[t.Recipe] = Rebuild{How: "packaged"}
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
func (r *Record) Layer(recipe string) string {
	for _, c := range r.Calls {
		if l := c.RecipeLayers[recipe]; l != "" {
			return l
		}
	}
	return ""
}

// Duration is the time spent in BitBake, from the start of the first call to the end of the last.
func (r *Record) Duration() int64 {
	if len(r.Calls) == 0 {
		return 0
	}
	last := r.Calls[len(r.Calls)-1]
	return last.Started + last.Duration - r.Calls[0].Started
}

// layerOf is the directory above a recipe file's first recipes directory, by Yocto's layout.
func layerOf(file string) string {
	parts := strings.Split(file, "/")
	for i, p := range parts {
		if i > 0 && strings.HasPrefix(p, "recipes") {
			return parts[i-1]
		}
	}
	return ""
}
