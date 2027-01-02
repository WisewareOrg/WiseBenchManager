package main

import (
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// assertKeeping fails the test unless a screen says that of whether figures can be kept.
func (h *house) assertKeeping(s *screen, when, want string) {
	h.t.Helper()
	same(h.t, "what the screen says of the storage "+when, test.Keeping(h.t, shown[boundary.Status](s, "status").Keeping, h.database), want)
}

func TestFiguresThatCannotBeKept(t *testing.T) {
	for name, trouble := range test.Troubles {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(t *testing.T, h *house) {
				h.mock.Ended("clover", meadow, "SUCCESS")
				bigbox := h.mock.Machine("bigbox", "big")
				bigbox.Offline("Unplugged")
				h.start()
				h.mock.Bakes("plum", meadow) // it changes nothing that is stored
				run := h.mock.Run("apple", orchard)
				began := time.Now().UnixMilli()
				s := h.watch("status", "now", "run:clover/1")
				h.wait()
				h.assertKeeping(s, "before the trouble", test.FiguresKept)
				clover := shown[boundary.Run](s, "run:clover/1")
				same(t, "the past run that the screen shows", clover.State, boundary.PartStatePassed)
				addresses := slices.Sorted(maps.Keys(h.past()))

				back := trouble(t, h.database)
				c := run.Console
				c.Plan(mock.PlacedPlan)
				lane := c.Branch("apple")
				compile := c.Stage(lane, "compile (apple)", "")
				h.wait()

				h.assertKeeping(s, "10 s after the build began to wait", test.FiguresNotKept)
				waits := append([]string{"apple 1: apple.compile waiting", "apple 1: apple.check waiting"}, mock.BakingAt("plum 1")...)
				same(t, "what goes on", test.GoingOn(shown[boundary.Now](s, "now")), waits)
				time.Sleep(time.Minute)
				h.wait()
				h.assertKeeping(s, "a minute later", test.FiguresNotKept)

				bigbox.Online()
				bigbox.Use(run)
				c.On(compile, "bigbox")
				run.Keep("records/apple.tar.gz", mock.Recorded("0.5", "1"))
				baker := c.Step(compile, mock.Bitbake(true)...)
				time.Sleep(time.Minute)
				c.Line(baker, "packed")
				check := c.Stage(lane, "check (apple)", "rig1")
				c.Step(check, "+ pytest -v checks", "===== test session starts =====", "collecting ... collected 1 item", "checks/test_a.py::test_ok PASSED [100%]",
					"===== 1 passed in 2.00s =====")
				h.wait()
				live := test.Own(test.GoingOn(shown[boundary.Now](s, "now")), "apple 1")
				run.DropFiles()
				run.Report(mock.Suite{In: []int{check, lane}, Cases: []mock.Case{{Class: "checks.test_a", Name: "test_ok", Status: "PASSED", Seconds: 2}}})
				run.End("SUCCESS")
				pear := h.mock.Run("pear", orchard)
				pear.Console.Step(pear.Console.Stage(0, "compile", "bigbox"), mock.Bitbake(true)...)
				pear.End("FAILURE")
				h.wait()

				h.assertKeeping(s, "once both runs have ended", test.FiguresNotKept)
				status := http.StatusOK
				if name == "gone" {
					status = http.StatusServiceUnavailable
				}
				same(t, "the page of a past run during the trouble", shown[boundary.Run](s, "run:clover/1"), clover)
				for _, address := range addresses {
					same(t, address+" during the trouble", h.status(address), status)
				}

				back()
				h.wait()

				h.assertKeeping(s, "once the storage is right again", test.FiguresKept)
				same(t, "the past", h.runs(orchard), []string{"pear 1 failed", "apple 1 passed"})
				found := asks[boundary.Run](h, runAt("apple", "1"))
				same(t, "the parts of the first run, against what the screen showed", test.Described(found), live)
				test.AssertWaited(t, "what its build waited for", found.Builds[0].Waits, "machine, bigbox offline")
				same(t, "times of that wait", test.WaitTimes(found.Builds[0].Waits), []int64{began, int64(found.Builds[0].StartedAt)})
				same(t, "what its build did", test.Did(asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.compile"))), mock.BitbakeDid+"; processor 0.5")
				same(t, "how long its test took, by the report", found.Tests[0].Results[0].Ms, new(int64(2000)))
			})
		})
	}
}

// The mock clock stands still while the database is asked something, so this takes real time.
func TestADatabaseThatHangs(t *testing.T) {
	t.Parallel()
	h := newHouse(t, mock.Empty())
	h.mock.Run("clover", meadow).End("SUCCESS")
	run, pear := h.mock.Run("apple", orchard), h.mock.Bakes("pear", meadow)
	h.start()
	clover := runAt("clover", "1")
	h.soon("the ended run is in the history", func() bool { return h.status(clover) == http.StatusOK })
	// The page of a past run is open too: its topic is read from the storage.
	s := h.watch("run:clover/1", "status", "now")
	goesOn := func(parts ...string) func() bool {
		return func() bool {
			return slices.Equal(test.Own(test.GoingOn(shown[boundary.Now](s, "now")), "pear 1"), parts)
		}
	}
	h.soon("the screen shows all three", func() bool { return s.raw("run:clover/1") != "" && s.raw("status") != "" && s.raw("now") != "" })
	h.soon("the screen shows the run that goes on", goesOn(mock.BakingAt("pear 1")...))
	h.assertKeeping(s, "before the trouble", test.FiguresKept)

	back := test.Locked(t, h.database)
	run.End("FAILURE")
	pear.Says(mock.TaskEnds("lib", "compile"))
	type answer struct {
		status int
		took   time.Duration
		err    error
	}
	asked, answered := time.Now(), make(chan answer, 1)
	go func() {
		res, err := h.browser.Get(h.at + clover)
		if err != nil {
			answered <- answer{err: err}
			return
		}
		answered <- answer{res.StatusCode, time.Since(asked), res.Body.Close()}
	}()
	h.soon("the screen says that figures cannot be kept", func() bool { return !shown[boundary.Status](s, "status").Keeping.Ok })
	h.assertKeeping(s, "while the database hangs", test.FiguresNotKept)
	h.soon("the screen shows how the run goes on", goesOn("pear 1: apple.compile running, 2 of 5", "pear 1: apple.check waiting"))

	got := <-answered
	same(t, "answer to a question about the past", []any{got.status, got.err}, []any{http.StatusServiceUnavailable, nil})
	if got.took < 10*time.Second || got.took >= 20*time.Second {
		t.Errorf("the answer took %v, want 10 to 20 s", got.took)
	}

	back()
	h.soon("the screen says that figures are kept again", func() bool { return shown[boundary.Status](s, "status").Keeping.Ok })
	same(t, "the past", h.runs(orchard), []string{"apple 1 failed"})
}
