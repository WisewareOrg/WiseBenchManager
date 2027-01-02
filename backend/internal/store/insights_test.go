package store

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/limits"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

const meadow = "https://git.example/group/meadow.git"

// line is what came of a test on a kind of machine, a letter for each run:
//
//	P passed   F failed   E error   S skipped   U unfinished   . not in that run
//	* failed in a run that still goes on
//	D failed in a session that printed only dots, which named none of its other tests
//	X failed first of several tests, which ended the session
//	N failed as the only test of a session that printed only dots
type line struct {
	machine, test, results string
	values                 []measured
	// set is the label of its test runs; each is called like its part where that is left out.
	set string
}

// measured is a value that a test measured, a word for each run: the figure, or `.` where there is none. Its limits read
// `min 5 max 60`. A name can have a unit with it, as in `fan in rpm`, or `fan in -` for none.
type measured struct{ name, figures, limits string }

// units are those of some values; all others are said to be in seconds, whatever they are.
var units = map[string]string{"battery": "%", "image size": "MB", "noise": "dB", "temperature": "°C", "voltage": "V"}

// history gives the runs that lines tell of, all of the one job of a project. Run n begins at hour n, and each line is a
// test run of its own in it.
func history(project string, lines ...line) []Run {
	var out []Run
	for i, l := range lines {
		for n, letter := range l.results {
			if n == len(out) {
				run := past(n+1, boundary.PartStatePassed, nil, nil)
				run.Job, run.Project = nameOf(project), project
				out = append(out, run)
			}
			if letter == '.' {
				continue
			}
			if letter == '*' {
				out[n].Ended = nil
			}
			result := resultOf(l.test, letter)
			for _, m := range l.values {
				if figures := strings.Fields(m.figures); n < len(figures) && figures[n] != "." {
					result.Values = append(result.Values, m.value(figures[n]))
				}
			}
			part := piece(n+1, fmt.Sprintf("%s.%d", l.machine, i), l.machine, stateOf(letter))
			part.Label = cmp.Or(l.set, part.Label)
			total := 1
			if letter == 'D' || letter == 'X' {
				total = 3
			}
			out[n].Tests = append(out[n].Tests, boundary.TestRun{Part: part, TestPart: boundary.TestPart{Total: &total, Results: []boundary.Result{result}}})
		}
	}
	return out
}

// stateOf is how a test run ended whose only test that is told of has a letter.
func stateOf(letter rune) boundary.PartState {
	switch letter {
	case 'P', 'S':
		return boundary.PartStatePassed
	case 'U':
		return boundary.PartStateStopped
	}
	return boundary.PartStateFailed
}

// resultOf is the result of a test, which is in the file `a.py` unless its name begins with another, as in `b.py::test_a`.
func resultOf(test string, letter rune) boundary.Result {
	file, name, apart := strings.Cut(test, "::")
	if !apart {
		file, name = "a.py", test
	}
	out := boundary.Result{Test: file + "::" + name, File: file, Name: name, Values: []boundary.Value{}, Outcome: map[rune]boundary.ResultOutcome{
		'P': boundary.ResultOutcomePassed, 'E': boundary.ResultOutcomeError, 'S': boundary.ResultOutcomeSkipped, 'U': boundary.ResultOutcomeUnfinished,
	}[letter]}
	out.Outcome = cmp.Or(out.Outcome, boundary.ResultOutcomeFailed)
	if fails(out.Outcome) {
		out.Reason = new("it fell")
	}
	// What pytest names only in its closing list has no times.
	if letter != 'D' && letter != 'N' {
		out.StartedAt, out.Ms = console.Time(began.UnixMilli()), new(int64(5))
	}
	return out
}

