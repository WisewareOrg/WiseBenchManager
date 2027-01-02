package live_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// only is the build and the test run of the run that a job has going on, which has one of each.
func (h *reader) only(job string) (boundary.Build, boundary.TestRun) {
	h.t.Helper()
	for _, r := range h.now().Runs {
		if r.Job == job && len(r.Builds) == 1 && len(r.Tests) == 1 {
			return r.Builds[0], r.Tests[0]
		}
	}
	h.t.Fatalf("no run of %s with a build and a test run goes on: %q", job, h.goingOn())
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
	onMockClock(t, func(t *testing.T, h *reader) {
		const words = "Waiting for next available executor on ‘big’"
		bigbox, rig := h.mock.Machine("bigbox", "big"), h.mock.Machine("rig1", "rig")
		pear := h.mock.Bakes("pear", meadow)
		bigbox.Use(pear.Run)
		h.start()
		h.wait()

		run := h.mock.Run("apple", orchard)
		began := time.Now().UnixMilli()
		c := run.Console
		c.Plan(mock.PlacedPlan)
		lane := c.Branch("apple")
		c.Checkout(lane, mock.Commit, mock.Message)
		compile := c.Stage(lane, "compile (apple)", "")
		run.Queue(compile, words)
		h.wait()

		const busy = `machine, bigbox used by pear 1 apple.compile, "` + words + `"`
		build, check := h.only("apple")
		same(t, "what holds the build", test.Cause(build.Holder), busy)
		same(t, "what holds the test run", test.Cause(check.Holder), "part, apple.compile")

		// The machine is given up by the other run, and goes off.
		pear.Console.Abort(pear.Baker)
		pear.Console.End(pear.Compile)
		bigbox.Free()
		bigbox.Offline("Unplugged")
		changed := time.Now()
		h.wait()

		const off = `machine, bigbox offline, "` + words + `"`
		build, _ = h.only("apple")
		same(t, "what holds the build after the change", test.Cause(build.Holder), off)
		test.AssertWaited(t, "what the build has waited for so far", build.Waits, busy, off)
		second := build.Waits[1].From
		seenSoon(t, "the second wait", second, changed)

		h.stop()
		time.Sleep(time.Minute)
		h.start()
		h.wait()

		build, _ = h.only("apple")
		test.AssertWaited(t, "what the build has waited for after a restart", build.Waits, busy, off)

		// The build gets its machine and ends while the other run uses the one of the tests.
		bigbox.Online()
		bigbox.Use(run)
		c.On(compile, "bigbox")
		rig.Use(pear.Run)
		c.Step(compile, mock.Bitbake(true)...)
		c.End(compile)
		built := time.Now()
		h.wait()

		build, check = h.only("apple")
		same(t, "what holds the build that has ended", test.Cause(build.Holder), "nothing")
		same(t, "times of its waits", test.WaitTimes(build.Waits), []int64{began, second, second, int64(build.StartedAt)})
		const tested = "machine, rig1 used by pear 1 -"
		test.AssertWaited(t, "what the test run has waited for", check.Waits, "part, apple.compile", tested)
		same(t, "start of its first wait", check.Waits[0].From, began)
		seenSoon(t, "its second wait", check.Waits[1].From, built)

		rig.Use(run)
		stage := c.Stage(lane, "check (apple)", "rig1")
		c.Fail(c.Step(stage, "+ pytest -v checks", "===== test session starts =====", "collecting ... collected 1 item",
			"checks/test_a.py::test_bad FAILED [100%]", "===== 1 failed in 1.00s ====="), 1)
		c.End(stage)
		h.wait()
		last := h.unfinished("apple", "1")
		run.End("FAILURE")
		h.wait()
		h.wait()

		found := h.finished("apple", "1")
		same(t, "state of the run", found.State, boundary.PartStateFailed)
		same(t, "its build, against what was held of it last", found.Builds, last.Builds)
		same(t, "its test run, against what was held of it last", found.Tests, last.Tests)
		same(t, "its commit", found.Commit, &boundary.Commit{ID: mock.Commit, Message: new(mock.Message)})
		same(t, "end of the last wait of the test run", int64(found.Tests[0].Waits[1].Until), int64(found.Tests[0].StartedAt))
	})
}

