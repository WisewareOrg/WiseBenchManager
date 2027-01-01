package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// placedPlan is mock.BakePlan with the label of the machines that each part needs.
const placedPlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"big"},{"id":"check","kind":"test","runs_on":"rig"}]}]}`

func orDash(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}

// cause says what a holder is: its kind, the parts or machines, and Jenkins' words in quotes.
func cause(h *boundary.Holder) string {
	if h == nil {
		return "nothing"
	}
	out := append([]string{string(h.Kind)}, h.Parts...)
	for _, m := range h.Machines {
		if m.Offline {
			out = append(out, m.Name+" offline")
			continue
		}
		out = append(out, m.Name+" used by "+orDash(m.Job)+" "+orDash(m.Run)+" "+orDash(m.Part))
	}
	if h.Text != "" {
		out = append(out, `"`+h.Text+`"`)
	}
	return strings.Join(out, ", ")
}

// assertWaited ends the test unless the causes of some waits are the ones given, so that it can go on with their times.
func assertWaited(t *testing.T, what string, waits []boundary.Wait, want ...string) {
	t.Helper()
	if got := causes(waits); !slices.Equal(got, want) {
		t.Fatalf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func causes(waits []boundary.Wait) []string {
	var out []string
	for _, w := range waits {
		out = append(out, cause(&w.Holder))
	}
	return out
}

// only is the run with one build and one test run that a job has on a screen.
func only(s *screen, job string) (boundary.Build, boundary.TestRun) {
	s.t.Helper()
	for _, r := range shown[boundary.Now](s, "now").Runs {
		if r.Job == job && len(r.Builds) == 1 && len(r.Tests) == 1 {
			return r.Builds[0], r.Tests[0]
		}
	}
	s.t.Fatalf("no run of %s with a build and a test run goes on: %s", job, s.raw("now"))
	return boundary.Build{}, boundary.TestRun{}
}

// seenSoon fails the test unless something was seen in the 10 s after it happened.
func seenSoon(t *testing.T, what string, at int64, happened time.Time) {
	t.Helper()
	if late := at - happened.UnixMilli(); late < 0 || late > 10_000 {
		t.Errorf("%s is %d ms after it happened, want at most 10000", what, late)
	}
}

func TestWhatWasWaitedForIsShownAndCanBeLookedUp(t *testing.T) {
	inHouse(t, func(h *house) {
		const words = "Waiting for next available executor on ‘big’"
		bigbox, rig := h.mock.Machine("bigbox", "big"), h.mock.Machine("rig1", "rig")
		pear := h.bakes("pear", meadow)
		bigbox.Use(pear.run)
		h.start()
		h.wait()

		run := h.mock.Run("apple", orchard)
		began := time.Now().UnixMilli()
		c := run.Console
		c.Plan(placedPlan)
		lane := c.Branch("apple")
		compile := c.Stage(lane, "compile (apple)", "")
		run.Queue(compile, words)
		s := h.watch("now")
		h.wait()

		const busy = `machine, bigbox used by pear 1 apple.compile, "` + words + `"`
		build, check := only(s, "apple")
		same(t, "what holds the build", cause(build.Holder), busy)
		same(t, "what holds the test run", cause(check.Holder), "part, apple.compile")

		// The machine is given up by the other run, and goes off.
		pear.run.Console.Abort(pear.baker)
		pear.run.Console.End(pear.compile)
		bigbox.Free()
		bigbox.Offline("Unplugged")
		changed := time.Now()
		h.wait()

		const off = `machine, bigbox offline, "` + words + `"`
		build, _ = only(s, "apple")
		same(t, "what holds the build after the change", cause(build.Holder), off)
		assertWaited(h.t, "what the build has waited for so far", build.Waits, busy, off)
		second := build.Waits[1].From
		seenSoon(t, "the second wait", second, changed)

		s.leave()
		h.stop()
		time.Sleep(time.Minute)
		h.start()
		s = h.watch("now", "run:apple/1")
		h.wait()

		build, _ = only(s, "apple")
		assertWaited(h.t, "what the build has waited for after a restart", build.Waits, busy, off)

		// The build gets its machine and ends while the other run uses the one of the tests.
		bigbox.Online()
		bigbox.Use(run)
		c.On(compile, "bigbox")
		rig.Use(pear.run)
		c.Step(compile, mock.Bitbake(true)...)
		c.End(compile)
		built := time.Now()
		h.wait()

		build, check = only(s, "apple")
		same(t, "what holds the build that has ended", cause(build.Holder), "nothing")
		same(t, "times of its waits", waitTimes(build.Waits), []int64{began, second, second, int64(build.StartedAt)})
		const tested = "machine, rig1 used by pear 1 -"
		assertWaited(h.t, "what the test run has waited for", check.Waits, "part, apple.compile", tested)
		same(t, "start of its first wait", check.Waits[0].From, began)
		seenSoon(t, "its second wait", check.Waits[1].From, built)

		rig.Use(run)
		stage := c.Stage(lane, "check (apple)", "rig1")
		c.Fail(c.Step(stage, "+ pytest -v checks", "===== test session starts =====", "collected 1 item",
			"checks/test_a.py::test_bad FAILED [100%]", "===== 1 failed in 1.00s ====="), 1)
		c.End(stage)
		h.wait()
		last := shown[boundary.Run](s, "run:apple/1")
		run.End("FAILURE")
		h.wait()
		h.wait()

		found := asks[boundary.Run](h, runAt("apple", "1"))
		same(t, "state of the run", found.State, boundary.PartStateFailed)
		same(t, "its build, against what the screen showed last", found.Builds, last.Builds)
		same(t, "its test run, against what the screen showed last", found.Tests, last.Tests)
		same(t, "its commit, against what the screen showed last", found.Commit, last.Commit)
		same(t, "end of the last wait of the test run", int64(found.Tests[0].Waits[1].Until), int64(found.Tests[0].StartedAt))
	})
}

// waitTimes are the starts and the ends of some waits, in turn.
func waitTimes(waits []boundary.Wait) []int64 {
	var out []int64
	for _, w := range waits {
		out = append(out, w.From, int64(w.Until))
	}
	return out
}

func TestABuildThatIsStoppedPartOfTheWayIsFoundAsItWas(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		pear := h.bakes("pear", orchard)
		s := h.watch("run:pear/1")
		h.wait()
		last := shown[boundary.Run](s, "run:pear/1")

		pear.run.Console.Abort(pear.baker)
		pear.run.End("ABORTED")
		stopped := time.Now()
		h.wait()

		found := asks[boundary.Run](h, runAt("pear", "1"))
		same(t, "its parts", described(found), []string{"pear 1: apple.compile stopped, 1 of 5", "pear 1: apple.check notrun"})
		was, is := last.Builds[0], found.Builds[0]
		same(t, "start and waits of its build", []any{is.StartedAt, is.Waits}, []any{was.StartedAt, was.Waits})
		assertWaited(h.t, "what its test run waited for", found.Tests[0].Waits, "part, apple.compile")
		same(t, "start of that wait", found.Tests[0].Waits[0].From, last.StartedAt)
		seenSoon(t, "the end of that wait", int64(found.Tests[0].Waits[0].Until), stopped)
		same(t, "the steps of its build", h.did("pear", "1", "apple.compile"), "kernel compile passed, lib compile stopped; no load")
		steps := asks[boundary.BuildDetail](h, buildAt("pear", "1", "apple.compile")).Steps
		if len(steps) == 0 {
			h.t.Fatal("its build has no steps")
		}
		cut := steps[len(steps)-1]
		same(t, "when the step that was on ended", int64(cut.Start)+cut.Ms, int64(is.EndedAt))
	})
}

func TestWhetherAWaitWasSeen(t *testing.T) {
	for name, c := range map[string]struct {
		late time.Duration
		// seen says that the build is known to have waited for nothing, and whole that the test run is known from the start.
		seen, whole bool
	}{
		"the run is first seen 10 s after its start": {10 * time.Second, true, true},
		"the run is first seen 11 s after its start": {11 * time.Second, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				began := time.Now()
				h.bakes("pear", orchard)
				time.Sleep(c.late)
				h.start()
				h.wait()

				run := asks[boundary.Run](h, runAt("pear", "1"))

				same(t, "the build is known to have waited for nothing", run.Builds[0].Waits != nil, c.seen)
				same(t, "what the build waited for", causes(run.Builds[0].Waits), []string(nil))
				assertWaited(h.t, "what the test run waits for", run.Tests[0].Waits, "part, apple.compile")
				from := began
				if !c.whole {
					from = began.Add(c.late)
				}
				same(t, "since when", run.Tests[0].Waits[0].From, from.UnixMilli())
			})
		})
	}
}

func TestARunThatNobodyWatchedIsNotSaidToHaveWaitedForNothing(t *testing.T) {
	inHouse(t, func(h *house) {
		run := h.mock.Run("apple", orchard)
		c := run.Console
		c.Plan(placedPlan)
		lane := c.Branch("apple")
		compile := c.Stage(lane, "compile (apple)", "")
		time.Sleep(time.Hour)
		c.On(compile, "bigbox")
		c.Step(compile, mock.Bitbake(true)...)
		run.End("SUCCESS")

		h.start()
		h.wait()

		found := asks[boundary.Run](h, runAt("apple", "1"))
		if found.Builds[0].Waits != nil || found.Tests[0].Waits != nil {
			t.Errorf("waits %v and %v, want that they are not known", found.Builds[0].Waits, found.Tests[0].Waits)
		}
	})
}

func TestWhichChangeIsANewCause(t *testing.T) {
	const quietly = "In the quiet period. Expires in "
	for name, c := range map[string]struct {
		plan  string
		words []string
		want  []string
	}{
		"other words of Jenkins":                  {mock.BakePlan, []string{"one", "other"}, []string{`jenkins, "one"`, `jenkins, "other"`}},
		"words that come":                         {mock.BakePlan, []string{"", "one"}, []string{`jenkins, "one"`}},
		"words that go":                           {mock.BakePlan, []string{"one", ""}, []string{`jenkins, "one"`}},
		"a countdown":                             {mock.BakePlan, []string{quietly + "9 sec", quietly + "1 sec"}, []string{`jenkins, "` + quietly + `1 sec"`}},
		"a countdown that is over":                {mock.BakePlan, []string{quietly + "9 sec", "one"}, []string{`jenkins, "` + quietly + `9 sec"`, `jenkins, "one"`}},
		"names that differ by a number":           {mock.BakePlan, []string{"rig1 is off", "rig2 is off"}, []string{`jenkins, "rig1 is off"`, `jenkins, "rig2 is off"`}},
		"other words, held by the same machine":   {placedPlan, []string{"one", "other"}, []string{`machine, bigbox offline, "other"`}},
		"words that go, held by the same machine": {placedPlan, []string{"one", ""}, []string{`machine, bigbox offline, "one"`}},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.mock.Machine("bigbox", "big").Offline("Unplugged")
				h.start()
				run := h.mock.Run("apple", orchard)
				run.Console.Plan(c.plan)
				compile := run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
				for _, words := range c.words {
					run.Queue(compile, words)
					h.wait()
				}

				got := asks[boundary.Run](h, runAt("apple", "1")).Builds[0]

				same(t, "what the build has waited for", causes(got.Waits), c.want)
			})
		})
	}
}

// A pipeline can take a machine for a whole lane, before its first stage. Jenkins' queue then does not name the lane.
func TestALaneThatWaitsForItsMachineBeforeItsFirstStage(t *testing.T) {
	inHouse(t, func(h *house) {
		const off = "machine, bigbox offline"
		bigbox, rig := h.mock.Machine("bigbox", "big"), h.mock.Machine("rig1", "rig")
		bigbox.Offline("Unplugged")
		h.start()
		run := h.mock.Run("group/orchard", orchard)
		c := run.Console
		c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"big"}]},{"lane":"pear","steps":[{"id":"check","kind":"test","runs_on":"rig"}]}]}`)
		apple, pear := c.Branch("apple"), c.Branch("pear")
		run.Queue(apple, "All nodes of label ‘big’ are offline")
		s := h.watch("run:group/orchard/1")
		h.wait()

		both := shown[boundary.Run](s, "run:group/orchard/1")
		same(t, "what holds the build", cause(both.Builds[0].Holder), off)
		same(t, "what holds the test run of the other lane", cause(both.Tests[0].Holder), "jenkins")

		rig.Use(run)
		c.On(pear, "rig1")
		c.Step(c.Stage(pear, "check (pear)", ""), "+ pytest -v checks", "===== test session starts =====")
		h.wait()

		one := shown[boundary.Run](s, "run:group/orchard/1")
		same(t, "the other lane", []any{one.Tests[0].State, cause(one.Tests[0].Holder)}, []any{boundary.PartStateRunning, "nothing"})
		assertWaited(h.t, "what the build has waited for", one.Builds[0].Waits, off+`, "All nodes of label ‘big’ are offline"`)
	})
}