func (m measured) value(figure string) boundary.Value {
	var bounds [2]*float64
	words := strings.Fields(m.limits)
	for i := 0; i < len(words); i += 2 {
		bounds[slices.Index([]string{"max", "min"}, words[i])] = new(number(words[i+1]))
	}
	name, unit, _ := strings.Cut(m.name, " in ")
	told := new(cmp.Or(unit, units[name], "s"))
	if unit == "-" {
		told = nil
	}
	return limits.Judge(boundary.Value{Name: name, Value: number(figure), Unit: told, Limits: limits.Of(bounds[0], new("REQ-012"), bounds[1], nil)})
}

func number(text string) float64 {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil {
		panic(err)
	}
	return n
}

func (s *shelf) insights(project, machine string) *boundary.Insights {
	s.t.Helper()
	got, err := s.Insights(s.t.Context(), project, machine)
	if err != nil {
		s.t.Fatalf("insights of %s on %s: %v", project, machine, err)
	}
	return got
}

func (s *shelf) test(project, machine, test string) *boundary.TestHistory {
	s.t.Helper()
	got, err := s.Test(s.t.Context(), project, machine, "a.py::"+test)
	if err != nil {
		s.t.Fatalf("history of %s in %s on %s: %v", test, project, machine, err)
	}
	return got
}

// ranking is the list of the least reliable tests, each as "<test> <passes>/<runs> <letters of its latest runs>".
func ranking(of *boundary.Insights) []string {
	out := []string{}
	for _, r := range of.Reliability {
		letters := ""
		for _, x := range r.Latest {
			letters += strings.ToUpper(string(x.Outcome[:1]))
		}
		out = append(out, fmt.Sprintf("%s %d/%d %s", r.Name, r.Passes, r.Runs, letters))
	}
	return out
}

// margins is a list of values, each as "<name> <value> in <job> <run>, left <share in each of its latest runs>".
func margins(list []boundary.Margin) []string {
	out := []string{}
	for _, m := range list {
		left := ""
		for _, x := range m.Latest {
			left += " " + share(x.Left)
		}
		out = append(out, fmt.Sprintf("%s %g in %s %s, left%s", m.Value.Name, m.Value.Value, m.Job, m.Run, left))
	}
	return out
}

func share(of *float64) string {
	if of == nil {
		return "-"
	}
	return fmt.Sprintf("%.3g", *of)
}

func TestTheShareOfPasses(t *testing.T) {
	passes := func(n int) string { return strings.Repeat("P", n) }
	one := func(results string) []line { return []line{{machine: "apple", test: "test_a", results: results}} }
	for name, c := range map[string]struct {
		lines []line
		// ranked are the rows of the ranking.
		ranked []string
	}{
		"all passed":      {one("PPPP"), []string{"test_a 4/4 PPPP"}},
		"some passed":     {one("PFPP"), []string{"test_a 3/4 PFPP"}},
		"none passed":     {one("FF"), []string{"test_a 0/2 FF"}},
		"an error":        {one("PE"), []string{"test_a 1/2 PE"}},
		"skipped in some": {one("SPSF"), []string{"test_a 1/2 SPSF"}},
		"skipped in all": {
			append(one("SS"), line{machine: "apple", test: "test_b", results: "P"}), []string{"test_b 1/1 P"},
		},
		"failed first of 49 runs":  {one("F" + passes(48)), []string{"test_a 48/49 " + passes(16)}},
		"failed first of 50 runs":  {one("F" + passes(49)), []string{"test_a 49/50 " + passes(16)}},
		"failed first of 51 runs":  {one("F" + passes(50)), []string{"test_a 50/50 " + passes(16)}},
		"earlier runs for skipped": {one("F" + passes(49) + "SSS"), []string{"test_a 49/50 " + passes(13) + "SSS"}},
		"failed in a run that goes on": {
			one("PP*"), []string{"test_a 2/2 PP"},
		},
		"cut off in the last run": {one("PPU"), []string{"test_a 2/2 PP"}},
		"twice in each run, failed in one and broken off in one": {
			append(one("PPSE"), one("PFPP")...), []string{"test_a 2/4 PFPE"},
		},
		"named only because it failed":       {one("PPD"), []string{"test_a 2/2 PP"}},
		"failed and ended the session":       {one("PPX"), []string{"test_a 2/3 PPF"}},
		"failed as all that the session had": {one("PPN"), []string{"test_a 2/3 PPF"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newShelf(t)
			s.hold(history(orchard, c.lines...)...)

			same(t, "ranking", ranking(s.insights(orchard, "apple")), c.ranked)
		})
	}
}

