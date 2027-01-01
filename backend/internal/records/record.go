// Package records puts together what a build did: from what BitBake printed, and from the files of BitBake that a run
// can keep. All of it is text.
package records

import (
	"cmp"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

const (
	// narrowest is the least time that a figure of the load stands for, in milliseconds, and most how many figures there are.
	narrowest = 5000
	most      = 600
)

// Detail is what a build did, from its BitBake calls and the files its run kept of it, which may be none. What it made again
// is not explained yet. Calls are nil where the log does not show the build.
func Detail(of boundary.Build, calls []*bitbake.Call, files Files) boundary.BuildDetail {
	timed, load := course(calls, files, of.StartedAt, of.EndedAt)
	return boundary.BuildDetail{
		Steps: timed, Load: load, Missed: missed(of.Lookups, files.distilled().Missed), Rebuilt: rebuilt(calls, timed),
		Images: images(of, calls, files),
	}
}

// course gives the steps in the order they started, and the load. A log without times tells neither, since then nothing says
// which of the files are of this build.
func course(calls []*bitbake.Call, files Files, started, ended console.Time) ([]boundary.BuildStep, *boundary.Load) {
	if len(calls) == 0 || calls[0].Started == 0 {
		return nil, nil
	}
	timed := []boundary.BuildStep{}
	var processor, memory []sample
	for i, c := range calls {
		cut := ended
		if i+1 < len(calls) {
			cut = calls[i+1].Started
		}
		root := files.of(c)
		timed = append(timed, steps(c, files, root, cut)...)
		processor = append(processor, samples(files[path.Join(root, "reduced_proc_stat.log")], 2, busy)...)
		memory = append(memory, samples(files[path.Join(root, "reduced_proc_meminfo.log")], 4, taken)...)
	}
	slices.SortStableFunc(timed, func(a, b boundary.BuildStep) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.Ms, b.Ms))
	})
	if len(processor)+len(memory) == 0 || started == 0 || ended <= started {
		return timed, nil
	}
	width := max(narrowest, upwards(int64(ended-started), most*1000)*1000)
	return timed, &boundary.Load{
		BucketMs: width, Processor: spread(processor, int64(started), int64(ended), width),
		Memory: spread(memory, int64(started), int64(ended), width),
	}
}

// of is the folder that buildstats made for a call; empty when it was not kept. Buildstats names it by a time of its own,
// so it is the one that started within the call.
func (f Files) of(c *bitbake.Call) string {
	for name, text := range f {
		if path.Base(name) != "build_stats" {
			continue
		}
		if at := moment(text, "Build Started: "); at >= c.Started && at <= c.Last {
			return path.Dir(name)
		}
	}
	return ""
}

// steps are those of a call that started, with the times that buildstats kept. One that was still on is cut off.
func steps(c *bitbake.Call, files Files, root string, cut console.Time) []boundary.BuildStep {
	var out []boundary.BuildStep
	add := func(t bitbake.Task, name string, state boundary.StepState) {
		text := files[path.Join(root, t.PF, "do_"+name)]
		start, end := cmp.Or(moment(text, "Started: "), t.Start), cmp.Or(moment(text, "Ended: "), t.End)
		out = append(out, boundary.BuildStep{
			Software: t.Recipe, Version: t.Version, Step: name, Start: int64(start), Ms: int64(max(0, end-start)), State: state,
		})
	}
	for _, t := range c.Restored {
		add(t, t.Name+"_setscene", boundary.StepStatePassed)
	}
	for _, t := range c.Ran {
		state := boundary.StepStatePassed
		if t.Failed {
			state = boundary.StepStateFailed
		}
		add(t, t.Name, state)
	}
	for _, t := range c.Running {
		t.End = cut
		add(t, t.Name, boundary.StepStateStopped)
	}
	return out
}

// moment reads the time in seconds that follows a name at the start of a line; zero when there is none.
func moment(text, name string) console.Time {
	for line := range strings.Lines(text) {
		if at, found := strings.CutPrefix(line, name); found {
			if seconds := numbers(at); len(seconds) > 0 {
				return console.Time(seconds[0] * 1000)
			}
		}
	}
	return 0
}

// sample is how much of something was in use at a time in milliseconds, from 0 to 1.
type sample struct {
	at    int64
	share float64
}

// samples reads pairs of lines: an epoch second, then figures, of which share makes one from the first few. What is damaged
// is left out.
func samples(text string, few int, share func([]float64) float64) []sample {
	var out []sample
	lines := strings.Split(text, "\n")
	for i := range len(lines) - 1 {
		second, err := strconv.ParseInt(lines[i], 10, 64)
		if err != nil {
			continue
		}
		figures := numbers(lines[i+1])
		if len(figures) < few {
			continue
		}
		if x := share(figures); finite(x) {
			out = append(out, sample{second * 1000, x})
		}
	}
	return out
}

// numbers reads the numbers of a line; nil when one of its words is none.
func numbers(line string) []float64 {
	var out []float64
	for _, word := range strings.Fields(line) {
		n, err := strconv.ParseFloat(word, 64)
		if err != nil || !finite(n) {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// finite says whether something is a number that JSON can hold.
func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// busy is the processor's share, from those of its users, of the system and of waiting for input and output.
func busy(figures []float64) float64 { return figures[0] + figures[1] }

// taken is the memory's share, from all of it, what is free, and what buffers and the cache hold.
func taken(figures []float64) float64 {
	return (figures[0] - figures[1] - figures[2] - figures[3]) / figures[0]
}

// spread gives the mean of the samples in each stretch of a time; nil where there is none.
func spread(from []sample, started, ended, width int64) []*float64 {
	out := make([]*float64, upwards(ended-started, width))
	in := make([][]float64, len(out))
	for _, s := range from {
		if i := (s.at - started) / width; s.at >= started && s.at < ended {
			in[i] = append(in[i], s.share)
		}
	}
	for i, shares := range in {
		if len(shares) == 0 {
			continue
		}
		sum := 0.0
		for _, x := range shares {
			sum += x
		}
		out[i] = new(sum / float64(len(shares)))
	}
	return out
}

// upwards divides and rounds up.
func upwards(a, b int64) int64 { return (a + b - 1) / b }
