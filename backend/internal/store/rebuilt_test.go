package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// averages lists the software that was made again, each as "<software> <ms in an average run> ms, <runs> runs"; nil where that
// is not known.
func averages(of *boundary.MadeAgain) []string {
	if of.Software == nil {
		return nil
	}
	out := []string{}
	for _, m := range of.Software {
		out = append(out, fmt.Sprintf("%s %d ms, %d runs", m.Software, m.Ms, m.Runs))
	}
	return out
}

// rebuilt is the number of runs of a project that count for a kind of machine, and the software that they made again for it.
func (s *shelf) rebuilt(project, machine string) (runs int, software []string) {
	s.t.Helper()
	got, err := s.Rebuilt(s.t.Context(), project, machine)
	if err != nil {
		s.t.Fatalf("what %s made again for %s: %v", project, machine, err)
	}
	return got.Runs, averages(got)
}

func TestWhichSoftwareWasMadeAgain(t *testing.T) {
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", minutes: "1 1 1F 1 1*", again: map[string]string{
			"made once":               ". 5 . . .",
			"made often":              "5 5 . 5 .",
			"only packaged":           ". . . 1 .",
			"failed":                  ". . 5 . .",
			"in the run that goes on": ". . . . 5",
			"orchard-image":           "9 9 . 9 9",
			"bundle":                  "3 3 . . .",
		}},
		built{machine: "pear", minutes: ". 1 . 1 .", again: map[string]string{"stopped": ". . . 5 .", "made for both": ". 5 . . ."}},
		built{machine: "apple", minutes: ". 1 . . .", again: map[string]string{"made for both": ". 5 . . ."}},
		// Only this build names what the others make too, and its image holds software that none of them made.
		built{machine: "pear", products: "orchard-image bundle", minutes: ". . 1 . .", contents: map[string]string{"orchard-image": ". . never@never-1 . ."}},
	)
	orchards[3].Builds[1].State = boundary.PartStateStopped
	s.hold(orchards...)
	s.hold(bakes(meadow, built{machine: "apple", products: "meadow-image", minutes: "1", again: map[string]string{
		"made often": "5", "made by the meadow": "5", "bundle": "5", "meadow-image": "5",
	}})...)

	for _, c := range []struct {
		project, machine string
		want             []string
	}{
		{orchard, "apple", []string{"failed", "made for both", "made often", "made once", "only packaged"}},
		{orchard, "pear", []string{"made for both", "stopped"}},
		{meadow, "apple", []string{"bundle", "made by the meadow", "made often"}},
	} {
		got, err := s.Rebuilt(t.Context(), c.project, c.machine)
		if err != nil {
			t.Errorf("what %s made again for %s: %v", c.project, c.machine, err)
			continue
		}
		var names []string
		for _, m := range got.Software {
			names = append(names, m.Software)
		}
		slices.Sort(names)
		same(t, "software that "+c.project+" made again for "+c.machine, names, c.want)
	}
}

func TestARunCountsHalfForEvery7DaysSinceIt(t *testing.T) {
	const day = 24 * time.Hour
	for name, c := range map[string]struct {
		// days is when each run began; one without a build only tests.
		days    []float64
		minutes string
		again   map[string]string
		runs    int
		want    []string
	}{
		"7 days apart": {
			[]float64{0, 7, 14}, "1 1 1", // they weigh 1/4, 1/2 and 1, which is 7/4
			map[string]string{"first": "7 . .", "last": ". . 7", "all": "7 7 7"}, 3,
			[]string{"all 7000 ms, 3 runs", "last 4000 ms, 1 runs", "first 1000 ms, 1 runs"},
		},
		"closer together": {
			[]float64{0, 3.5}, "1 1", // they weigh 0.7071 and 1, which is 1.7071
			map[string]string{"first": "10 .", "last": ". 10", "all": "10 10"}, 2,
			[]string{"all 10000 ms, 2 runs", "last 5858 ms, 1 runs", "first 4142 ms, 1 runs"},
		},
		"further apart": {
			[]float64{0, 14}, "1 1", // they weigh 1/4 and 1, which is 5/4
			map[string]string{"first": "5 .", "last": ". 5", "all": "5 5"}, 2,
			[]string{"all 5000 ms, 2 runs", "last 4000 ms, 1 runs", "first 1000 ms, 1 runs"},
		},
		"the first 25 years before the others": {
			[]float64{-25 * 365, 0, 7}, "1 1 1", // they weigh nothing, 1/2 and 1, which is 3/2
			map[string]string{"first": "3 . .", "last": ". . 3", "all": "3 3 3"}, 3,
			[]string{"all 3000 ms, 3 runs", "last 2000 ms, 1 runs", "first 0 ms, 1 runs"},
		},
		"with runs that only test between and after them": {
			[]float64{0, 3, 7, 14, 40}, "1 . 1 1 .", // as those 7 days apart
			map[string]string{"first": "7 . . . .", "last": ". . . 7 .", "all": "7 . 7 7 ."}, 3,
			[]string{"all 7000 ms, 3 runs", "last 4000 ms, 1 runs", "first 1000 ms, 1 runs"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var at []time.Time
			for _, days := range c.days {
				at = append(at, began.Add(time.Duration(days*float64(day))))
			}
			orchards := bakes(orchard, built{machine: "apple", minutes: c.minutes, again: c.again})
			for n := range orchards {
				if len(orchards[n].Builds) == 0 {
					orchards[n].Tests = []boundary.TestRun{{Part: piece(n+1, "apple.check", "apple", boundary.PartStatePassed)}}
				}
			}
			s := newShelf(t)
			s.hold(dated(orchards, at...)...)

			runs, software := s.rebuilt(orchard, "apple")

			same(t, "runs that count", runs, c.runs)
			same(t, "software made again", software, c.want)
		})
	}
}