func TestAMachineInTheHandsOfARunThatCannotBeRead(t *testing.T) {
	inHouse(t, func(h *house) {
		h.mock.Fail("/jenkins/job/pear/1", mock.Refuses)
		h.mock.Machine("bigbox", "big").Use(h.mock.Run("pear", meadow))
		run := h.mock.Run("apple", orchard)
		run.Console.Plan(placedPlan)
		run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
		h.start()
		h.wait()

		build := asks[boundary.Run](h, runAt("apple", "1")).Builds[0]

		same(t, "what holds the build", cause(build.Holder), "machine, bigbox used by pear 1 -")
	})
}

func TestWhichPartUsesTheMachineIsANewCauseOnlyWhenBothAreKnown(t *testing.T) {
	const pear = "/jenkins/job/pear/1"
	for name, c := range map[string]struct {
		before, after func(h *house, pear *baking)
		want          []string
	}{
		"the part becomes known": {
			func(h *house, _ *baking) { h.mock.Fail(pear, mock.Refuses) }, func(h *house, _ *baking) { h.mock.Mend(pear) },
			[]string{"machine, bigbox used by pear 1 apple.compile"},
		},
		"the part has ended and its run keeps the machine": {
			func(*house, *baking) {}, func(_ *house, pear *baking) { pear.run.Console.End(pear.compile) },
			[]string{"machine, bigbox used by pear 1 apple.compile"},
		},
		"another part of that run uses it": {func(*house, *baking) {}, func(_ *house, pear *baking) {
			console := pear.run.Console
			pear.says(closes)
			console.Step(console.Stage(pear.lane, "check (apple)", "bigbox"), "+ pytest -v checks", "===== test session starts =====")
		}, []string{"machine, bigbox used by pear 1 apple.compile", "machine, bigbox used by pear 1 apple.check"}},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				user := h.bakes("pear", meadow)
				h.mock.Machine("bigbox", "big").Use(user.run)
				run := h.mock.Run("apple", orchard)
				run.Console.Plan(placedPlan)
				run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
				c.before(h, user)
				h.start()
				h.wait()

				c.after(h, user)
				h.wait()

				same(t, "what the build has waited for", causes(asks[boundary.Run](h, runAt("apple", "1")).Builds[0].Waits), c.want)
			})
		})
	}
}

