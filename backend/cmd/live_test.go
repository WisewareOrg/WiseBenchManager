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
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// quiet is how long a part writes nothing until it stands out.
const quiet = 30 * time.Minute

// screen is an open page that nobody touches: what its stream has sent last of each topic.
type screen struct {
	t      *testing.T
	mu     sync.Mutex
	latest map[string]json.RawMessage
	// leave mock.Closes the screen.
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
	h.screens = append(h.screens, s)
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

func TestARunFromItsStartToItsEndOnAScreenNobodyTouches(t *testing.T) {
	inHouse(t, func(h *house) {
		const file = "checks/test_a.py::"
		h.mock.Whole("apple", orchard)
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
				run.Console.Plan(mock.BakePlan)
				lane = run.Console.Branch("apple")
				compile = run.Console.Stage(lane, "compile (apple)", "bigbox")
			}, []string{"apple 2: apple.compile running", waits}},
			{"a step without a number", func() {
				baker = run.Console.Step(compile, mock.Begins()...)
				bakes("NOTE: recipe tool-1.0-r0: task do_fetch: Started")
			}, []string{"apple 2: apple.compile running, on tool fetch", waits}},
			{"the first step that has a number", func() {
				bakes(mock.TaskEnds("tool", "fetch"))
				bakes(mock.TaskStarts(1, 5, "kernel", "compile")...)
			}, []string{"apple 2: apple.compile running, 0 of 5, on kernel compile", waits}},
			{"three steps at once", func() {
				bakes(mock.TaskStarts(2, 5, "lib", "compile")...)
				bakes(mock.TaskStarts(3, 5, "app", "compile")...)
			}, []string{"apple 2: apple.compile running, 0 of 5, on app compile, on kernel compile, on lib compile", waits}},
			{"other steps", func() {
				bakes(mock.TaskEnds("kernel", "compile"), mock.TaskEnds("lib", "compile"))
				bakes(mock.TaskStarts(4, 5, "image", "rootfs")...)
			}, []string{"apple 2: apple.compile running, 2 of 5, on app compile, on image rootfs", waits}},
			{"all steps but one are done", func() {
				bakes(mock.TaskEnds("app", "compile"), mock.TaskEnds("image", "rootfs"))
				bakes(mock.TaskStarts(5, 5, "image", "pack")...)
			}, []string{"apple 2: apple.compile running, 4 of 5, on image pack", waits}},
			{"the last step is done", func() { bakes(mock.TaskEnds("image", "pack"), mock.Closes) },
				[]string{"apple 2: apple.compile running, 5 of 5", waits}},
			{"a second call that has no number yet", func() { bakes(mock.Begins()...) },
				[]string{"apple 2: apple.compile running, 5 of 5", waits}},
			{"its first number", func() { bakes(mock.TaskStarts(1, 3, "debug", "rootfs")...) },
				[]string{"apple 2: apple.compile running, 5 of 8, on debug rootfs", waits}},
			{"the build has written nothing for a second less than 30 minutes", func() { time.Sleep(quiet - 21*time.Second) },
				[]string{"apple 2: apple.compile running, 5 of 8, on debug rootfs", waits}},
			{"the build has written nothing for 30 minutes", func() {},
				[]string{"apple 2: apple.compile running, silent, 5 of 8, on debug rootfs", waits}},
			{"the build passes", func() {
				bakes(mock.TaskEnds("debug", "rootfs"), mock.Closes)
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
				h.mock.Bakes("pear", orchard)
			}, append([]string{
				"apple 2: apple.compile passed, 6 of 8",
				"apple 2: apple.check running, test_2 failed, test_3 error, test_1 passed, test_4 skipped, test_5 running",
			}, test.BakingAt("pear 1")...)},
			{"the test run fails", func() {
				tests("PASSED [100%]")
				tests("===== 1 failed, 2 passed, 1 skipped, 1 error in 9.00s =====")
				run.Console.Fail(session, 1)
				run.Console.End(check)
			}, append([]string{
				"apple 2: apple.compile passed, 6 of 8",
				"apple 2: apple.check failed, test_2 failed, test_3 error, test_1 passed, test_4 skipped, test_5 passed",
			}, test.BakingAt("pear 1")...)},
		} {
			moment.happens()
			h.wait()

			same(t, "what goes on: "+moment.name, test.GoingOn(shown[boundary.Now](s, "now")), moment.want)
			if run != nil {
				same(t, "the page of the run: "+moment.name, test.Described(shown[boundary.Run](s, "run:apple/2")), test.Own(moment.want, "apple 2"))
				same(t, "the past: "+moment.name, h.runs(orchard), []string{"apple 1 failed"})
			}
		}

		run.End("FAILURE")
		h.wait()

		same(t, "what goes on once the run has ended", test.GoingOn(shown[boundary.Now](s, "now")), test.BakingAt("pear 1"))
		ended := shown[boundary.Run](s, "run:apple/2")
		same(t, "state of the run on its page", ended.State, boundary.PartStateFailed)
		same(t, "its parts on its page", test.Described(ended), []string{
			"apple 2: apple.compile passed, 6 of 8",
			"apple 2: apple.check failed, test_2 failed, test_3 error, test_1 passed, test_4 skipped, test_5 passed",
		})
		same(t, "the past", h.runs(orchard), []string{"apple 2 failed", "apple 1 failed"})
		if now := shown[boundary.Status](s, "status").History; now <= history {
			t.Errorf("a page of the past is not told of the run that ended: history was %d and is %d", history, now)
		}
	})
}

