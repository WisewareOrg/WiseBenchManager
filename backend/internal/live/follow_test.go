package live_test

import (
	"slices"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

func TestJenkinsIsLostAndComesBack(t *testing.T) {
	for name, c := range map[string]struct {
		how  mock.How
		says string
	}{
		"it refuses":        {mock.Refuses, "Jenkins answered HTTP 500"},
		"it hangs":          {mock.Hangs, "Jenkins did not answer in time"},
		"it makes no sense": {mock.Nonsense, "Jenkins sent an answer that cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Ended("clover", meadow, "SUCCESS")
				pear := h.mock.Bakes("pear", orchard)
				h.start()
				h.wait()
				same(t, "Jenkins before", h.status().Jenkins, boundary.Health{Ok: true})
				before := time.Now().UnixMilli()

				h.mock.Fail("/jenkins", c.how)
				h.wait()

				lost := h.status().Jenkins
				if lost.Ok || lost.Error == nil || *lost.Error != c.says {
					t.Errorf("10 s after the loss %+v is said of Jenkins, want %q", lost, c.says)
				}
				if at := int64(lost.At); at > before || at < before-3000 {
					t.Errorf("what is held was read at %d, want the last round before the loss at %d", at, before)
				}
				same(t, "what was held before the loss", h.goingOn(), mock.BakingAt("pear 1"))
				same(t, "runs of which it is said one by one that they cannot be read", h.now().Unread, []boundary.Unread{})
				same(t, "the past while Jenkins is lost", h.runs(meadow), []string{"clover 1 passed"})
				time.Sleep(time.Hour)
				h.wait()
				same(t, "what is said of Jenkins an hour later", h.status().Jenkins, lost)

				h.mock.Mend("/jenkins")
				pear.Says(mock.TaskEnds("lib", "compile"))
				h.wait()

				same(t, "Jenkins once it is back", h.status().Jenkins, boundary.Health{Ok: true})
				same(t, "what goes on once it is back", h.goingOn(), []string{"pear 1: apple.compile running, 2 of 5", "pear 1: apple.check waiting"})
			})
		})
	}
}

func TestSouschefStartsWhileJenkinsIsLost(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.mock.Fail("/jenkins", mock.Hangs)
		h.mock.Machine("bigbox")
		h.start()
		h.wait()

		same(t, "what is said of Jenkins", h.status().Jenkins,
			boundary.Health{Error: new("Jenkins did not answer in time")})
		if machines := h.now().Machines; machines != nil {
			t.Errorf("the machines are %v, want that they are not known", machines)
		}

		h.mock.Mend("/jenkins")
		h.wait()

		same(t, "the machines once Jenkins answers", h.doing(), []string{"bigbox idle"})
	})
}

// Without its machines and its queue nobody can say what a part waits for.
func TestJenkinsIsLostWhenAnyOfItIs(t *testing.T) {
	for _, path := range []string{"/jenkins/api/json", "/jenkins/computer", "/jenkins/queue"} {
		t.Run(path, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.start()
				h.wait()

				h.mock.Fail(path, mock.Refuses)
				h.wait()

				lost := h.status().Jenkins
				if lost.Ok || lost.Error == nil {
					t.Errorf("of Jenkins %+v is said, want that it is lost", lost)
				}
			})
		})
	}
}

func TestARunThatCannotBeReadLeavesTheOthersAndJenkinsWell(t *testing.T) {
	const pear = "/jenkins/job/pear/1"
	for name, c := range map[string]struct {
		path string
		how  mock.How
		says string
		// seen says that the run had been read before.
		seen bool
	}{
		"it hangs":                              {pear, mock.Hangs, "Jenkins did not answer in time", true},
		"it hangs from the start":               {pear, mock.Hangs, "Jenkins did not answer in time", false},
		"what it is cannot be read":             {pear + "/api/json", mock.Refuses, "Jenkins answered HTTP 500", true},
		"its log cannot be read":                {pear + "/logText/progressiveHtml", mock.Refuses, "Jenkins answered HTTP 500", true},
		"its stages cannot be read":             {pear + "/wfapi/describe", mock.Refuses, "Jenkins answered HTTP 500", true},
		"the steps of a stage cannot be read":   {pear + "/execution", mock.Refuses, "Jenkins answered HTTP 500", true},
		"the sizes of its files cannot be read": {pear + "/wfapi/artifacts", mock.Refuses, "Jenkins answered HTTP 500", true},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Ended("clover", meadow, "SUCCESS")
				unread, other := h.mock.Bakes("pear", orchard), h.mock.Bakes("apple", orchard)
				if !c.seen {
					h.mock.Fail(c.path, c.how)
				}
				h.start()
				h.wait()
				if c.seen {
					h.mock.Fail(c.path, c.how)
				}
				unread.Console.Fail(unread.Baker, 1)
				unread.Console.End(unread.Compile)
				other.Says(mock.TaskEnds("lib", "compile"))
				h.wait()

				same(t, "runs that cannot be read", h.now().Unread, []boundary.Unread{{Job: "pear", Run: "1", Error: c.says}})
				same(t, "Jenkins", h.status().Jenkins, boundary.Health{Ok: true})
				goesOn := []string{"apple 1: apple.compile running, 2 of 5", "apple 1: apple.check waiting"}
				same(t, "the other run", test.Own(h.goingOn(), "apple 1"), goesOn)
				same(t, "the past", h.runs(meadow), []string{"clover 1 passed"})
				if c.seen {
					same(t, "what was known of the run", test.Own(h.goingOn(), "pear 1"), mock.BakingAt("pear 1"))
				}

				h.mock.Mend(c.path)
				h.wait()

				same(t, "runs that cannot be read, once mended", h.now().Unread, []boundary.Unread{})
				same(t, "what goes on, once mended", h.goingOn(), append(goesOn,
					"pear 1: apple.compile failed, 1 of 5", "pear 1: apple.check notrun"))
			})
		})
	}
}