// atOnce gives each of some runs the same start, so that all weigh the same.
func atOnce(runs []Run) []Run {
	return dated(runs, slices.Repeat([]time.Time{began}, len(runs))...)
}

func TestARunWithAGapDoesNotCount(t *testing.T) {
	const grove = "https://git.example/group/grove.git"
	s := newShelf(t)
	s.hold(atOnce(bakes(meadow,
		built{machine: "apple", minutes: "1 1", silent: "1 2"},
		built{machine: "pear", minutes: "1 .", again: map[string]string{"lib": "5 ."}},
	))...)
	orchards := bakes(orchard,
		built{machine: "apple", minutes: "1 1 1 1 1F 1", again: map[string]string{"lib": "12 12 99 ? . 12", "timed beside one that is not": ". . . 99 . ."}},
		built{machine: "apple", minutes: ". . 1 . . 1", again: map[string]string{"only beside the gap": ". . 99 . . ."}, silent: "6"},
		built{machine: "apple", minutes: ". . 1 . . .", silent: "3"},
	)
	orchards[5].Builds[1].Part = piece(6, "apple.1", "apple", boundary.PartStateNotrun)
	s.hold(atOnce(orchards)...)
	s.hold(history(grove, line{machine: "apple", test: "test_a", results: "PP"})...)

	for _, c := range []struct {
		name, project, machine string
		runs                   int
		want                   []string
	}{
		{"every run has a build that did not report", meadow, "apple", 0, nil},
		{"only a build for another kind of machine did not report", meadow, "pear", 1, []string{"lib 5000 ms, 1 runs"}},
		{"the 1st, 2nd and 6th run made it, the 5th failed before its first step, and the other two have a gap", orchard, "apple", 4, []string{"lib 9000 ms, 3 runs"}},
		{"all runs only tested", grove, "apple", 0, []string{}},
	} {
		runs, software := s.rebuilt(c.project, c.machine)
		same(t, "runs that count where "+c.name, runs, c.runs)
		same(t, "software made again where "+c.name, software, c.want)
	}
}

func TestTheTimeInAnAverageRun(t *testing.T) {
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", minutes: "1 1 1 1 1 1 .", again: map[string]string{
			"long, once":      "60 . . . . . .",
			"short, often":    "15 15 15 15 15 . .",
			"for both boards": ". 24 . . . . .",
			"in every other":  "6 . 6 . 6 . .",
			"equal":           ". . 18 . . . .",
			"in both":         ". . . 12 . . .",
		}},
		built{machine: "pear", minutes: ". 1 . 1 . . .", again: map[string]string{"for both boards": ". 12 . . . . ."}},
	)
	orchards[6].Tests = []boundary.TestRun{{Part: piece(7, "apple.check", "apple", boundary.PartStatePassed)}}
	s.hold(atOnce(orchards)...)
	s.hold(atOnce(bakes(meadow, built{machine: "apple", minutes: "1 1", again: map[string]string{"in both": "7 8"}}))...)

	for _, c := range []struct {
		project, machine string
		runs             int
		want             []string
	}{
		{orchard, "apple", 6, []string{
			"short, often 12500 ms, 5 runs", "long, once 10000 ms, 1 runs", "for both boards 4000 ms, 1 runs", "equal 3000 ms, 1 runs",
			"in every other 3000 ms, 3 runs", "in both 2000 ms, 1 runs",
		}},
		{orchard, "pear", 2, []string{"for both boards 6000 ms, 1 runs"}},
		{meadow, "apple", 2, []string{"in both 7500 ms, 2 runs"}},
	} {
		runs, software := s.rebuilt(c.project, c.machine)
		same(t, "runs of "+c.project+" that count for "+c.machine, runs, c.runs)
		same(t, "software that "+c.project+" made again for "+c.machine, software, c.want)
	}
}