// A run that ends must not wait for the ended ones before it that hang.
func TestARunThatEndsIsWholeWhileOthersHang(t *testing.T) {
	inHouse(t, func(h *house) {
		for range 5 {
			h.mock.Ended("clover", meadow, "SUCCESS")
		}
		h.mock.Fail("/jenkins/job/clover", mock.Hangs)
		h.start()
		pear := h.mock.Bakes("pear", orchard)
		h.wait()

		pear.Keep(image, []byte("image"))
		pear.Console.Fail(pear.Baker, 1)
		pear.End("FAILURE")
		h.wait()

		same(t, "the past", h.runs(orchard), []string{"pear 1 failed"})
		same(t, "its parts", test.Described(asks[boundary.Run](h, runAt("pear", "1"))), []string{"pear 1: apple.compile failed, 1 of 5", "pear 1: apple.check notrun"})
		same(t, "its log and files", test.Kept(asks[boundary.Run](h, runAt("pear", "1"))), "log kept, "+image+" kept")
		same(t, "its image", h.fetch(fileAt("pear", "1", image)).body, "image")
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

func TestWhatABuildDidIsKeptAsSoonAsItEnds(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		records := mock.Recorded("0.5", "1")
		b := h.mock.Bakes("apple", orchard)
		h.wait()
		at := buildAt("apple", "1", "apple.compile")
		same(t, "status while the build goes on", h.status(at), http.StatusNotFound)

		b.Says(mock.TaskEnds("lib", "compile"), mock.Closes)
		b.Console.End(b.Compile)
		h.wait()

		const steps = "kernel compile passed, lib compile passed"
		same(t, "what the build did, before its archive is there", test.Did(asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.compile"))), steps+"; no load")

		b.Keep("records/apple.tar.gz", records)
		h.wait()

		const all = steps + "; processor 0.5"
		same(t, "what the build did, while its run goes on", test.Did(asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.compile"))), all)
		same(t, "its layers, while its run goes on", asks[boundary.BuildDetail](h, at).Layers, []boundary.ProductLayers{{Product: "Compile", Count: new(1)}})
		same(t, "status of a test run that has not started", h.status(buildAt("apple", "1", "apple.check")), http.StatusNotFound)

		b.DropFiles()
		h.stop()
		h.start()
		h.wait()

		same(t, "what the build did, after a restart and without its archive", test.Did(asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.compile"))), all)

		b.End("SUCCESS")
		h.wait()

		same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})
		same(t, "what the build did, once its run has ended", test.Did(asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.compile"))), all)
	})
}

func TestTwoBuildsInOneRun(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		b := mock.Bake{Again: []string{"flour", "cake"}, End: mock.Passes, Versions: map[string]string{"flour": "1"}}
		run := h.mock.Run("apple", orchard)
		run.Console.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"again","kind":"build"}]}]}`)
		lane := run.Console.Branch("apple")
		first := run.Kneads(lane, "compile", b)
		h.wait()
		at := needsAt("apple", "1", "apple.compile")
		same(t, "status of the dependencies while the build goes on", h.status(at), http.StatusNotFound)

		first()
		run.Keep("records/apple.tar.gz", mock.Packed(b.Signatures()))
		second := run.Kneads(lane, "again", b)
		h.wait()

		graph := boundary.Graph{Software: []string{"cake", "flour", "plate"}, Needs: [][]int{{0, 1}}}
		same(t, "dependencies of the first build, while the run goes on", asks[boundary.Graph](h, at), graph)

		second()
		run.Keep("records/apple~2.tar.gz", mock.Packed(b.Signatures()))
		run.End("SUCCESS")
		h.wait()

		same(t, "the first build", test.Why(asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.compile"))), map[string]string{"flour": test.NotKnown, "cake": test.NotKnown})
		var again []string
		for _, r := range asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.again")).Rebuilt {
			again = append(again, fmt.Sprintf("%s, gone from the caches: %t", r.Software, r.NotHeld))
		}
		slices.Sort(again)
		same(t, "the second build", again, []string{"cake, gone from the caches: true", "flour, gone from the caches: true"})
		same(t, "dependencies of the first build, once the run has ended", asks[boundary.Graph](h, at), graph)
	})
}

const (
	oddFile = "lib-1.0-r0 do_package: odd file"
	hotOven = "the oven is <hot> & loud"
)

func TestWarningsComeInOnAScreenNobodyTouches(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		apple := h.mock.Bakes("apple", orchard)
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
			apple.Says(moment.says...)
			h.wait()

			same(t, moment.name, test.Warned(t, shown[boundary.Run](s, "run:apple/1")), moment.want)
		}

		apple.Says(mock.TaskEnds("lib", "compile"), mock.Closes)
		apple.End("SUCCESS")
		h.wait()
		h.stop()
		h.mock.Fail("/jenkins", mock.Refuses)
		h.start()
		h.wait()

		same(t, "the past run, after a restart without Jenkins", test.Warned(t, asks[boundary.Run](h, runAt("apple", "1"))), []string{"2 " + oddFile, "1 " + hotOven})
	})
}