// How it ended stands in the list of runs, so nobody takes it for one that still goes on.
func TestARunThatEndsWhileItCannotBeRead(t *testing.T) {
	for name, path := range map[string]string{"nothing of it": "/jenkins/job/pear/1", "not its test report": "/jenkins/job/pear/1/testReport"} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				pear := h.mock.Bakes("pear", orchard)
				h.start()
				h.wait()

				h.mock.Fail(path, mock.Hangs)
				pear.Console.Fail(pear.Baker, 1)
				pear.End("FAILURE")
				h.wait()

				same(t, "what goes on", h.goingOn(), []string(nil))
				same(t, "unfinished runs that cannot be read", h.now().Unread, []boundary.Unread{})
				same(t, "the past", h.runs(orchard), []string{"pear 1 failed"})

				h.mock.Mend(path)
				h.wait()

				same(t, "its parts, once mended", test.Described(h.finished("pear", "1")),
					[]string{"pear 1: apple.compile failed, 1 of 5", "pear 1: apple.check notrun"})
			})
		})
	}
}

func TestARunThatVanishesWhileItGoesOnEndsAtItsLastOutput(t *testing.T) {
	for name, vanishes := range map[string]func(h *reader){
		"while Souschef looks on": func(h *reader) { h.mock.Hide("pear") },
		"while Souschef is off": func(h *reader) {
			h.stop()
			h.mock.Hide("pear")
			h.start()
		},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				pear := h.mock.Bakes("pear", orchard)
				last := time.Now().UnixMilli()
				h.start()
				time.Sleep(5 * time.Minute)
				h.wait()

				vanishes(h)
				h.wait()

				same(t, "what goes on without the run", h.goingOn(), []string(nil))
				same(t, "the past with it", h.runs(orchard), []string{"pear 1 unknown"})
				gone := h.finished("pear", "1")
				same(t, "its end", int64(gone.EndedAt), last)
				same(t, "its parts", test.Described(gone), []string{"pear 1: apple.compile unknown, 1 of 5", "pear 1: apple.check notrun"})

				h.mock.Show("pear")
				pear.Says(mock.TaskEnds("lib", "compile"))
				h.wait()

				same(t, "what goes on once Jenkins has it again", h.goingOn(), []string{"pear 1: apple.compile running, 2 of 5", "pear 1: apple.check waiting"})
				same(t, "the past once Jenkins has it again", h.runs(orchard), []string(nil))

				pear.End("ABORTED")
				h.wait()

				same(t, "the past once it has ended", h.runs(orchard), []string{"pear 1 stopped"})
			})
		})
	}
}

// Jenkins' summary can lack for a moment a stage that it has told of before, as it did in the second a run ended.
func TestAStageThatJenkinsTellsOfNoMoreStandsAsItDid(t *testing.T) {
	for name, c := range map[string]struct {
		ends func(b *mock.Baking)
		// says is Jenkins' word for the run.
		says, state string
		parts       []string
	}{
		"a build that passed": {func(*mock.Baking) {}, "SUCCESS", "passed",
			[]string{"pear 1: apple.compile passed, 2 of 5", "pear 1: apple.check notrun"}},
		"a build that failed by Jenkins' word alone": {func(b *mock.Baking) { b.Console.Fail(b.Baker, 1) }, "FAILURE", "failed",
			[]string{"pear 1: apple.compile failed, 2 of 5", "pear 1: apple.check notrun"}},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				pear := h.mock.Bakes("pear", orchard)
				h.start()
				pear.Says(mock.TaskEnds("lib", "compile"), mock.Closes)
				c.ends(pear)
				pear.Console.End(pear.Compile)
				pear.Console.End(pear.Lane)
				h.wait()
				same(t, "its parts while Jenkins tells of the stage", h.goingOn(), c.parts)

				pear.Console.Omit(pear.Compile)
				h.wait()
				same(t, "its parts while it goes on", h.goingOn(), c.parts)

				pear.End(c.says)
				h.wait()
				same(t, "its parts once it has ended", test.Described(h.finished("pear", "1")), c.parts)
				same(t, "the past", h.runs(orchard), []string{"pear 1 " + c.state})
			})
		})
	}
}

