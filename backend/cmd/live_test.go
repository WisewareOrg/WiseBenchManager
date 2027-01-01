package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

const (
	// bakePlan declares a build and a test run for one lane.
	bakePlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"check","kind":"test"}]}]}`
	// quiet is how long a part writes nothing until it stands out.
	quiet = 30 * time.Minute
)

// screen is an open page that nobody touches: what its stream has sent last of each topic.
type screen struct {
	t      *testing.T
	mu     sync.Mutex
	latest map[string]json.RawMessage
	// leave closes the screen.
	leave func()
}

// watch opens a screen on some topics; it is left when the test ends.
func (h *house) watch(topics ...string) *screen {
	h.t.Helper()
	ctx, leave := context.WithCancel(h.t.Context())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.at+"/api/live?"+url.Values{"t": topics}.Encode(), nil)
	if err != nil {
		h.t.Fatal(err)
	}
	res, err := h.browser.Do(request)
	if err != nil {
		h.t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		h.t.Fatalf("the stream answers %d", res.StatusCode)
	}
	s := &screen{t: h.t, latest: map[string]json.RawMessage{}, leave: leave}
	h.t.Cleanup(leave)
	go func() {
		defer res.Body.Close() //nolint:errcheck // the browser has left
		lines := bufio.NewScanner(res.Body)
		lines.Buffer(nil, 1<<24)
		for lines.Scan() {
			text, sent := strings.CutPrefix(lines.Text(), "data: ")
			var message struct {
				Topic   string
				Payload json.RawMessage
			}
			if sent && json.Unmarshal([]byte(text), &message) == nil {
				s.mu.Lock()
				s.latest[message.Topic] = message.Payload
				s.mu.Unlock()
			}
		}
	}()
	return s
}

// raw is the last message of a topic; empty when there was none.
func (s *screen) raw(topic string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.latest[topic])
}

// shown is what the screen shows of a topic now; the test fails when that is nothing.
func shown[T any](s *screen, topic string) T {
	s.t.Helper()
	text := s.raw(topic)
	var out T
	if text == "" || text == "null" {
		s.t.Fatalf("the screen was sent nothing of %s", topic)
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		s.t.Fatalf("%s: %v in %s", topic, err, text)
	}
	return out
}

// described has a line for each part of a run: its state, whether it is silent, how far a build is and what it works
// on, and the results of a test run in the order shown.
func described(r boundary.Run) []string {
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

// goingOn describes every run that a screen shows as going on, by job.
func goingOn(s *screen) []string {
	s.t.Helper()
	var out []string
	runs := shown[boundary.Now](s, "now").Runs
	slices.SortFunc(runs, func(a, b boundary.Run) int { return strings.Compare(a.Job, b.Job) })
	for _, r := range runs {
		out = append(out, described(r)...)
	}
	return out
}

// starts are the lines of a task that BitBake starts as its nth of so many.
func starts(n, of int, software, step string) []string {
	return []string{
		fmt.Sprintf("NOTE: Running task %d of %d (/w/meta/recipes-x/%s/%s_1.0.bb:do_%s)", n, of, software, software, step),
		fmt.Sprintf("NOTE: recipe %s-1.0-r0: task do_%s: Started", software, step),
	}
}

func ends(software, step string) string {
	return fmt.Sprintf("NOTE: recipe %s-1.0-r0: task do_%s: Succeeded", software, step)
}

// begins are the lines that a BitBake call starts with.
func begins() []string {
	return []string{"Loading cache...done.", "Build Configuration:", `BB_VERSION           = "2.8.1"`, `MACHINE              = "apple"`, `meta                 = "main:1111111"`, ""}
}

const closes = "NOTE: Tasks Summary: Attempted 5 tasks of which 0 didn't need to be rerun and all succeeded."

// baking is a run that has its plan and its lane, and whose build goes on with a call of BitBake that has done one of
// its five steps and works on the second.
type baking struct {
	run                  *mock.Run
	lane, compile, baker int
}

func (h *house) bakes(job, source string) *baking {
	b := &baking{run: h.mock.Run(job, source)}
	c := b.run.Console
	c.Plan(bakePlan)
	b.lane = c.Branch("apple")
	b.compile = c.Stage(b.lane, "compile (apple)", "bigbox")
	b.baker = c.Step(b.compile, begins()...)
	b.says(starts(1, 5, "kernel", "compile")...)
	b.says(ends("kernel", "compile"))
	b.says(starts(2, 5, "lib", "compile")...)
	return b
}

// says lets the build write something.
func (b *baking) says(lines ...string) {
	for _, l := range lines {
		b.run.Console.Line(b.baker, l)
	}
}

func bakingAt(job string) []string {
	return []string{job + ": apple.compile running, 1 of 5, on lib compile", job + ": apple.check waiting"}
}

func TestARunFromItsStartToItsEndOnAScreenNobodyTouches(t *testing.T) {
	inHouse(t, func(h *house) {
		const file = "checks/test_a.py::"
		h.whole("apple", orchard)
		h.start()
		h.wait()
		s := h.watch("status", "now", "run:apple/2")
		h.wait()
		history := shown[boundary.Status](s, "status").History

		var run *mock.Run
		var lane, compile, baker, check, session int
		bakes := func(lines ...string) {
			for _, l := range lines {
				run.Console.Line(baker, l)
			}
		}
		tests := func(line string) { run.Console.Line(session, line) }
		const waits = "apple 2: apple.check waiting"
		for _, moment := range []struct {
			name    string
			happens func()
			want    []string
		}{
			{"nothing runs", func() {}, nil},
			{"the build starts and has said nothing", func() {
				run = h.mock.Run("apple", orchard)
				run.Console.Plan(bakePlan)
				lane = run.Console.Branch("apple")
				compile = run.Console.Stage(lane, "compile (apple)", "bigbox")
			}, []string{"apple 2: apple.compile running", waits}},
			{"a step without a number", func() {
				baker = run.Console.Step(compile, begins()...)
				bakes("NOTE: recipe tool-1.0-r0: task do_fetch: Started")
			}, []string{"apple 2: apple.compile running, on tool fetch", waits}},
			{"the first step that has a number", func() {
				bakes(ends("tool", "fetch"))
				bakes(starts(1, 5, "kernel", "compile")...)
			}, []string{"apple 2: apple.compile running, 0 of 5, on kernel compile", waits}},
			{"three steps at once", func() {
				bakes(starts(2, 5, "lib", "compile")...)
				bakes(starts(3, 5, "app", "compile")...)
			}, []string{"apple 2: apple.compile running, 0 of 5, on app compile, on kernel compile, on lib compile", waits}},
			{"other steps", func() {
				bakes(ends("kernel", "compile"), ends("lib", "compile"))
				bakes(starts(4, 5, "image", "rootfs")...)
			}, []string{"apple 2: apple.compile running, 2 of 5, on app compile, on image rootfs", waits}},
			{"all steps but one are done", func() {
				bakes(ends("app", "compile"), ends("image", "rootfs"))
				bakes(starts(5, 5, "image", "pack")...)
			}, []string{"apple 2: apple.compile running, 4 of 5, on image pack", waits}},
			{"the last step is done", func() { bakes(ends("image", "pack"), closes) },
				[]string{"apple 2: apple.compile running, 5 of 5", waits}},
			{"a second call that has no number yet", func() { bakes(begins()...) },
				[]string{"apple 2: apple.compile running, 5 of 5", waits}},
			{"its first number", func() { bakes(starts(1, 3, "debug", "rootfs")...) },
				[]string{"apple 2: apple.compile running, 5 of 8, on debug rootfs", waits}},
			{"the build has written nothing for a second less than 30 minutes", func() { time.Sleep(quiet - 21*time.Second) },
				[]string{"apple 2: apple.compile running, 5 of 8, on debug rootfs", waits}},
			{"the build has written nothing for 30 minutes", func() {},
				[]string{"apple 2: apple.compile running, silent, 5 of 8, on debug rootfs", waits}},
			{"the build passes", func() {
				bakes(ends("debug", "rootfs"), closes)
				run.Console.End(compile)
			}, []string{"apple 2: apple.compile passed, 6 of 8", waits}},
			{"the test run starts", func() {
				check = run.Console.Stage(lane, "check (apple)", "rig")
				session = run.Console.Step(check, "+ pytest -v checks", "===== test session starts =====", "collected 5 items", file+"test_1 ")
			}, []string{"apple 2: apple.compile passed, 6 of 8", "apple 2: apple.check running, test_1 running"}},
			{"a test passes", func() { tests("PASSED [ 20%]"); tests(file + "test_2 ") },
				[]string{"apple 2: apple.compile passed, 6 of 8", "apple 2: apple.check running, test_1 passed, test_2 running"}},
			{"a test fails", func() { tests("FAILED [ 40%]"); tests(file + "test_3 ") },
				[]string{"apple 2: apple.compile passed, 6 of 8", "apple 2: apple.check running, test_2 failed, test_1 passed, test_3 running"}},
			{"a test stops on an error", func() { tests("ERROR [ 60%]"); tests(file + "test_4 ") },
				[]string{"apple 2: apple.compile passed, 6 of 8", "apple 2: apple.check running, test_2 failed, test_3 error, test_1 passed, test_4 running"}},
			{"a test is skipped, and a second run starts", func() {
				tests("SKIPPED (no ladder) [ 80%]")
				tests(file + "test_5 ")
				h.bakes("pear", orchard)
			}, append([]string{
				"apple 2: apple.compile passed, 6 of 8",
				"apple 2: apple.check running, test_2 failed, test_3 error, test_1 passed, test_4 skipped, test_5 running",
			}, bakingAt("pear 1")...)},
			{"the test run fails", func() {
				tests("PASSED [100%]")
				tests("===== 1 failed, 2 passed, 1 skipped, 1 error in 9.00s =====")
				run.Console.Fail(session, 1)
				run.Console.End(check)
			}, append([]string{
				"apple 2: apple.compile passed, 6 of 8",
				"apple 2: apple.check failed, test_2 failed, test_3 error, test_1 passed, test_4 skipped, test_5 passed",
			}, bakingAt("pear 1")...)},
		} {
			moment.happens()
			h.wait()

			same(t, "what goes on: "+moment.name, goingOn(s), moment.want)
			if run != nil {
				same(t, "the page of the run: "+moment.name, described(shown[boundary.Run](s, "run:apple/2")), own(moment.want, "apple 2"))
				same(t, "the past: "+moment.name, h.runs(orchard), []string{"apple 1 failed"})
			}
		}

		run.End("FAILURE")
		h.wait()

		same(t, "what goes on once the run has ended", goingOn(s), bakingAt("pear 1"))
		ended := shown[boundary.Run](s, "run:apple/2")
		same(t, "state of the run on its page", ended.State, boundary.PartStateFailed)
		same(t, "its parts on its page", described(ended), []string{
			"apple 2: apple.compile passed, 6 of 8",
			"apple 2: apple.check failed, test_2 failed, test_3 error, test_1 passed, test_4 skipped, test_5 passed",
		})
		same(t, "the past", h.runs(orchard), []string{"apple 2 failed", "apple 1 failed"})
		if now := shown[boundary.Status](s, "status").History; now <= history {
			t.Errorf("a page of the past is not told of the run that ended: history was %d and is %d", history, now)
		}
	})
}

// own are the lines that describe one run.
func own(lines []string, run string) []string {
	var out []string
	for _, l := range lines {
		if strings.HasPrefix(l, run+": ") {
			out = append(out, l)
		}
	}
	return out
}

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
			inHouse(t, func(h *house) {
				h.ended("clover", meadow, "SUCCESS")
				pear := h.bakes("pear", orchard)
				h.start()
				h.wait()
				s := h.watch("status", "now")
				h.wait()
				same(t, "Jenkins before", shown[boundary.Status](s, "status").Jenkins, boundary.Health{Ok: true})
				before := time.Now().UnixMilli()

				h.mock.Fail("/jenkins", c.how)
				h.wait()

				lost := shown[boundary.Status](s, "status").Jenkins
				if lost.Ok || lost.Error == nil || *lost.Error != c.says {
					t.Errorf("10 s after the loss the screen says %+v, want %q", lost, c.says)
				}
				if at := int64(lost.At); at > before || at < before-3000 {
					t.Errorf("what is shown was read at %d, want the last round before the loss at %d", at, before)
				}
				same(t, "what was shown before the loss", goingOn(s), bakingAt("pear 1"))
				same(t, "the past while Jenkins is lost", h.runs(meadow), []string{"clover 1 passed"})
				time.Sleep(time.Hour)
				h.wait()
				same(t, "what the screen says an hour later", shown[boundary.Status](s, "status").Jenkins, lost)

				h.mock.Mend("/jenkins")
				pear.says(ends("lib", "compile"))
				h.wait()

				same(t, "Jenkins once it is back", shown[boundary.Status](s, "status").Jenkins, boundary.Health{Ok: true})
				same(t, "what goes on once it is back", goingOn(s), []string{"pear 1: apple.compile running, 2 of 5", "pear 1: apple.check waiting"})
			})
		})
	}
}

func TestSouschefStartsWhileJenkinsIsLost(t *testing.T) {
	inHouse(t, func(h *house) {
		h.mock.Fail("/jenkins", mock.Hangs)
		h.mock.Machine("bigbox")
		h.start()
		s := h.watch("status", "now")
		h.wait()

		same(t, "what the screen says of Jenkins", shown[boundary.Status](s, "status").Jenkins,
			boundary.Health{Error: new("Jenkins did not answer in time")})
		if machines := shown[boundary.Now](s, "now").Machines; machines != nil {
			t.Errorf("the screen shows the machines %v, want that they are not known", machines)
		}

		h.mock.Mend("/jenkins")
		h.wait()

		same(t, "the machines once Jenkins answers", doing(s), []string{"bigbox idle"})
	})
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
			inHouse(t, func(h *house) {
				unread, other := h.bakes("pear", orchard), h.bakes("apple", orchard)
				if !c.seen {
					h.mock.Fail(c.path, c.how)
				}
				h.start()
				h.wait()
				s := h.watch("status", "now")
				if c.seen {
					h.mock.Fail(c.path, c.how)
				}
				unread.run.Console.Fail(unread.baker, 1)
				unread.run.Console.End(unread.compile)
				other.says(ends("lib", "compile"))
				h.wait()

				same(t, "runs that cannot be read", shown[boundary.Now](s, "now").Unread, []boundary.Unread{{Job: "pear", Run: "1", Error: c.says}})
				same(t, "Jenkins", shown[boundary.Status](s, "status").Jenkins, boundary.Health{Ok: true})
				goesOn := []string{"apple 1: apple.compile running, 2 of 5", "apple 1: apple.check waiting"}
				same(t, "the other run", own(goingOn(s), "apple 1"), goesOn)
				if c.seen {
					same(t, "what was known of the run", own(goingOn(s), "pear 1"), bakingAt("pear 1"))
				}

				h.mock.Mend(c.path)
				h.wait()

				same(t, "runs that cannot be read, once mended", shown[boundary.Now](s, "now").Unread, []boundary.Unread{})
				same(t, "what goes on, once mended", goingOn(s), append(goesOn,
					"pear 1: apple.compile failed, 1 of 5", "pear 1: apple.check notrun"))
			})
		})
	}
}

// How it ended stands in the list of runs, so nobody takes it for one that still goes on.
func TestARunThatEndsWhileItCannotBeRead(t *testing.T) {
	for name, path := range map[string]string{"nothing of it": "/jenkins/job/pear/1", "not its test report": "/jenkins/job/pear/1/testReport"} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				pear := h.bakes("pear", orchard)
				h.start()
				h.wait()
				s := h.watch("now")

				h.mock.Fail(path, mock.Hangs)
				pear.run.Console.Fail(pear.baker, 1)
				pear.run.End("FAILURE")
				h.wait()

				same(t, "what goes on", goingOn(s), []string(nil))
				same(t, "unfinished runs that cannot be read", shown[boundary.Now](s, "now").Unread, []boundary.Unread{})
				same(t, "the past", h.runs(orchard), []string{"pear 1 failed"})

				h.mock.Mend(path)
				h.wait()

				same(t, "its parts, once mended", described(asks[boundary.Run](h, runAt("pear", "1"))),
					[]string{"pear 1: apple.compile failed, 1 of 5", "pear 1: apple.check notrun"})
			})
		})
	}
}

func TestARunThatVanishesWhileItGoesOnEndsAtItsLastOutput(t *testing.T) {
	for name, vanishes := range map[string]func(h *house){
		"while Souschef looks on": func(h *house) { h.mock.Hide("pear") },
		"while Souschef is off": func(h *house) {
			h.stop()
			h.mock.Hide("pear")
			h.start()
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				pear := h.bakes("pear", orchard)
				last := time.Now().UnixMilli()
				h.start()
				time.Sleep(5 * time.Minute)
				h.wait()

				vanishes(h)
				h.wait()

				s := h.watch("now")
				h.wait()
				same(t, "what goes on without the run", goingOn(s), []string(nil))
				same(t, "the past with it", h.runs(orchard), []string{"pear 1 unknown"})
				gone := asks[boundary.Run](h, runAt("pear", "1"))
				same(t, "its end", int64(gone.EndedAt), last)
				same(t, "its parts", described(gone), []string{"pear 1: apple.compile unknown, 1 of 5", "pear 1: apple.check notrun"})

				h.mock.Show("pear")
				pear.says(ends("lib", "compile"))
				h.wait()

				same(t, "what goes on once Jenkins has it again", goingOn(s), []string{"pear 1: apple.compile running, 2 of 5", "pear 1: apple.check waiting"})
				same(t, "the past once Jenkins has it again", h.runs(orchard), []string(nil))

				pear.run.End("ABORTED")
				h.wait()

				same(t, "the past once it has ended", h.runs(orchard), []string{"pear 1 stopped"})
			})
		})
	}
}

// Jenkins' summary can lack for a moment a stage that it has told of before, as it did in the second a run ended.
func TestAStageThatJenkinsTellsOfNoMoreStandsAsItDid(t *testing.T) {
	for name, c := range map[string]struct {
		ends func(b *baking)
		// says is Jenkins' word for the run.
		says, state string
		parts       []string
	}{
		"a build that passed": {func(*baking) {}, "SUCCESS", "passed",
			[]string{"pear 1: apple.compile passed, 2 of 5", "pear 1: apple.check notrun"}},
		"a build that failed by Jenkins' word alone": {func(b *baking) { b.run.Console.Fail(b.baker, 1) }, "FAILURE", "failed",
			[]string{"pear 1: apple.compile failed, 2 of 5", "pear 1: apple.check notrun"}},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				pear := h.bakes("pear", orchard)
				h.start()
				s := h.watch("now", "run:pear/1")
				pear.says(ends("lib", "compile"), closes)
				c.ends(pear)
				pear.run.Console.End(pear.compile)
				pear.run.Console.End(pear.lane)
				h.wait()
				same(t, "its parts while Jenkins tells of the stage", goingOn(s), c.parts)

				pear.run.Console.Omit(pear.compile)
				h.wait()
				same(t, "its parts while it goes on", goingOn(s), c.parts)

				pear.run.End(c.says)
				h.wait()
				same(t, "its parts on its page once it has ended", described(shown[boundary.Run](s, "run:pear/1")), c.parts)
				same(t, "the past", h.runs(orchard), []string{"pear 1 " + c.state})
			})
		})
	}
}

// The files of a run can be read later than its end, and then all of the run is read once more.
func TestAStoredStateIsNotLostToAStageThatJenkinsTellsOfNoMore(t *testing.T) {
	const records = "records/apple.tar.gz"
	inHouse(t, func(h *house) {
		pear := h.bakes("pear", orchard)
		pear.run.Keep(records, recorded("0.5", "1"))
		h.mock.Fail("/jenkins/job/pear/1/artifact/"+records, mock.Refuses)
		h.start()
		h.wait()
		pear.says(ends("lib", "compile"), closes)
		pear.run.End("SUCCESS")
		h.wait()
		const did = "kernel compile passed, lib compile passed"
		parts := []string{"pear 1: apple.compile passed, 2 of 5", "pear 1: apple.check notrun"}
		same(t, "its parts while its files cannot be read", described(asks[boundary.Run](h, runAt("pear", "1"))), parts)
		same(t, "what its build did while its files cannot be read", h.did("pear", "1", "apple.compile"), did+"; no load")

		pear.run.Console.Omit(pear.compile)
		h.mock.Mend("/jenkins/job/pear/1/artifact/" + records)
		h.wait()

		same(t, "what its build did once its files are read", h.did("pear", "1", "apple.compile"), did+"; processor 0.5")
		same(t, "its parts once its files are read", described(asks[boundary.Run](h, runAt("pear", "1"))), parts)
	})
}

func TestWhatWasOnWhenJenkinsLostTheRun(t *testing.T) {
	const file = "checks/test_a.py::"
	// Nobody read the rest of a build that was on, so what it made again is not known. One that had ended before counts.
	kernel := boundary.MadeAgain{Runs: 1, Software: []boundary.SoftwareMadeAgain{{Software: "kernel", Runs: 1}}}
	baked := slices.Concat(begins(), starts(1, 1, "kernel", "compile"), []string{ends("kernel", "compile"), closes})
	for name, c := range map[string]struct {
		build, tests []string
		state        string
		parts        []string
		again        boundary.MadeAgain
	}{
		"a build that had counted no step": {[]string{"+ just build"}, nil, "unknown",
			[]string{"pear 1: apple.compile unknown", "pear 1: apple.check notrun"}, boundary.MadeAgain{}},
		"a build in which a step had failed": {
			slices.Concat(begins(), starts(1, 2, "kernel", "compile"), []string{"NOTE: recipe kernel-1.0-r0: task do_compile: Failed"}), nil, "failed",
			[]string{"pear 1: apple.compile failed, 1 of 2", "pear 1: apple.check notrun"}, boundary.MadeAgain{},
		},
		"a test run in which nothing had failed": {baked, []string{file + "test_1 PASSED [ 50%]", file + "test_2 "}, "unknown",
			[]string{"pear 1: apple.compile passed, 1 of 1", "pear 1: apple.check unknown, test_1 passed, test_2 unfinished"}, kernel},
		"a test run in which a test had failed": {baked, []string{file + "test_1 FAILED [ 50%]", file + "test_2 "}, "failed",
			[]string{"pear 1: apple.compile passed, 1 of 1", "pear 1: apple.check failed, test_1 failed, test_2 unfinished"}, kernel},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				console := h.mock.Run("pear", orchard).Console
				console.Plan(bakePlan)
				lane := console.Branch("apple")
				console.Step(console.Stage(lane, "compile (apple)", "bigbox"), c.build...)
				if c.tests != nil {
					console.Step(console.Stage(lane, "check (apple)", "rig"),
						append([]string{"+ pytest -v checks", "===== test session starts =====", "collected 2 items"}, c.tests...)...)
				}
				h.start()
				h.wait()

				h.mock.Hide("pear")
				h.wait()

				same(t, "the past", h.runs(orchard), []string{"pear 1 " + c.state})
				same(t, "its parts", described(asks[boundary.Run](h, runAt("pear", "1"))), c.parts)
				same(t, "what was made again for that kind of machine", asks[boundary.MadeAgain](h, rebuiltAt(orchard, "apple")), c.again)
			})
		})
	}
}

// Its end is stored at once, but what it left is read later, and by then Jenkins can have deleted it.
func TestFilesThatGoBeforeTheEndOfTheirRunIsRead(t *testing.T) {
	inHouse(t, func(h *house) {
		pear := h.bakes("pear", orchard)
		pear.run.Console.Archive(pear.compile, "Archiving artifacts")
		pear.run.Keep(image, []byte("image"))
		h.start()
		h.wait()

		h.mock.Fail("/jenkins/job/pear/1", mock.Refuses)
		pear.run.End("ABORTED")
		h.wait()
		pear.run.DropFiles()
		h.mock.Mend("/jenkins/job/pear/1")
		h.wait()

		same(t, "the past", h.runs(orchard), []string{"pear 1 stopped"})
		same(t, "its log and files", h.kept("pear", "1"), "log kept, "+image+" deleted")
	})
}

// A run that ends must not wait for the ended ones before it that hang.
func TestARunThatEndsIsWholeWhileOthersHang(t *testing.T) {
	inHouse(t, func(h *house) {
		for range 5 {
			h.ended("clover", meadow, "SUCCESS")
		}
		h.mock.Fail("/jenkins/job/clover", mock.Hangs)
		h.start()
		pear := h.bakes("pear", orchard)
		h.wait()

		pear.run.Keep(image, []byte("image"))
		pear.run.Console.Fail(pear.baker, 1)
		pear.run.End("FAILURE")
		h.wait()

		same(t, "the past", h.runs(orchard), []string{"pear 1 failed"})
		same(t, "its parts", described(asks[boundary.Run](h, runAt("pear", "1"))), []string{"pear 1: apple.compile failed, 1 of 5", "pear 1: apple.check notrun"})
		same(t, "its log and files", h.kept("pear", "1"), "log kept, "+image+" kept")
		same(t, "its image", h.fetch(fileAt("pear", "1", image)).body, "image")
	})
}

// A pipeline need not ask for times in its log; then a line counts from when it arrived.
func TestWorkWithoutTimesInItsLogFallsSilent(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		run := h.mock.Run("pear", orchard)
		c := run.Console
		c.Untimed = true
		c.Plan(bakePlan)
		c.Step(c.Stage(c.Branch("apple"), "compile (apple)", "bigbox"), begins()...)
		s := h.watch("now")
		h.wait()
		first := goingOn(s)

		time.Sleep(quiet)
		h.wait()

		same(t, "at first", first, []string{"pear 1: apple.compile running", "pear 1: apple.check waiting"})
		same(t, "after 30 minutes", goingOn(s), []string{"pear 1: apple.compile running, silent", "pear 1: apple.check waiting"})
	})
}

func TestWhatNoScreenKeepsCurrentIsNothing(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		topics := []string{"", "other", "run:", "run:apple", "run:apple/9", "run:apple/x"}
		s := h.watch(topics...)
		h.wait()

		got := map[string]string{}
		for _, topic := range topics {
			got[topic] = s.raw(topic)
		}
		want := maps.Clone(got)
		for topic := range want {
			want[topic] = "null"
		}
		same(t, "what the stream says of them", got, want)
	})
}

func TestAMeasuredValueIsKeptWithItsRunAndRanked(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		run := h.mock.Run("apple", orchard)
		check := run.Console.Stage(run.Console.Branch("apple"), "check (apple)", "rig")
		run.Console.Step(check, "+ pytest -v checks", "===== test session starts =====", "collected 1 item", "checks/test_a.py::test_boot PASSED [100%]",
			"===== 1 passed in 2.00s =====")
		run.Report(mock.Suite{In: []int{check}, Cases: []mock.Case{{Class: "checks.test_a", Name: "test_boot", Status: "PASSED", Properties: map[string]string{
			"boot_time_s": "75", "boot_time_s_max": "60", "requirement": "SRS012",
		}}}})
		run.End("SUCCESS")
		h.wait()

		found := asks[boundary.Run](h, runAt("apple", "1"))

		same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})
		same(t, "what its test measured", found.Tests[0].Results[0].Values, []boundary.Value{{
			Name: "boot time", Value: 75, Unit: new("s"), Left: new(-0.25), Standing: new(boundary.StandingBeyond),
			Limits: []boundary.Limit{{Kind: boundary.LimitKindMax, Bound: 60, Requirement: new("SRS012"), Distance: -15}},
		}})

		insights := asks[boundary.Insights](h, insightsAt(orchard, "apple"))
		history := asks[boundary.TestHistory](h, testAt(orchard, "apple", "checks/test_a.py::test_boot"))

		if len(insights.Margins) != 1 || len(history.Values) != 1 || len(history.Values[0].Points) != 1 {
			h.t.Fatalf("insights %+v and history %+v, want the one value in each", insights, history)
		}
		same(t, "what is left of its limit", insights.Margins[0].Value, found.Tests[0].Results[0].Values[0])
		same(t, "the value in the history of its test", history.Values[0].Points[0].Value, &found.Tests[0].Results[0].Values[0])
		same(t, "latest results on its kind of machine", asks[[]boundary.LatestResult](h, latestAt(orchard, "apple")), []boundary.LatestResult{{
			Label: found.Tests[0].Label, Job: "apple", Run: "1", Part: "apple.check", At: int64(found.Tests[0].StartedAt),
			State: boundary.PartStatePassed, Passed: new(1), Failed: 0,
		}})
	})
}
