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
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/words"
)

// part is a build or a test run.
type part struct {
	kind       kind
	key, label string
	lane       string
	state      boundary.PartState
	// stage is where it ran; nil when it has not started.
	stage                *stage
	started, ended, last console.Time
	// over says that its own work has ended, and open that it went on until its stage ended.
	over, open bool
	// told says that a build had ended before its stage did, by what the log shows.
	told bool
	// steps are the ids of the steps whose failure is its own.
	steps []int
	// calls are the BitBake calls of a build, and inside the test run it was made in.
	calls  []*bitbake.Call
	inside *part
	// printed is what each step of it printed, or for a build in a test that test.
	printed [][]console.Line
	// makes is what the plan says that a build makes; nil when it says nothing.
	makes []product
	// session is what the tests of a test run did, and reported says that the test report has them.
	session  *steps.Pytest
	reported bool
	// holder is what it waits for; nil unless it waits.
	holder *boundary.Holder
}

// span is a stretch of a stage: what ran up to a pytest session, and that session unless the stage ended before one.
type span struct {
	steps []int
	// last is when it wrote its latest line before the session, and heard when the session wrote its own.
	last, heard console.Time
	calls       []*bitbake.Call
	// before is how many of the steps ran before the first BitBake call.
	before int
	// printed is what each step wrote before the session, that of the session included.
	printed [][]console.Line
	session *steps.Pytest
	// at is the step that ran the session, and said what it printed from the start of that on.
	at   console.Step
	said []console.Line
}

func spans(s *stage) []span {
	out := []span{{}}
	for _, x := range s.Steps {
		now := &out[len(out)-1]
		own := x.Lines
		start := steps.Start(own)
		if start >= 0 {
			own = own[:start]
		}
		now.calls, now.printed = append(now.calls, bitbake.Calls(own)...), append(now.printed, own)
		if len(now.calls) == 0 {
			now.before++
		}
		now.last = cmp.Or(heard(own), now.last)
		if start < 0 {
			now.steps = append(now.steps, x.ID)
			continue
		}
		now.at, now.said = x, x.Lines[start:]
		now.session, now.heard = steps.Read(now.said), heard(now.said)
		out = append(out, span{})
	}
	return out
}

// heard is when the latest of some lines was written; zero when that is not known.
func heard(lines []console.Line) console.Time {
	at := console.Time(0)
	for _, l := range lines {
		at = cmp.Or(l.Heard, at)
	}
	return at
}

// split finds the builds and test runs in a stage. A build has all of the stage up to a pytest session; one after a
// session begins with its first BitBake call.
func (r *run) split(s *stage) {
	all := spans(s)
	builds := slices.ContainsFunc(all, func(x span) bool { return len(x.calls) > 0 })
	if len(all) == 1 && !builds && r.next(s.lane) == test {
		p := &part{kind: test, stage: s, session: &steps.Pytest{}, steps: all[0].steps, last: all[0].last, open: true, over: s.over}
		p.printed = all[0].printed
		p.started, p.ended = s.First, s.Last
		r.add(p, words.Stage(s.Name))
		r.report(s, []*part{p})
		return
	}
	var tests []*part
	for i, x := range all {
		if len(x.calls) > 0 || len(all) == 1 {
			p := &part{kind: build, stage: s, calls: x.calls, printed: x.printed, steps: x.steps, last: x.last, open: x.session == nil, told: x.session != nil, over: s.over}
			p.started, p.ended = s.First, s.Last
			if i > 0 {
				p.started, p.steps = x.calls[0].Started, x.steps[min(x.before, len(x.steps)):]
				p.printed = x.printed[x.before:]
			}
			if x.session != nil {
				p.over, p.ended = true, x.session.Started
			}
			r.add(p, "Build")
		}
		if x.session == nil {
			continue
		}
		p := &part{kind: test, stage: s, session: x.session, steps: []int{x.at.ID}, last: x.heard}
		p.started, p.ended, p.printed = x.session.Started, cmp.Or(x.session.Ended, x.session.Last), [][]console.Line{x.said}
		p.over = x.session.Counts != nil || s.over
		p.open = x.session.Counts == nil && i == len(all)-2 && len(all[i+1].steps) == 0
		if !builds {
			p.steps = append(p.steps, x.steps...)
		}
		label := words.Stage(s.Name)
		if suite := words.Suite(x.at.Command); suite != "" {
			label = words.Name(suite) + " tests"
		}
		r.add(p, label)
		tests = append(tests, p)
		r.within(p)
	}
	r.report(s, tests)
}