// The files of a run can be read later than its end, and then all of the run is read once more.
func TestAStoredStateIsNotLostToAStageThatJenkinsTellsOfNoMore(t *testing.T) {
	const records = "records/apple.tar.gz"
	onMockClock(t, func(t *testing.T, h *reader) {
		pear := h.mock.Bakes("pear", orchard)
		pear.Keep(records, mock.Recorded("0.5", "1"))
		h.mock.Fail("/jenkins/job/pear/1/artifact/"+records, mock.Refuses)
		h.start()
		h.wait()
		pear.Says(mock.TaskEnds("lib", "compile"), mock.Closes)
		pear.End("SUCCESS")
		h.wait()
		const did = "kernel compile passed, lib compile passed"
		parts := []string{"pear 1: apple.compile passed, 2 of 5", "pear 1: apple.check notrun"}
		same(t, "its parts while its files cannot be read", test.Described(h.finished("pear", "1")), parts)
		same(t, "what its build did while its files cannot be read", test.Did(h.built("pear", "1", "apple.compile")), did+"; no load")

		pear.Console.Omit(pear.Compile)
		h.mock.Mend("/jenkins/job/pear/1/artifact/" + records)
		h.wait()

		same(t, "what its build did once its files are read", test.Did(h.built("pear", "1", "apple.compile")), did+"; processor 0.5")
		same(t, "its parts once its files are read", test.Described(h.finished("pear", "1")), parts)
	})
}

func TestWhatWasOnWhenJenkinsLostTheRun(t *testing.T) {
	const file = "checks/test_a.py::"
	// Nobody read the rest of a build that was on, so what it made again is not known. One that had ended before counts.
	kernel := boundary.MadeAgain{Runs: 1, Software: []boundary.SoftwareMadeAgain{{Software: "kernel", Runs: 1}}}
	baked := slices.Concat(mock.Begins(), mock.TaskStarts(1, 1, "kernel", "compile"), []string{mock.TaskEnds("kernel", "compile"), mock.Closes})
	for name, c := range map[string]struct {
		build, tests []string
		state        string
		parts        []string
		again        boundary.MadeAgain
	}{
		"a build that had counted no step": {[]string{"+ just build"}, nil, "unknown",
			[]string{"pear 1: apple.compile unknown", "pear 1: apple.check notrun"}, boundary.MadeAgain{}},
		"a build in which a step had failed": {
			slices.Concat(mock.Begins(), mock.TaskStarts(1, 2, "kernel", "compile"), []string{"NOTE: recipe kernel-1.0-r0: task do_compile: Failed"}), nil, "failed",
			[]string{"pear 1: apple.compile failed, 1 of 2", "pear 1: apple.check notrun"}, boundary.MadeAgain{},
		},
		"a test run in which nothing had failed": {baked, []string{file + "test_1 PASSED [ 50%]", file + "test_2 "}, "unknown",
			[]string{"pear 1: apple.compile passed, 1 of 1", "pear 1: apple.check unknown, test_1 passed, test_2 unfinished"}, kernel},
		"a test run in which a test had failed": {baked, []string{file + "test_1 FAILED [ 50%]", file + "test_2 "}, "failed",
			[]string{"pear 1: apple.compile passed, 1 of 1", "pear 1: apple.check failed, test_1 failed, test_2 unfinished"}, kernel},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				console := h.mock.Run("pear", orchard).Console
				console.Plan(mock.BakePlan)
				lane := console.Branch("apple")
				console.Step(console.Stage(lane, "compile (apple)", "bigbox"), c.build...)
				if c.tests != nil {
					console.Step(console.Stage(lane, "check (apple)", "rig"),
						append(mock.Pytest(), c.tests...)...)
				}
				h.start()
				h.wait()

				h.mock.Hide("pear")
				h.wait()

				same(t, "the past", h.runs(orchard), []string{"pear 1 " + c.state})
				same(t, "its parts", test.Described(h.finished("pear", "1")), c.parts)
				same(t, "what was made again for that kind of machine", *stored(h.past.Rebuilt(t.Context(), orchard, "apple"))(t), c.again)
			})
		})
	}
}