func TestTheLeastReliableTestStandsFirst(t *testing.T) {
	s := newShelf(t)
	s.hold(history(orchard,
		line{machine: "apple", test: "test_good", results: "PPPP"},
		line{machine: "apple", test: "test_half", results: "PFPF"},
		line{machine: "apple", test: "test_equal", results: "FPFP"},
		line{machine: "apple", test: "test_bad", results: "FFFF"},
		line{machine: "apple", test: "test_same", results: "PPPF"},
		line{machine: "apple", test: "test_skipped", results: "SSSS"},
		line{machine: "apple", test: "test_here", results: "SSSS"},
		line{machine: "apple", test: "test_mended", results: "F" + strings.Repeat("P", 50) + "*"},
		line{machine: "pear", test: "test_good", results: "FFPF"},
		line{machine: "pear", test: "test_bad", results: "PPPP"},
		line{machine: "pear", test: "test_here", results: "FPFP"},
	)...)
	s.hold(history(meadow,
		line{machine: "apple", test: "test_same", results: "FFFFP"},
		line{machine: "apple", test: "test_meadow", results: "F"},
	)...)

	for _, c := range []struct {
		project, machine string
		want             []string
	}{
		{orchard, "apple", []string{
			"test_bad 0/4 FFFF", "test_equal 2/4 FPFP", "test_half 2/4 PFPF", "test_same 3/4 PPPF", "test_good 4/4 PPPP",
			"test_mended 50/50 " + strings.Repeat("P", 16),
		}},
		{orchard, "pear", []string{"test_good 1/4 FFPF", "test_here 2/4 FPFP", "test_bad 4/4 PPPP"}},
		{meadow, "apple", []string{"test_meadow 0/1 F", "test_same 1/5 FFFFP"}},
	} {
		same(t, "ranking of "+c.project+" on "+c.machine, ranking(s.insights(c.project, c.machine)), c.want)
	}
	ranked := s.insights(orchard, "apple").Reliability
	if len(ranked) == 0 || len(ranked[0].Latest) == 0 {
		t.Fatalf("the ranking %+v has no first test with its runs", ranked)
	}
	first := ranked[0]
	same(t, "whole name of the first", first.Test, "a.py::test_bad")
	same(t, "its oldest run shown", first.Latest[0].Job+" "+first.Latest[0].Run, "orchard 1")
	var starts []int64
	for _, x := range first.Latest {
		starts = append(starts, x.At)
	}
	hour := func(n time.Duration) int64 { return began.Add(n * time.Hour).UnixMilli() }
	same(t, "when its runs started", starts, []int64{hour(1), hour(2), hour(3), hour(4)})
}