// next is the kind of the declared step that follows the parts already found; without one, a lane's first part is a build.
func (r *run) next(lane string) kind {
	have := 0
	for _, p := range r.parts {
		if p.lane == lane && p.inside == nil {
			have++
		}
	}
	if declared := r.declared(lane); have < len(declared) {
		return declared[have].Kind
	}
	if have == 0 {
		return build
	}
	return test
}

// declared are the builds and tests that the plan names for a lane.
func (r *run) declared(name string) []planned {
	for _, l := range r.plan {
		if l.Lane == name {
			return l.Steps
		}
	}
	return nil
}

// add names a part after the first declared step of its kind that has not started, else after its stage.
func (r *run) add(p *part, label string) {
	p.lane = p.stage.lane
	r.parts = append(r.parts, p)
	declared := r.declared(p.lane)
	if i := slices.IndexFunc(declared, func(d planned) bool { return d.Kind == p.kind && d.part == nil }); i >= 0 {
		p.key, p.label, p.makes, declared[i].part = declared[i].key, declared[i].Label, declared[i].Makes, p
		return
	}
	p.key, p.label = r.named(p.stage), label
}

// named is a name for a part that no plan declared, after its stage.
func (r *run) named(s *stage) string {
	return r.unused(cmp.Or(s.lane, "-") + "." + cmp.Or(words.Slug(words.Stage(s.Name)), "stage"))
}

// unused is a name that neither a part nor a declared step has.
func (r *run) unused(name string) string {
	return unused(name, func(key string) bool {
		return slices.ContainsFunc(r.parts, func(p *part) bool { return p.key == key }) ||
			slices.ContainsFunc(r.plan, func(l lane) bool {
				return slices.ContainsFunc(l.Steps, func(d planned) bool { return d.key == key })
			})
	})
}

// unused is the name, or, when it is taken, the name with ~2 or the next number that is free.
func unused(name string, taken func(string) bool) string {
	out := name
	for n := 2; taken(out); n++ {
		out = name + "~" + strconv.Itoa(n)
	}
	return out
}

// within adds the builds that the tests of a test run made.
func (r *run) within(p *part) {
	for i, calls := range p.session.Calls {
		last := calls[len(calls)-1]
		told := last.Summary != nil || i < len(p.session.Calls)-1 || !p.session.Building
		b := &part{
			kind: build, label: "Build", key: r.unused(p.key + ".build"), lane: p.lane, stage: p.stage, inside: p, calls: calls,
			started: calls[0].Started, ended: cmp.Or(last.Closed, last.Last), last: last.Last,
			printed: [][]console.Line{p.session.Printed[i]},
			over:    told || p.over,
			told:    told,
		}
		r.parts = append(r.parts, b)
	}
}

// report gives the test runs of a stage the cases that were reported in it. Two sessions are told apart by the files
// they named.
func (r *run) report(s *stage, tests []*part) {
	if r.Report == nil || len(tests) == 0 {
		return
	}
	cases := make([][]steps.Case, len(tests))
	for _, suite := range r.Report.Suites {
		if !slices.Contains(suite.Blocks, strconv.Itoa(s.ID)) {
			continue
		}
		for _, c := range suite.Cases {
			of := max(0, slices.IndexFunc(tests, func(p *part) bool { return p.session.Names(c) }))
			cases[of] = append(cases[of], c)
		}
	}
	for i, p := range tests {
		p.reported = len(cases[i]) > 0
		p.session.Complete(cases[i])
	}
}