func TestABuildThatIsStoppedPartOfTheWayIsFoundAsItWas(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.start()
		pear := h.mock.Bakes("pear", orchard)
		pear.Console.Checkout(pear.Lane, mock.Commit, mock.Message)
		h.wait()
		last := h.unfinished("pear", "1")

		pear.Console.Abort(pear.Baker)
		pear.End("ABORTED")
		stopped := time.Now()
		h.wait()

		found := h.finished("pear", "1")
		same(t, "its parts", test.Described(found), []string{"pear 1: apple.compile stopped, 1 of 5", "pear 1: apple.check notrun"})
		same(t, "its commit", found.Commit, &boundary.Commit{ID: mock.Commit, Message: new(mock.Message)})
		was, is := last.Builds[0], found.Builds[0]
		same(t, "start and waits of its build", []any{is.StartedAt, is.Waits}, []any{was.StartedAt, was.Waits})
		test.AssertWaited(t, "what its test run waited for", found.Tests[0].Waits, "part, apple.compile")
		same(t, "start of that wait", found.Tests[0].Waits[0].From, last.StartedAt)
		seenSoon(t, "the end of that wait", int64(found.Tests[0].Waits[0].Until), stopped)
		same(t, "the steps of its build", test.Did(h.built("pear", "1", "apple.compile")), "kernel compile passed, lib compile stopped; no load")
		steps := h.built("pear", "1", "apple.compile").Steps
		if len(steps) == 0 {
			t.Fatal("its build has no steps")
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
			onMockClock(t, func(t *testing.T, h *reader) {
				began := time.Now()
				h.mock.Bakes("pear", orchard)
				time.Sleep(c.late)
				h.start()
				h.wait()

				run := h.unfinished("pear", "1")

				same(t, "the build is known to have waited for nothing", run.Builds[0].Waits != nil, c.seen)
				same(t, "what the build waited for", test.Causes(run.Builds[0].Waits), []string(nil))
				test.AssertWaited(t, "what the test run waits for", run.Tests[0].Waits, "part, apple.compile")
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
	onMockClock(t, func(t *testing.T, h *reader) {
		run := h.mock.Run("apple", orchard)
		c := run.Console
		c.Plan(mock.PlacedPlan)
		lane := c.Branch("apple")
		compile := c.Stage(lane, "compile (apple)", "")
		time.Sleep(time.Hour)
		c.On(compile, "bigbox")
		c.Step(compile, mock.Bitbake(true)...)
		run.End("SUCCESS")

		h.start()
		h.wait()

		found := h.finished("apple", "1")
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
		"other words, held by the same machine":   {mock.PlacedPlan, []string{"one", "other"}, []string{`machine, bigbox offline, "other"`}},
		"words that go, held by the same machine": {mock.PlacedPlan, []string{"one", ""}, []string{`machine, bigbox offline, "one"`}},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Machine("bigbox", "big").Offline("Unplugged")
				h.start()
				run := h.mock.Run("apple", orchard)
				run.Console.Plan(c.plan)
				compile := run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
				for _, words := range c.words {
					run.Queue(compile, words)
					h.wait()
				}

				got := h.unfinished("apple", "1").Builds[0]

				same(t, "what the build has waited for", test.Causes(got.Waits), c.want)
			})
		})
	}
}