func TestATestBelongsToTheSetThatHeldItLast(t *testing.T) {
	s := newShelf(t)
	s.hold(history(orchard,
		line{machine: "apple", set: "smoke", test: "test_stays", results: "PP."},
		line{machine: "apple", set: "soak", test: "test_to_smoke", results: "P.."},
		line{machine: "apple", set: "smoke", test: "test_to_smoke", results: ".F."},
		line{machine: "apple", set: "smoke", test: "test_to_soak", results: "P.."},
		line{machine: "apple", set: "soak", test: "test_to_soak", results: ".P."},
		line{machine: "apple", set: "smoke", test: "test_skipped_last", results: "P.."},
		line{machine: "apple", set: "soak", test: "test_skipped_last", results: ".S."},
		line{machine: "apple", set: "soak", test: "test_in_three", results: ".P."},
		line{machine: "apple", set: "smoke", test: "test_in_three", results: ".P."},
		line{machine: "apple", set: "stress", test: "test_in_three", results: ".P."},
		line{machine: "apple", set: "smoke", test: "test_cut_off", results: "P.."},
		line{machine: "apple", set: "soak", test: "test_cut_off", results: ".U."},
		line{machine: "apple", set: "smoke", test: "test_dots", results: "P.."},
		line{machine: "apple", set: "soak", test: "test_dots", results: ".D."},
		line{machine: "apple", set: "smoke", test: "test_goes_on", results: "P.."},
		line{machine: "apple", set: "soak", test: "test_goes_on", results: "..*"},
		line{machine: "pear", set: "soak", test: "test_stays", results: ".P."},
	)...)
	s.hold(history(meadow, line{machine: "apple", set: "stress", test: "test_stays", results: "PPP"})...)

	for _, c := range []struct {
		project, machine string
		want             map[string]string
	}{
		{orchard, "apple", map[string]string{
			"test_stays": "smoke", "test_to_smoke": "smoke", "test_to_soak": "soak", "test_skipped_last": "soak", "test_in_three": "smoke",
			"test_cut_off": "smoke", "test_dots": "smoke", "test_goes_on": "smoke",
		}},
		{orchard, "pear", map[string]string{"test_stays": "soak"}},
		{meadow, "apple", map[string]string{"test_stays": "stress"}},
	} {
		sets := map[string]string{}
		for _, r := range s.insights(c.project, c.machine).Reliability {
			sets[r.Name] = r.Label
		}
		same(t, "set of each test of "+c.project+" on "+c.machine, sets, c.want)
	}
}