func TestAWaitGoesOnAfterARestartWhileItsRunCannotBeRead(t *testing.T) {
	inHouse(t, func(h *house) {
		const apple, off = "/jenkins/job/apple/1", "machine, bigbox offline"
		h.mock.Machine("bigbox", "big").Offline("Unplugged")
		h.start()
		run := h.mock.Run("apple", orchard)
		began := time.Now().UnixMilli()
		run.Console.Plan(placedPlan)
		run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
		h.wait()

		h.stop()
		h.mock.Fail(apple, mock.Refuses)
		h.start()
		s := h.watch("now")
		h.wait()

		unread, _ := only(s, "apple")
		same(t, "what holds the build while its run cannot be read", cause(unread.Holder), off)

		h.mock.Mend(apple)
		h.wait()

		build, _ := only(s, "apple")
		same(t, "what holds the build once its run can be read", cause(build.Holder), off)
		assertWaited(h.t, "what the build has waited for", build.Waits, off)
		same(t, "times of that wait", waitTimes(build.Waits), []int64{began, 0})
	})
}

func TestRunsThatHaveNotStarted(t *testing.T) {
	inHouse(t, func(h *house) {
		h.ended("group/orchard", orchard, "SUCCESS")
		h.ended("pear", orchard, "SUCCESS")
		h.start()
		since := time.Now().UnixMilli()
		starts := h.mock.Queue("pear", "In the quiet period")
		h.mock.Queue("group", "Waiting to look for branches")
		h.mock.Queue("group/orchard", "Build #7 is already in progress")
		run := h.mock.Run("apple", orchard)
		run.Queue(run.Console.Stage(run.Console.Branch("apple"), "compile", ""), "Waiting for a machine")
		s := h.watch("now")
		h.wait()

		other := boundary.Queued{Job: "group/orchard", Why: "Build #7 is already in progress", Since: since}
		same(t, "runs that wait to start", shown[boundary.Now](s, "now").Queued, []boundary.Queued{{Job: "pear", Why: "In the quiet period", Since: since}, other})

		starts()
		h.wait()

		same(t, "once one has started", shown[boundary.Now](s, "now").Queued, []boundary.Queued{other})
	})
}

// Without its machines and its queue nobody can say what a part waits for.
func TestJenkinsIsLostWhenAnyOfItIs(t *testing.T) {
	for _, path := range []string{"/jenkins/api/json", "/jenkins/computer", "/jenkins/queue"} {
		t.Run(path, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.start()
				h.wait()
				s := h.watch("status")

				h.mock.Fail(path, mock.Refuses)
				h.wait()

				lost := shown[boundary.Status](s, "status").Jenkins
				if lost.Ok || lost.Error == nil {
					t.Errorf("the screen says %s", fmt.Sprintf("%+v", lost))
				}
			})
		})
	}
}