// A pipeline can take a machine for a whole lane, before its first stage. Jenkins' queue then does not name the lane.
func TestALaneThatWaitsForItsMachineBeforeItsFirstStage(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		const off = "machine, bigbox offline"
		bigbox, rig := h.mock.Machine("bigbox", "big"), h.mock.Machine("rig1", "rig")
		bigbox.Offline("Unplugged")
		h.start()
		run := h.mock.Run("group/orchard", orchard)
		c := run.Console
		c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"big"}]},{"lane":"pear","steps":[{"id":"check","kind":"test","runs_on":"rig"}]}]}`)
		apple, pear := c.Branch("apple"), c.Branch("pear")
		run.Queue(apple, "All nodes of label ‘big’ are offline")
		h.wait()

		both := h.unfinished("group/orchard", "1")
		same(t, "what holds the build", test.Cause(both.Builds[0].Holder), off)
		same(t, "what holds the test run of the other lane", test.Cause(both.Tests[0].Holder), "jenkins")

		rig.Use(run)
		c.On(pear, "rig1")
		c.Step(c.Stage(pear, "check (pear)", ""), "+ pytest -v checks", "===== test session starts =====")
		h.wait()

		one := h.unfinished("group/orchard", "1")
		same(t, "the other lane", []any{one.Tests[0].State, test.Cause(one.Tests[0].Holder)}, []any{boundary.PartStateRunning, "nothing"})
		test.AssertWaited(t, "what the build has waited for", one.Builds[0].Waits, off+`, "All nodes of label ‘big’ are offline"`)
	})
}

func TestAMachineInTheHandsOfARunThatCannotBeRead(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.mock.Fail("/jenkins/job/pear/1", mock.Refuses)
		h.mock.Machine("bigbox", "big").Use(h.mock.Run("pear", meadow))
		run := h.mock.Run("apple", orchard)
		run.Console.Plan(mock.PlacedPlan)
		run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
		h.start()
		h.wait()

		build := h.unfinished("apple", "1").Builds[0]

		same(t, "what holds the build", test.Cause(build.Holder), "machine, bigbox used by pear 1 -")
	})
}

func TestWhichPartUsesTheMachineIsANewCauseOnlyWhenBothAreKnown(t *testing.T) {
	const pear = "/jenkins/job/pear/1"
	for name, c := range map[string]struct {
		before, after func(h *reader, pear *mock.Baking)
		want          []string
	}{
		"the part becomes known": {
			func(h *reader, _ *mock.Baking) { h.mock.Fail(pear, mock.Refuses) }, func(h *reader, _ *mock.Baking) { h.mock.Mend(pear) },
			[]string{"machine, bigbox used by pear 1 apple.compile"},
		},
		"the part has ended and its run keeps the machine": {
			func(*reader, *mock.Baking) {}, func(_ *reader, pear *mock.Baking) { pear.Console.End(pear.Compile) },
			[]string{"machine, bigbox used by pear 1 apple.compile"},
		},
		"another part of that run uses it": {func(*reader, *mock.Baking) {}, func(_ *reader, pear *mock.Baking) {
			console := pear.Console
			pear.Says(mock.Closes)
			console.Step(console.Stage(pear.Lane, "check (apple)", "bigbox"), "+ pytest -v checks", "===== test session starts =====")
		}, []string{"machine, bigbox used by pear 1 apple.compile", "machine, bigbox used by pear 1 apple.check"}},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				user := h.mock.Bakes("pear", meadow)
				h.mock.Machine("bigbox", "big").Use(user.Run)
				run := h.mock.Run("apple", orchard)
				run.Console.Plan(mock.PlacedPlan)
				run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
				c.before(h, user)
				h.start()
				h.wait()

				c.after(h, user)
				h.wait()

				same(t, "what the build has waited for", test.Causes(h.unfinished("apple", "1").Builds[0].Waits), c.want)
			})
		})
	}
}

func TestAWaitGoesOnAfterARestartWhileItsRunCannotBeRead(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		const apple, off = "/jenkins/job/apple/1", "machine, bigbox offline"
		h.mock.Machine("bigbox", "big").Offline("Unplugged")
		h.start()
		run := h.mock.Run("apple", orchard)
		began := time.Now().UnixMilli()
		run.Console.Plan(mock.PlacedPlan)
		run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "")
		h.wait()

		h.stop()
		h.mock.Fail(apple, mock.Refuses)
		h.start()
		h.wait()

		unread, _ := h.only("apple")
		same(t, "what holds the build while its run cannot be read", test.Cause(unread.Holder), off)

		h.mock.Mend(apple)
		h.wait()

		build, _ := h.only("apple")
		same(t, "what holds the build once its run can be read", test.Cause(build.Holder), off)
		test.AssertWaited(t, "what the build has waited for", build.Waits, off)
		same(t, "times of that wait", test.WaitTimes(build.Waits), []int64{began, 0})
	})
}

func TestRunsThatHaveNotStarted(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.mock.Ended("group/orchard", orchard, "SUCCESS")
		h.mock.Ended("pear", orchard, "SUCCESS")
		h.start()
		at := time.Now()
		pear := boundary.Queued{Job: "pear", Why: "In the quiet period", Since: at.Add(10 * time.Second).UnixMilli()}
		other := boundary.Queued{Job: "group/orchard", Why: "Build #7 is already in progress", Since: at.Add(20 * time.Second).UnixMilli()}
		changed := pear
		changed.Why = "Waiting for a machine"
		var starts func()
		for _, moment := range []struct {
			name    string
			happens func()
			want    []boundary.Queued
		}{
			{"at first", func() {}, []boundary.Queued{}},
			{"once one waits, beside what is no run", func() {
				starts = h.mock.Queue(pear.Job, pear.Why)
				h.mock.Queue("group", "Waiting to look for branches")
				run := h.mock.Run("apple", orchard)
				run.Queue(run.Console.Stage(run.Console.Branch("apple"), "compile", ""), "Waiting for a machine")
			}, []boundary.Queued{pear}},
			{"once two wait", func() { h.mock.Queue(other.Job, other.Why) }, []boundary.Queued{pear, other}},
			{"once one waits for something else", func() { h.mock.Queue(pear.Job, changed.Why) }, []boundary.Queued{changed, other}},
			{"once one has started", func() { starts() }, []boundary.Queued{other}},
		} {
			moment.happens()
			h.wait()

			same(t, "runs that wait to start "+moment.name, h.now().Queued, moment.want)
		}
	})
}

func TestAStoredWaitAndAStorageThatGoesBeforeItIsRead(t *testing.T) {
	const first, second, third = "machine, bigbox used by pear 1 apple.compile", "machine, bigbox offline", "machine, bigbox used by plum 1 -"
	taken := func(h *reader, bigbox *mock.Machine) {
		h.mock.Fail("/jenkins/job/plum/1", mock.Refuses)
		bigbox.Online()
		bigbox.Use(h.mock.Run("plum", meadow))
	}
	for name, c := range map[string]struct {
		// before is what happens to the machine before the run is seen again, and after what happens then.
		before, after func(h *reader, bigbox *mock.Machine, starts func())
		want          []string
	}{
		"the wait is over after the run is seen again": {
			func(*reader, *mock.Machine, func()) {}, func(_ *reader, _ *mock.Machine, starts func()) { starts() }, []string{first, second},
		},
		"the wait is over before the run is seen again": {
			func(_ *reader, _ *mock.Machine, starts func()) { starts() }, func(*reader, *mock.Machine, func()) {}, []string{first, second},
		},
		"something else holds the build when the run is seen again": {
			func(h *reader, bigbox *mock.Machine, _ func()) { taken(h, bigbox) }, func(_ *reader, _ *mock.Machine, starts func()) { starts() },
			[]string{first, second, third},
		},
		"something else holds the build once the run is seen again": {
			func(*reader, *mock.Machine, func()) {}, func(h *reader, bigbox *mock.Machine, starts func()) {
				taken(h, bigbox)
				h.wait()
				starts()
			}, []string{first, second, third},
		},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				bigbox := h.mock.Machine("bigbox", "big")
				bigbox.Use(h.mock.Bakes("pear", meadow).Run)
				run := h.mock.Run("apple", orchard)
				console := run.Console
				console.Plan(mock.PlacedPlan)
				compile := console.Stage(console.Branch("apple"), "compile (apple)", "")
				h.start()
				h.wait()
				bigbox.Free()
				bigbox.Offline("Unplugged")
				h.wait()
				stored := h.unfinished("apple", "1").Builds[0].Waits
				test.AssertWaited(t, "what the build waited for before the stop", stored, first, second)
				h.stop()
				time.Sleep(time.Minute)

				// While Jenkins hangs, Souschef asks the storage for nothing, so it is gone before anything is read.
				h.mock.Fail("/jenkins", mock.Hangs)
				h.start()
				back := test.Gone(t, h.database)
				starts := func() {
					bigbox.Online()
					bigbox.Use(run)
					console.On(compile, "bigbox")
					console.Step(compile, mock.Bitbake(true)...)
				}
				c.before(h, bigbox, starts)
				h.mock.Mend("/jenkins")
				h.wait()
				c.after(h, bigbox, starts)
				h.wait()
				back()
				run.End("SUCCESS")
				h.wait()

				build := h.finished("apple", "1").Builds[0]
				test.AssertWaited(t, "what the build has waited for", build.Waits, c.want...)
				same(t, "its first wait", build.Waits[0], stored[0])
				same(t, "start of its second wait", build.Waits[1].From, stored[1].From)
				for i, w := range build.Waits[1:] {
					until := int64(build.StartedAt)
					if i+2 < len(build.Waits) {
						until = build.Waits[i+2].From
					}
					same(t, fmt.Sprintf("end of wait %d", i+2), int64(w.Until), until)
				}
			})
		})
	}
}
