package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// checks is a run that builds nothing and tests an image that was built from a commit, as its report says. It goes on.
func (h *house) checks(newest, message, tested string) *mock.Run {
	run := h.mock.Run("apple", orchard)
	c := run.Console
	apple := c.Branch("apple")
	c.Checkout(apple, newest, message)
	check := c.Stage(apple, "check (apple)", "rig")
	c.Step(check, "+ pytest -v checks/quick", "===== test session starts =====", "collected 1 item",
		"checks/quick/test_a.py::test_ok PASSED [100%]", "===== 1 passed in 9.00s =====")
	run.Report(mock.Suite{In: []int{check, apple}, Properties: map[string]string{"image_commit": tested}, Cases: []mock.Case{
		{Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED", Seconds: 2},
	}})
	return run
}

// commits lists the commit of a run, of each part of it and, once it has ended, of the row of each part, with the message
// beside it.
func (h *house) commits(run string) []string {
	h.t.Helper()
	both := func(of string, c *boundary.Commit) string {
		switch {
		case c == nil:
			return of + ": none"
		case c.Message == nil:
			return of + ": " + c.ID[:1] + " without a message"
		}
		return of + ": " + c.ID[:1] + " " + *c.Message
	}
	r := asks[boundary.Run](h, runAt("apple", run))
	out := []string{both("run", r.Commit)}
	for _, b := range r.Builds {
		out = append(out, both("part", b.Commit))
	}
	for _, x := range r.Tests {
		out = append(out, both("part", x.Commit))
	}
	if r.EndedAt == 0 {
		return out
	}
	for _, b := range asks[boundary.BuildRows](h, buildsAt(orchard, "apple", "0")).Rows {
		if b.Run == run {
			out = append(out, both("row", b.Commit))
		}
	}
	for _, x := range asks[boundary.TestRows](h, listAt(orchard, "apple", "tests", "0")).Rows {
		if x.Run == run {
			out = append(out, both("row", x.Commit))
		}
	}
	return out
}

func TestEachCommitHasItsOwnMessage(t *testing.T) {
	const climbs, reaches = "feat: a ladder", "fix: a longer ladder"
	first, second, unknown := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40)
	all := func(said string, of ...string) []string {
		var out []string
		for _, one := range of {
			out = append(out, one+": "+said)
		}
		return out
	}
	inHouse(t, func(h *house) {
		builds := func(commit, message string) *mock.Run {
			run := h.mock.Run("apple", orchard)
			apple := run.Console.Branch("apple")
			run.Console.Checkout(apple, commit, message)
			baked(run, apple, "compile (apple)")
			run.End("SUCCESS")
			return run
		}
		h.start()
		older := builds(first, climbs+"\n\nIt reaches the top.")
		builds(second, reaches)
		h.wait()
		known, unnamed := h.checks(second, reaches, first), h.checks(second, reaches, unknown)
		h.wait()

		// What they test stands in their reports, which are read once they have ended.
		same(t, "a run that tests what an older one built, while it goes on", h.commits("3"), all("none", "run", "part"))
		same(t, "a run that tests what no run built, while it goes on", h.commits("4"), all("none", "run", "part"))

		known.End("SUCCESS")
		unnamed.End("SUCCESS")
		builds(first, climbs+"\n\nIt reaches the top.")
		h.wait()

		want := map[string][]string{
			"1": all("1 "+climbs, "run", "part", "row"), "2": all("2 "+reaches, "run", "part", "row"), "3": all("1 "+climbs, "run", "part", "row"),
			"4": all("3 without a message", "run", "part", "row"), "5": all("1 "+climbs, "run", "part", "row"),
		}
		for run, want := range want {
			same(t, "run "+run+", once all have ended", h.commits(run), want)
		}

		older.Delete()
		h.wait()

		for run, want := range want {
			same(t, "run "+run+", once the first is deleted", h.commits(run), want)
		}
	})
}

// warned lists the warnings of the only build of a run, each with how often it came; nil where they are not known.
func warned(t *testing.T, r boundary.Run) []string {
	t.Helper()
	if len(r.Builds) != 1 {
		t.Fatalf("builds %+v, want one", r.Builds)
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

const (
	oddFile = "lib-1.0-r0 do_package: odd file"
	hotOven = "the oven is <hot> & loud"
)

func TestWarningsComeInOnAScreenNobodyTouches(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		apple := h.bakes("apple", orchard)
		s := h.watch("run:apple/1")
		for _, moment := range []struct {
			name string
			says []string
			want []string
		}{
			{"before the first one", nil, []string{}},
			{"one", []string{"WARNING: " + oddFile}, []string{"1 " + oddFile}},
			{"the same one again", []string{"WARNING: " + oddFile}, []string{"2 " + oddFile}},
			{"another one", []string{"WARNING: " + hotOven}, []string{"2 " + oddFile, "1 " + hotOven}},
		} {
			apple.says(moment.says...)
			h.wait()

			same(t, moment.name, warned(t, shown[boundary.Run](s, "run:apple/1")), moment.want)
		}

		apple.says(ends("lib", "compile"), closes)
		apple.run.End("SUCCESS")
		h.wait()
		h.stop()
		h.mock.Fail("/jenkins", mock.Refuses)
		h.start()
		h.wait()

		same(t, "the past run, after a restart without Jenkins", warned(t, asks[boundary.Run](h, runAt("apple", "1"))), []string{"2 " + oddFile, "1 " + hotOven})
	})
}

func TestTheLogGoesWhileABuildRuns(t *testing.T) {
	for name, c := range map[string]struct{ says, want []string }{
		"it had given no warning": {nil, nil},
		"it had given one":        {[]string{"WARNING: " + oddFile}, []string{"1 " + oddFile}},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.start()
				apple := h.bakes("apple", orchard)
				apple.says(c.says...)
				h.wait()

				h.mock.Fail("/jenkins/job/apple/1/logText", mock.Lacks)
				time.Sleep(time.Minute)
				h.wait()
				apple.run.Delete()
				h.wait()

				same(t, "the past", h.runs(orchard), []string{"apple 1 unknown"})
				// An empty list and none at all look alike when they are printed.
				if got := warned(t, asks[boundary.Run](h, runAt("apple", "1"))); !reflect.DeepEqual(got, c.want) {
					t.Errorf("warnings of the build: %#v, want %#v", got, c.want)
				}
			})
		})
	}
}