// judge says how a part stands that has started.
func (p *part) judge() {
	unnamed := ""
	if p.open {
		unnamed = p.stage.unnamed()
	}
	broke := p.stage.ends(failed, p.steps) || unnamed == failed
	cut := p.stage.ends(aborted, p.steps) || unnamed == aborted
	unclosed := slices.ContainsFunc(p.calls, func(c *bitbake.Call) bool { return c.Summary == nil })
	switch {
	case !p.over:
		p.state = boundary.PartStateRunning
	case broke, p.bad():
		p.state = boundary.PartStateFailed
	case p.kind == build && p.inside == nil && p.stage.said.Status == "":
		p.state = boundary.PartStateUnknown
	case cut, unclosed && !p.lost():
		p.state = boundary.PartStateStopped
	case unclosed, p.kind == test && p.session.Counts == nil && !p.reported:
		p.state = boundary.PartStateUnknown
	default:
		p.state = boundary.PartStatePassed
	}
}

// lost says that the log went before the end of a build could be read.
func (p *part) lost() bool { return p.stage.Lost && !p.told }

// bad says whether BitBake or pytest tells of a failure.
func (p *part) bad() bool {
	if p.kind == build {
		return slices.ContainsFunc(p.calls, func(c *bitbake.Call) bool { return c.Failed() })
	}
	// The closing line can count a failure that is named nowhere.
	return p.session.Counts["failed"]+p.session.Counts["error"] > 0 || slices.ContainsFunc(p.session.Tests, func(t steps.Test) bool {
		return fails(t.Outcome)
	})
}

func fails(o boundary.ResultOutcome) bool {
	return o == boundary.ResultOutcomeFailed || o == boundary.ResultOutcomeError
}

// machine is the kind of machine of a part; empty when it is not known.
func (r *run) machine(p *part) string {
	if p.lane != "" {
		return p.lane
	}
	known := map[string]bool{}
	for _, l := range r.plan {
		known[l.Lane] = true
	}
	own := ""
	for _, o := range r.parts {
		name := o.lane
		for _, c := range o.calls {
			name = cmp.Or(name, c.Machine)
		}
		if name == "" {
			continue
		}
		known[name] = true
		if o == p || o.stage == p.stage {
			own = cmp.Or(own, name)
		}
	}
	// A part of which nothing names the kind, in a run that has only one, is of that one.
	if own == "" && len(known) == 1 {
		for name := range known {
			return name
		}
	}
	if own == "" && p.stage != nil {
		own = p.stage.Agent
	}
	return own
}

// commit is what a part built or tested; empty when nobody recorded it. A test run whose lane built nothing tests an image
// of another run, and says itself which; what it said last counts.
func (r *run) commit(p *part) string {
	if p.kind == build {
		return r.built(p)
	}
	for _, o := range r.parts {
		if o.kind == build && o.inside == nil && o.lane == p.lane && o.stage != nil {
			return r.built(o)
		}
	}
	return steps.Tested(slices.Concat(p.printed...))
}

// built is the checkout of the run that BitBake names among its layers, else the one of the build's stage. A pipeline
// can check a branch out and then move to the commit of the run.
func (r *run) built(p *part) string {
	for _, c := range p.calls {
		for _, commit := range r.Console.Commits {
			for _, revision := range c.Layers {
				if strings.Contains(revision, commit) {
					return commit
				}
			}
		}
	}
	return p.stage.Commit
}

// shown is what the pages are told of any part.
func (r *run) shown(p *part) boundary.Part {
	out := boundary.Part{Key: p.key, Label: p.label, State: p.state, Holder: p.holder, Machine: boundary.Known(r.machine(p))}
	if p.stage == nil {
		return out
	}
	if id := r.commit(p); id != "" {
		out.Commit = &boundary.Commit{ID: id, Message: boundary.Known(r.Console.Messages[id])}
	}
	out.StartedAt, out.LastOutputAt = p.started, p.last
	if p.inside != nil {
		out.Waits = []boundary.Wait{}
	}
	if p.over {
		out.EndedAt = p.ended
	}
	since := cmp.Or(p.last, p.started)
	out.Silent = p.state == boundary.PartStateRunning && since != 0 && r.At-since >= quiet
	if out.EndedAt != 0 && out.StartedAt != 0 {
		out.DurationMs = new(int64(out.EndedAt - out.StartedAt))
	}
	return out
}

