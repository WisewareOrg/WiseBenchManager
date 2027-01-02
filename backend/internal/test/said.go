package test

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// OrDash is a value as a text, or a dash where there is none.
func OrDash[T any](value *T) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprint(*value)
}

// Described has a line for each part of a run: its state, whether it is silent, how far a build is and what it works
// on, and the results of a test run in the order shown.
func Described(r boundary.Run) []string {
	var out []string
	add := func(p boundary.Part, more ...string) {
		line := fmt.Sprintf("%s %s: %s %s", r.Job, r.Run, p.Key, p.State)
		if p.Silent {
			line += ", silent"
		}
		out = append(out, strings.Join(append([]string{line}, more...), ", "))
	}
	for _, b := range r.Builds {
		var more []string
		if b.Steps != nil {
			more = append(more, fmt.Sprintf("%d of %d", b.Steps.Done, b.Steps.Total))
		}
		var on []string
		for _, w := range b.Working {
			on = append(on, "on "+w.Software+" "+w.Step)
		}
		slices.Sort(on)
		add(b.Part, append(more, on...)...)
	}
	for _, x := range r.Tests {
		var more []string
		for _, result := range x.Results {
			more = append(more, result.Name+" "+string(result.Outcome))
		}
		add(x.Part, more...)
	}
	return out
}

// GoingOn describes every run that goes on, by job.
func GoingOn(now boundary.Now) []string {
	var out []string
	for _, r := range slices.SortedFunc(slices.Values(now.Runs), func(a, b boundary.Run) int { return strings.Compare(a.Job, b.Job) }) {
		out = append(out, Described(r)...)
	}
	return out
}

// Own are the lines that describe one run.
func Own(lines []string, run string) []string {
	var out []string
	for _, l := range lines {
		if strings.HasPrefix(l, run+": ") {
			out = append(out, l)
		}
	}
	return out
}

// BakingAt describes a mock.Baking that has written nothing more.
func BakingAt(run string) []string {
	return []string{run + ": apple.compile running, 1 of 5, on lib compile", run + ": apple.check waiting"}
}

// Cause says what a holder is: its kind, the parts or machines, and Jenkins' words in quotes.
func Cause(h *boundary.Holder) string {
	if h == nil {
		return "nothing"
	}
	out := append([]string{string(h.Kind)}, h.Parts...)
	for _, m := range h.Machines {
		if m.Offline {
			out = append(out, m.Name+" offline")
			continue
		}
		out = append(out, m.Name+" used by "+OrDash(m.Job)+" "+OrDash(m.Run)+" "+OrDash(m.Part))
	}
	if h.Text != "" {
		out = append(out, `"`+h.Text+`"`)
	}
	return strings.Join(out, ", ")
}

// Causes says what each of some waits was for.
func Causes(waits []boundary.Wait) []string {
	var out []string
	for _, w := range waits {
		out = append(out, Cause(&w.Holder))
	}
	return out
}

// AssertWaited ends the test unless the causes of some waits are the ones given, so that it can go on with their times.
func AssertWaited(t T, what string, waits []boundary.Wait, want ...string) {
	t.Helper()
	if got := Causes(waits); !slices.Equal(got, want) {
		t.Fatal(fmt.Sprintf("%s:\n got %q\nwant %q", what, got, want))
	}
}

// WaitTimes are the starts and the ends of some waits, in turn.
func WaitTimes(waits []boundary.Wait) []int64 {
	var out []int64
	for _, w := range waits {
		out = append(out, w.From, int64(w.Until))
	}
	return out
}

// Did says what is told of a build: its steps in their order, and the use of the processor as it began.
func Did(build boundary.BuildDetail) string {
	var steps []string
	for _, s := range build.Steps {
		steps = append(steps, fmt.Sprintf("%s %s %s", s.Software, s.Step, s.State))
	}
	out := strings.Join(steps, ", ")
	if build.Load == nil || len(build.Load.Processor) == 0 || build.Load.Processor[0] == nil {
		return out + "; no load"
	}
	return fmt.Sprintf("%s; processor %g", out, *build.Load.Processor[0])
}

// What Why says of a piece that has no cause of its own.
const (
	NotHeld  = "gone from the caches"
	NotKnown = "not known"
)

// Why says of each piece that a build made again what set that off.
func Why(build boundary.BuildDetail) map[string]string {
	out := map[string]string{}
	for _, r := range build.Rebuilt {
		var causes []string
		for _, c := range r.Causes {
			causes = append(causes, c.Software+" "+c.Step+" "+strings.Join(c.Inputs, " "))
		}
		if r.NotHeld {
			causes = append(causes, NotHeld)
		}
		if causes == nil {
			causes = []string{NotKnown}
		}
		out[r.Software] = strings.Join(causes, ", ")
	}
	return out
}

// Kept is what Souschef says of the log and the files of a run.
func Kept(r boundary.Run) string {
	out := "log " + string(r.Log)
	for _, f := range r.Files {
		state := "kept"
		if f.Deleted {
			state = "deleted"
		}
		out += fmt.Sprintf(", %s %s", f.Path, state)
	}
	if r.FilesGoneEarly {
		out += ", files gone early"
	}
	return out
}

// Warned lists the warnings of the only build of a run, each with how often it came; nil where they are not known.
func Warned(t T, r boundary.Run) []string {
	t.Helper()
	if len(r.Builds) != 1 {
		t.Fatal(fmt.Sprintf("builds %+v, want one", r.Builds))
	}
	if r.Builds[0].Warnings == nil {
		return nil
	}
	out := []string{}
	for _, w := range r.Builds[0].Warnings {
		out = append(out, fmt.Sprintf("%d %s", w.Count, w.Text))
	}
	return out
}

// What Keeping can say.
const (
	FiguresKept    = "figures are kept"
	FiguresNotKept = "figures cannot be kept, and why"
)

// Keeping says whether figures can be kept in the database at an address, whether a reason is given when not, and
// whether that tells where the database is.
func Keeping(t T, k boundary.Keeping, address string) string {
	t.Helper()
	switch {
	case k.Ok && k.Error == nil:
		return FiguresKept
	case k.Ok || k.Error == nil || *k.Error == "":
		return fmt.Sprintf("figures are kept: %t, and no reason fits that", k.Ok)
	}
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{at.Hostname(), strings.TrimPrefix(at.Path, "/")} {
		if strings.Contains(*k.Error, secret) {
			return fmt.Sprintf("figures cannot be kept, and the reason tells %q of the address of the database: %s", secret, *k.Error)
		}
	}
	return FiguresNotKept
}