// A pipeline need not ask for times in its log; then a line counts from when it arrived.
func TestWorkWithoutTimesInItsLogFallsSilent(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.start()
		run := h.mock.Run("pear", orchard)
		c := run.Console
		c.Untimed = true
		c.Plan(mock.BakePlan)
		c.Step(c.Stage(c.Branch("apple"), "compile (apple)", "bigbox"), mock.Begins()...)
		h.wait()
		first := h.goingOn()

		time.Sleep(30 * time.Minute)
		h.wait()

		same(t, "at first", first, []string{"pear 1: apple.compile running", "pear 1: apple.check waiting"})
		same(t, "after 30 minutes", h.goingOn(), []string{"pear 1: apple.compile running, silent", "pear 1: apple.check waiting"})
	})
}

func TestTheLogGoesWhileABuildRuns(t *testing.T) {
	const log, oddFile = "/jenkins/job/apple/1/logText", "lib-1.0-r0 do_package: odd file"
	bakes := func(says ...string) func(m *mock.Mock) *mock.Run {
		return func(m *mock.Mock) *mock.Run {
			apple := m.Bakes("apple", orchard)
			apple.Says(says...)
			if slices.Contains(says, mock.Closes) {
				apple.Console.End(apple.Compile)
			}
			return apple.Run
		}
	}
	bakesInATest := func(says ...string) func(m *mock.Mock) *mock.Run {
		return func(m *mock.Mock) *mock.Run {
			run := m.Run("apple", orchard)
			_, session := run.TestsOn("rig")
			for _, l := range slices.Concat(mock.Begins(), mock.TaskStarts(1, 1, "lib", "compile"), says) {
				run.Console.Line(session, l)
			}
			return run
		}
	}
	passes := func(_ *reader, run *mock.Run) { run.End("SUCCESS") }
	restarts := func(h *reader) {
		h.stop()
		h.start()
		h.wait()
	}
	passesUnseen := func(h *reader, run *mock.Run) {
		h.stop()
		run.End("SUCCESS")
		h.start()
	}
	// The log is there once more before all of the run goes at once.
	vanishes := func(h *reader, run *mock.Run) {
		h.mock.Mend(log)
		h.wait()
		run.Delete()
	}
	var notKnown []string
	unknown := []string{"apple 1: apple.compile unknown, 1 of 5", "apple 1: apple.check notrun"}
	for name, c := range map[string]struct {
		runs func(m *mock.Mock) *mock.Run
		// then is what happens once the log is gone; nil for nothing.
		then func(h *reader)
		ends func(h *reader, run *mock.Run)
		// state is how the run stands in the end.
		state string
		// want are the warnings of its build.
		want []string
		// parts is how they stand in the end; nil where a row does not ask.
		parts []string
	}{
		"it had given no warning": {runs: bakes(), ends: vanishes, state: "unknown", want: notKnown},
		"it had given one":        {runs: bakes("WARNING: " + oddFile), ends: vanishes, state: "unknown", want: []string{"1 " + oddFile}},
		"it had given no warning, and then it ended": {
			runs: bakes(), ends: passes, state: "passed", want: notKnown, parts: unknown,
		},
		"it had given none, and ended while Souschef was off": {
			runs: bakes(), ends: passesUnseen, state: "passed", want: notKnown, parts: unknown,
		},
		"it had given none, and Souschef started again before it ended": {
			runs: bakes(), then: restarts, ends: passes, state: "passed", want: notKnown, parts: unknown,
		},
		"it had ended without one": {runs: bakes(mock.Closes), ends: passes, state: "passed", want: []string{}},
		"it had ended without one, and its run ended while Souschef was off": {
			runs: bakes(mock.Closes), ends: passesUnseen, state: "passed", want: []string{},
			parts: []string{"apple 1: apple.compile passed, 1 of 5", "apple 1: apple.check notrun"},
		},
		"a build in a test had given no warning":  {runs: bakesInATest(), ends: passes, state: "passed", want: notKnown},
		"a build in a test had ended without one": {runs: bakesInATest(mock.Closes), ends: passes, state: "passed", want: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.start()
				run := c.runs(h.mock)
				h.wait()

				h.mock.Fail(log, mock.Lacks)
				time.Sleep(time.Minute)
				h.wait()
				if c.then != nil {
					c.then(h)
				}
				same(t, "warnings of the build while its run goes on", test.Warned(t, h.unfinished("apple", "1")), c.want)
				c.ends(h, run)
				h.wait()

				same(t, "the past", h.runs(orchard), []string{"apple 1 " + c.state})
				ended := h.finished("apple", "1")
				same(t, "warnings of the build", test.Warned(t, ended), c.want)
				if c.parts != nil {
					same(t, "its parts", test.Described(ended), c.parts)
				}
			})
		})
	}
}