func (p *part) build() boundary.BuildPart {
	out := boundary.BuildPart{Products: p.products(), Working: []boundary.WorkingStep{}, Failures: []boundary.StepFailure{}}
	if p.inside != nil {
		out.Inside = &p.inside.key
	}
	if p.stage != nil {
		out.Warnings = bitbake.Warnings(p.printed...)
		// It can have given some in what nobody has read.
		if len(out.Warnings) == 0 && p.lost() {
			out.Warnings = nil
		}
	}
	for _, c := range p.calls {
		if n := c.Tasks; n != nil {
			out.Steps = cmp.Or(out.Steps, &boundary.Progress{})
			out.Steps.Done += max(0, n.Done-c.Numbered())
			out.Steps.Total += n.Total
		}
		if n := c.Lookups; n != nil {
			out.Lookups = cmp.Or(out.Lookups, &boundary.Lookups{})
			out.Lookups.Wanted += n.Wanted
			out.Lookups.Found += n.Found
		}
		for _, t := range c.Ran {
			if t.Failed {
				out.Failures = append(out.Failures, boundary.StepFailure{Software: t.Recipe, Step: t.Name, Reason: t.Reason})
			}
		}
	}
	if !p.over && len(p.calls) > 0 {
		for _, t := range p.calls[len(p.calls)-1].Running {
			out.Working = append(out.Working, boundary.WorkingStep{Software: t.Recipe, Step: t.Name, Since: t.Start})
		}
	}
	return out
}

// products are what a build makes: what the plan says, else the images that BitBake puts together, else what it is called.
func (p *part) products() []boundary.Product {
	out := []boundary.Product{}
	for _, x := range p.makes {
		out = append(out, x.Product)
	}
	if p.makes != nil {
		return out
	}
	for _, c := range p.calls {
		for _, name := range c.Images() {
			if image := (boundary.Product{Name: name, Image: true}); !slices.Contains(out, image) {
				out = append(out, image)
			}
		}
	}
	if len(out) == 0 && p.inside == nil {
		out = append(out, boundary.Product{Name: p.label})
	}
	return out
}

func (p *part) tests() boundary.TestPart {
	if p.stage == nil {
		return boundary.TestPart{}
	}
	out := boundary.TestPart{Total: p.total()}
	if !p.over {
		out.Results = []boundary.Result{}
		if p.session.On != "" {
			out.Printed = new(len(p.session.Output))
		}
	}
	for i, t := range p.session.Tests {
		if p.over && t.Outcome == boundary.ResultOutcomeRunning {
			t.Outcome = boundary.ResultOutcomeUnfinished
		}
		out.Results = append(out.Results, boundary.Result{
			Test: t.ID, File: t.File, Name: t.Name, Outcome: t.Outcome, Order: i, StartedAt: t.Started, Ms: t.Took, Reason: t.Reason,
			Requirement: t.Requirement, Values: append([]boundary.Value{}, t.Values...),
		})
	}
	return out
}

// output is what the test that is on has printed.
func (p *part) output() boundary.TestOutput {
	out := boundary.TestOutput{Test: boundary.Known(p.session.On), Lines: p.session.Output}
	if out.Lines == nil && !p.session.Nameless {
		out.Lines = []string{}
	}
	return out
}

// total is how many tests there are, as far as the session or its report says.
func (p *part) total() *int {
	counted := 0
	for _, word := range []string{"passed", "failed", "error", "skipped", "xfailed", "xpassed"} {
		counted += p.session.Counts[word]
	}
	n := cmp.Or(p.session.Selected, max(counted, len(p.session.Tests)))
	if n == 0 || p.session.Unread || p.session.Selected == 0 && p.session.Counts == nil && !p.reported {
		return nil
	}
	return &n
}