func TestTheThinnestMarginStandsFirstAndLimitsOfZeroStandApart(t *testing.T) {
	s := newShelf(t)
	orchards := history(orchard,
		line{machine: "apple", test: "test_a", results: "PP", values: []measured{
			{"battery", "15 10", "min 20"},
			{"boot time", "50 75", "max 60"},
			{"cold", "-20 -10", "min -40"},
			{"image size", "100 150", "max 200"},
			{"lifetime", "30 12", "min 10"},
			{"once", "4 .", "max 10"},
			{"start time", "50 60", "max 60"},
			{"temperature", "-30 -18", "max -20"},
			{"voltage", "5 5.5", "min 4 max 6"},
			{"weight", "7 8", ""},
			{"drift", "1 -2", "min 0"},
			{"errors", "0 3", "max 0"},
			{"lost", "5 0", "max 0"},
			{"noise", "10 45", "min 0 max 50"},
			{"fan in rpm", "900 700", "max 1000"},
			{"fan in %", "50 45", "max 100"},
			{"leak in ml", "0 1", "max 0"},
			{"leak in -", "2 3", "max 0"},
		}},
		line{machine: "pear", test: "test_a", results: "PP", values: []measured{
			{"boot time", "70 40", "max 60"},
			{"image size", "100 198", "max 200"},
			{"errors", "1 2", "max 0"},
		}},
		line{machine: "pear", test: "test_a", results: "PP", values: []measured{{"boot time", "90 45", "max 60"}}}, // measured once more
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(history(meadow,
		line{machine: "apple", test: "test_a", results: "P", values: []measured{{"boot time", "30", "max 60"}, {"errors", "7", "max 0"}}},
		line{machine: "apple", test: "b.py::test_a", results: "P", values: []measured{{"boot time", "15", "max 60"}, {"errors", "3", "max 0"}}},
	)...)

	for _, c := range []struct {
		project, machine string
		margins, zero    []string
	}{
		{orchard, "apple", []string{
			"battery 10 in orchard 2, left -0.25 -0.5",
			"boot time 75 in orchard 2, left 0.167 -0.25",
			"temperature -18 in orchard 2, left 0.5 -0.1",
			"start time 60 in orchard 2, left 0.167 0",
			"voltage 5.5 in orchard 2, left 0.167 0.0833",
			"noise 45 in orchard 2, left 0.8 0.1",
			"lifetime 12 in orchard 2, left 2 0.2",
			"image size 150 in orchard 2, left 0.5 0.25",
			"fan 700 in orchard 2, left 0.1 0.3",
			"fan 45 in orchard 2, left 0.5 0.55",
			"once 4 in orchard 1, left 0.6 -",
			"cold -10 in orchard 2, left 0.5 0.75",
		}, []string{
			"drift -2 in orchard 2, left - -",
			"errors 3 in orchard 2, left - -",
			"leak 3 in orchard 2, left - -",
			"leak 1 in orchard 2, left - -",
			"lost 0 in orchard 2, left - -",
			"noise 45 in orchard 2, left 0.8 0.1",
		}},
		{orchard, "pear",
			[]string{"image size 198 in orchard 2, left 0.5 0.01", "boot time 45 in orchard 2, left -0.5 0.25"},
			[]string{"errors 2 in orchard 2, left - -"}},
		{meadow, "apple",
			[]string{"boot time 30 in meadow 1, left 0.5", "boot time 15 in meadow 1, left 0.75"},
			[]string{"errors 7 in meadow 1, left -", "errors 3 in meadow 1, left -"}},
	} {
		got := s.insights(c.project, c.machine)
		same(t, "margins of "+c.project+" on "+c.machine, margins(got.Margins), c.margins)
		same(t, "limits of zero of "+c.project+" on "+c.machine, margins(got.Zero), c.zero)
	}
	zero := s.insights(orchard, "apple").Zero
	if len(zero) != 6 {
		t.Fatalf("limits of zero %+v, want 6", zero)
	}
	noise := zero[5]
	same(t, "whole value with two limits", noise.Value, measured{"noise", "", "min 0 max 50"}.value("45"))
	same(t, "test that measured it", []string{noise.Test, noise.File, noise.Name}, []string{"a.py::test_a", "a.py", "test_a"})
}

func TestWhatNoRunHeldFor30DaysIsInNoList(t *testing.T) {
	const day = 24 * time.Hour
	last := began.Add(100 * day)
	both := func(figures string) []measured {
		return []measured{{"boot time", figures, "max 100"}, {"errors", figures, "max 0"}}
	}
	runs := dated(history(orchard,
		line{machine: "apple", test: "test_kept", results: ".F.....", values: both(". 20")},
		line{machine: "apple", test: "test_gone", results: "F......", values: both("30")},
		line{machine: "apple", test: "test_skipped", results: "F..S..."},
		line{machine: "apple", test: "test_now", results: "...P..*", values: both(". . . 40 . . 90")},
		line{machine: "apple", test: "test_last", results: "...P...", values: both(". . . 60")},
		line{machine: "apple", test: "test_dots", results: "....D.."},
		line{machine: "pear", test: "test_gone", results: "....F..", values: both(". . . . 50")},
		line{machine: "pear", test: "test_there", results: "....F.."},
	), last.Add(-30*day-time.Minute), last.Add(-30*day), last.Add(-day), last, last.Add(40*day), last.Add(41*day), last.Add(42*day))
	runs[5].Builds = []boundary.Build{build(piece(6, "apple.image", "apple", boundary.PartStatePassed))}
	s := newShelf(t)
	s.hold(runs...)

	for _, c := range []struct {
		machine              string
		until                time.Time
		ranked, values, zero []string
	}{
		{"apple", last, []string{"test_kept 0/1 F", "test_skipped 0/1 FS", "test_last 1/1 P", "test_now 1/1 P"},
			[]string{"a.py::test_last boot time 60", "a.py::test_now boot time 40", "a.py::test_kept boot time 20"},
			[]string{"a.py::test_kept errors 20", "a.py::test_last errors 60", "a.py::test_now errors 40"}},
		{"pear", last.Add(40 * day), []string{"test_gone 0/1 F", "test_there 0/1 F"},
			[]string{"a.py::test_gone boot time 50"}, []string{"a.py::test_gone errors 50"}},
	} {
		got := s.insights(orchard, c.machine)
		values := func(list []boundary.Margin) (out []string) {
			for _, m := range list {
				out = append(out, fmt.Sprintf("%s %s %g", m.Test, m.Value.Name, m.Value.Value))
			}
			return out
		}
		same(t, "end of the 30 days on "+c.machine, int64(got.Until), c.until.UnixMilli())
		same(t, "ranking on "+c.machine, ranking(got), c.ranked)
		same(t, "margins on "+c.machine, values(got.Margins), c.values)
		same(t, "limits of zero on "+c.machine, values(got.Zero), c.zero)
	}
	if thinnest := s.insights(orchard, "apple").Margins; len(thinnest) == 0 || thinnest[0].At != last.UnixMilli() {
		t.Errorf("margins %+v, want the first as measured in the run at %d", thinnest, last.UnixMilli())
	}
}

func TestTheHistoryOfATest(t *testing.T) {
	s := newShelf(t)
	orchards := history(orchard,
		line{machine: "apple", test: "test_a", results: "PF.SEPPDU*", values: []measured{
			{"boot time", "50 55 . . 40", "max 60"},
			{"boot time", ". . . . . 40 40 . . 90", "max 80"}, // its limit changes
			{"errors", "0", "max 0"},
			{"fan in rpm", "900", "max 1000"},
			{"fan in -", ". 1", "max 3"},
		}},
		line{machine: "apple", test: "test_b", results: "FFF"},
		line{machine: "pear", test: "test_a", results: "FP", values: []measured{{"boot time", "70 30", "max 60"}}},
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(history(meadow, line{machine: "apple", test: "test_a", results: "F", values: []measured{{"boot time", "10", "max 60"}}})...)

	for _, c := range []struct {
		project, machine string
		results          []string
		// distances are those of each value to its limit, run by run.
		distances []string
	}{
		{orchard, "apple",
			[]string{"1 passed", "2 failed", "4 skipped", "5 error", "6 passed", "7 passed", "8 failed", "9 unfinished"},
			[]string{
				"boot time s 1:10 2:5 4:- 5:20 6:40 7:40 8:- 9:-", "errors s 1:0 2:- 4:- 5:- 6:- 7:- 8:- 9:-",
				"fan - 1:- 2:2 4:- 5:- 6:- 7:- 8:- 9:-", "fan rpm 1:100 2:- 4:- 5:- 6:- 7:- 8:- 9:-",
			}},
		{orchard, "pear", []string{"1 failed", "2 passed"}, []string{"boot time s 1:-10 2:30"}},
		{meadow, "apple", []string{"1 failed"}, []string{"boot time s 1:50"}},
	} {
		got := s.test(c.project, c.machine, "test_a")
		results, distances := []string{}, []string{}
		for _, r := range got.Results {
			results = append(results, r.Run+" "+string(r.Outcome))
		}
		for _, v := range got.Values {
			line := v.Name + " " + test.OrDash(v.Unit)
			for _, p := range v.Points {
				if p.Value == nil {
					line += " " + p.Run + ":-"
				} else {
					line += fmt.Sprintf(" %s:%g", p.Run, p.Value.Limits[0].Distance)
				}
			}
			distances = append(distances, line)
		}
		same(t, "results in "+c.project+" on "+c.machine, results, c.results)
		same(t, "distances in "+c.project+" on "+c.machine, distances, c.distances)
	}

	got := s.test(orchard, "apple", "test_a")
	if len(got.Results) < 2 || len(got.Values) == 0 || len(got.Values[0].Points) < 2 || got.Values[0].Points[1].Value == nil {
		t.Fatalf("history %+v, want a second result and a value measured in it", got)
	}
	failed, boot := got.Results[1], got.Values[0]
	second := began.Add(2 * time.Hour).UnixMilli()
	same(t, "a failure", []any{failed.Job, failed.At, failed.Ms, failed.Reason}, []any{"orchard", second, new(int64(5)), new("it fell")})
	same(t, "a measured value", []any{boot.Name, boot.Unit, boot.Points[1].Job, boot.Points[1].At, *boot.Points[1].Value},
		[]any{"boot time", new("s"), "orchard", second, measured{"boot time", "", "max 60"}.value("55")})
}

func TestAResultIsOfTheTestRunThatHeldIt(t *testing.T) {
	s := newShelf(t)
	s.hold(history(orchard,
		line{machine: "apple", test: "test_a", results: "PF"},
		line{machine: "pear", test: "test_a", results: "FP"},
		line{machine: "apple", test: "test_a", results: "FP"},
	)...)

	for machine, want := range map[string][]string{
		"apple": {"1 apple.0 passed", "1 apple.2 failed", "2 apple.0 failed", "2 apple.2 passed"},
		"pear":  {"1 pear.1 failed", "2 pear.1 passed"},
	} {
		got := []string{}
		for _, r := range s.test(orchard, machine, "test_a").Results {
			got = append(got, r.Run+" "+r.Part+" "+string(r.Outcome))
		}
		same(t, "results on "+machine, got, want)
	}
}

func TestInsightsWhereThereIsNothingToTell(t *testing.T) {
	s := newShelf(t)
	runs := history(orchard, line{machine: "pear", test: "test_a", results: "P"})
	runs[0].Builds = []boundary.Build{build(piece(1, "apple.image", "apple", boundary.PartStatePassed))}
	s.hold(runs...)

	none := s.insights(orchard, "apple")
	unmeasured := s.test(orchard, "pear", "test_a")

	// An empty list and none at all look alike when they are printed, but not in JSON.
	lists, err := json.Marshal([]any{none.Reliability, none.Margins, none.Zero, unmeasured.Values})
	if err != nil {
		t.Fatal(err)
	}
	same(t, "all lists", string(lists), "[[],[],[],[]]")
	same(t, "end of the 30 days", int64(none.Until), int64(0))
}

// latest lists the latest result of each set of tests, each as "<set> <state> in <job> <run> <part>, <passed> passed, <failed>
// failed"; nil where there is no list.
func (s *shelf) latest(project, machine string) []string {
	s.t.Helper()
	got, err := s.Latest(s.t.Context(), project, machine)
	if err != nil {
		s.t.Errorf("latest results of %s on %s: %v", project, machine, err)
	}
	var out []string
	if got != nil {
		out = []string{}
	}
	for _, r := range got {
		passed := "-"
		if r.Passed != nil {
			passed = fmt.Sprint(*r.Passed)
		}
		out = append(out, fmt.Sprintf("%s %s in %s %s %s, %s passed, %d failed", r.Label, r.State, r.Job, r.Run, r.Part, passed, r.Failed))
	}
	return out
}

func TestTheLatestResultOfEachSetOfTests(t *testing.T) {
	const grove = "https://git.example/group/grove.git"
	s := newShelf(t)
	orchards := history(orchard,
		line{machine: "apple", set: "soak", test: "test_a", results: "FP."},
		line{machine: "apple", set: "smoke", test: "test_a", results: "PF."},
		line{machine: "apple", set: "stopped later", test: "test_a", results: "PU."},
		line{machine: "apple", set: "only stopped", test: "test_a", results: "UU."},
		line{machine: "apple", set: "cut short", test: "test_a", results: "P.X"},
		line{machine: "pear", set: "soak", test: "test_a", results: "PE."},
		line{machine: "pear", set: "smoke", test: "test_a", results: "FP."},
		line{machine: "plum", set: "only stopped", test: "test_a", results: "U.."},
	)
	orchards[1].Job = "nightly"
	smoke := &orchards[1].Tests[1]
	for n, letter := range "PPPES" {
		more := resultOf(fmt.Sprintf("test_more_%d", n), letter)
		more.Order = n + 1
		smoke.Results = append(smoke.Results, more)
	}
	smoke.Total = new(len(smoke.Results))
	orchards[0].Tests = append(orchards[0].Tests, boundary.TestRun{Part: piece(1, "nothing told", "pear", boundary.PartStateFailed)})
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(history(meadow,
		line{machine: "apple", set: "soak", test: "test_a", results: "PPF"},
		line{machine: "apple", set: "smoke", test: "test_a", results: "FFP"},
		line{machine: "pear", set: "soak", test: "test_a", results: "P"},
	)...)
	s.hold(history(grove,
		line{machine: "apple", set: "soak", test: "test_a", results: "P*"},
		line{machine: "pear", set: "soak", test: "test_a", results: "FP"},
	)...)

	for _, c := range []struct {
		project, machine string
		want             []string
	}{
		{orchard, "apple", []string{
			"cut short failed in orchard 3 apple.4, - passed, 1 failed", "smoke failed in nightly 2 apple.1, 3 passed, 2 failed",
			"soak passed in nightly 2 apple.0, 1 passed, 0 failed", "stopped later passed in orchard 1 apple.2, 1 passed, 0 failed",
		}},
		{orchard, "pear", []string{
			"nothing told failed in orchard 1 nothing told, - passed, 0 failed", "smoke passed in nightly 2 pear.6, 1 passed, 0 failed",
			"soak failed in nightly 2 pear.5, 0 passed, 1 failed",
		}},
		{orchard, "plum", []string{}},
		{meadow, "apple", []string{"smoke passed in meadow 3 apple.1, 1 passed, 0 failed", "soak failed in meadow 3 apple.0, 0 passed, 1 failed"}},
		{meadow, "pear", []string{"soak passed in meadow 1 pear.2, 1 passed, 0 failed"}},
		{grove, "apple", []string{"soak passed in grove 1 apple.0, 1 passed, 0 failed"}},
		// The other kind of machine had its test run in the run that goes on.
		{grove, "pear", []string{"soak failed in grove 1 pear.1, 0 passed, 1 failed"}},
	} {
		same(t, "latest results of "+c.project+" on "+c.machine, s.latest(c.project, c.machine), c.want)
	}
}

func TestASetOfTestsThatIsNoLongerRunHasNoLatestResult(t *testing.T) {
	const day = 24 * time.Hour
	last := began.Add(100 * day)
	runs := dated(history(orchard,
		line{machine: "apple", set: "given up", test: "test_a", results: "P....."},
		line{machine: "apple", set: "just in time", test: "test_a", results: ".F...."},
		line{machine: "apple", set: "in time", test: "test_a", results: "..P..."},
		line{machine: "apple", set: "newest", test: "test_a", results: "...P.."},
		line{machine: "pear", set: "given up", test: "test_a", results: ".....F"},
	), last.Add(-30*day-time.Minute), last.Add(-30*day), last.Add(-30*day+time.Minute), last, last.Add(40*day), last.Add(41*day))
	for _, n := range []int{4, 5} {
		runs[n].Builds = []boundary.Build{build(piece(n+1, "apple.image", "apple", boundary.PartStatePassed))}
	}
	s := newShelf(t)
	s.hold(runs...)

	for machine, want := range map[string][]string{
		"apple": {
			"in time passed in orchard 3 apple.2, 1 passed, 0 failed", "just in time failed in orchard 2 apple.1, 0 passed, 1 failed",
			"newest passed in orchard 4 apple.3, 1 passed, 0 failed",
		},
		"pear": {"given up failed in orchard 6 pear.4, 0 passed, 1 failed"},
	} {
		same(t, "latest results on "+machine, s.latest(orchard, machine), want)
	}
}
