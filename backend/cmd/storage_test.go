package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// assertNotKept fails the test unless a screen says that figures cannot be kept, and why, without telling where the
// database is.
func (h *house) assertNotKept(s *screen, when string) {
	h.t.Helper()
	keeping := shown[boundary.Status](s, "status").Keeping
	if keeping.Ok || keeping.Error == nil || *keeping.Error == "" {
		h.t.Errorf("%s the screen does not say that figures cannot be kept: %s", when, s.raw("status"))
		return
	}
	at, err := url.Parse(h.database)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, secret := range []string{at.Hostname(), strings.TrimPrefix(at.Path, "/")} {
		if strings.Contains(*keeping.Error, secret) {
			h.t.Errorf("%s the screen tells %q of the address of the database: %s", when, secret, *keeping.Error)
		}
	}
}

func assertKept(s *screen, when string) {
	s.t.Helper()
	same(s.t, "whether figures are kept "+when, shown[boundary.Status](s, "status").Keeping, boundary.Keeping{Ok: true})
}

func TestFiguresThatCannotBeKept(t *testing.T) {
	for name, trouble := range test.Troubles {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.ended("clover", meadow, "SUCCESS")
				bigbox := h.mock.Machine("bigbox", "big")
				bigbox.Offline("Unplugged")
				h.start()
				h.bakes("plum", meadow) // it changes nothing that is stored
				run := h.mock.Run("apple", orchard)
				began := time.Now().UnixMilli()
				s := h.watch("status", "now")
				h.wait()
				assertKept(s, "before the trouble")
				addresses := slices.Sorted(maps.Keys(h.past()))

				back := trouble(h.t, h.database)
				c := run.Console
				c.Plan(placedPlan)
				lane := c.Branch("apple")
				compile := c.Stage(lane, "compile (apple)", "")
				h.wait()

				h.assertNotKept(s, "10 s after the build began to wait")
				waits := append([]string{"apple 1: apple.compile waiting", "apple 1: apple.check waiting"}, bakingAt("plum 1")...)
				same(t, "what goes on", goingOn(s), waits)
				time.Sleep(time.Hour)
				h.wait()
				h.assertNotKept(s, "an hour later")

				bigbox.Offline("")
				bigbox.Use(run)
				c.On(compile, "bigbox")
				run.Keep("records/apple.tar.gz", recorded("0.5", "1"))
				baker := c.Step(compile, mock.Bitbake(true)...)
				time.Sleep(time.Minute)
				c.Line(baker, "packed")
				check := c.Stage(lane, "check (apple)", "rig1")
				c.Step(check, "+ pytest -v checks", "===== test session starts =====", "collected 1 item", "checks/test_a.py::test_ok PASSED [100%]",
					"===== 1 passed in 2.00s =====")
				h.wait()
				live := own(goingOn(s), "apple 1")
				run.DropFiles()
				run.Report(mock.Suite{In: []int{check, lane}, Cases: []mock.Case{{Class: "checks.test_a", Name: "test_ok", Status: "PASSED", Seconds: 2}}})
				run.End("SUCCESS")
				h.ended("pear", orchard, "FAILURE")
				h.wait()

				h.assertNotKept(s, "once both runs have ended")
				status := http.StatusOK
				if name == "gone" {
					status = http.StatusServiceUnavailable
				}
				for _, address := range addresses {
					same(t, address+" during the trouble", h.status(address), status)
				}

				back()
				h.wait()

				assertKept(s, "once the storage is right again")
				same(t, "the past", h.runs(orchard), []string{"pear 1 failed", "apple 1 passed"})
				found := asks[boundary.Run](h, runAt("apple", "1"))
				same(t, "the parts of the first run, against what the screen showed", described(found), live)
				assertWaited(h.t, "what its build waited for", found.Builds[0].Waits, "machine, bigbox offline")
				same(t, "times of that wait", waitTimes(found.Builds[0].Waits), []int64{began, int64(found.Builds[0].StartedAt)})
				same(t, "what its build did", h.did("apple", "1", "apple.compile"), "lib package_setscene passed, kernel compile passed; processor 0.5")
				same(t, "how long its test took, by the report", found.Tests[0].Results[0].Ms, new(int64(2000)))
			})
		})
	}
}

func TestAnEndedRunThatCannotBeKept(t *testing.T) {
	for name, trouble := range test.Troubles {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.ended("pear", orchard, "SUCCESS")
				h.mock.Hide("pear")
				h.start()
				s := h.watch("status")
				h.wait()
				assertKept(s, "before the trouble")

				back := trouble(h.t, h.database)
				h.mock.Show("pear")
				h.wait()

				h.assertNotKept(s, "10 s after the run was found")

				back()
				h.wait()

				assertKept(s, "once the storage is right again")
				same(t, "the past", h.runs(orchard), []string{"pear 1 passed"})
			})
		})
	}
}

// readme gives the script that a command of the README runs inside the database's container. The command ends with the
// copy's file, before which stands the arrow given.
func readme(t *testing.T, arrow string) string {
	t.Helper()
	return inFile(t, "../../README.md", `exec -T db sh -c '([^']*)' `+arrow+` souschef\.dump`)
}

// inFile is what the group of a pattern holds at its only place in a file.
func inFile(t *testing.T, name, pattern string) string {
	t.Helper()
	text, err := os.ReadFile(name) // #nosec G304 -- a file of this repository
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(pattern).FindAllSubmatch(text, -1)
	if len(found) != 1 {
		t.Fatalf("%s has %d places like %s, want one", name, len(found), pattern)
	}
	return string(found[0][1])
}

// inContainer runs a script in a container of the database's image, with the settings that the database's own container
// has; its tools reach the server of the tests. It gives what the script writes.
func (h *house) inContainer(script string, in []byte) ([]byte, error) {
	h.t.Helper()
	at, err := url.Parse(h.database)
	if err != nil {
		h.t.Fatal(err)
	}
	image := inFile(h.t, "../../deploy/docker-compose.yaml", `image: (postgres:\S+)`)
	tool := exec.CommandContext(context.WithoutCancel(h.t.Context()), "docker", "run", "--rm", "-i", "--network", "host", "-e", "PGHOST="+at.Hostname(), "-e", "PGPORT="+at.Port(),
		"-e", "POSTGRES_USER="+at.User.Username(), "-e", "POSTGRES_DB="+strings.TrimPrefix(at.Path, "/"), image, "sh", "-c", script) // #nosec G204 -- the scripts are this repository's
	tool.Stdin = bytes.NewReader(in)
	out, err := tool.Output()
	if failed, ok := errors.AsType[*exec.ExitError](err); ok {
		err = fmt.Errorf("%w: %s", err, failed.Stderr)
	}
	return out, err
}

func (h *house) mustInContainer(script string, in []byte) []byte {
	h.t.Helper()
	out, err := h.inContainer(script, in)
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// copied is a Souschef that is stopped, with a copy made while it took in a run.
type copied struct {
	*house
	dump []byte
	// later is a run that was recorded after the copy.
	later *mock.Run
	// atCopy is the past when the copy was made, and atStop when Souschef was stopped.
	atCopy, atStop map[string]string
}

func inCopiedHouse(t *testing.T, tell func(c *copied)) {
	t.Helper()
	inHouse(t, func(h *house) {
		const third = "/jenkins/job/apple/3"
		c := &copied{house: h}
		gone := h.whole("apple", orchard)
		h.ended("clover", meadow, "SUCCESS")
		h.start()
		h.whole("apple", orchard)
		h.wait()
		gone.Delete()
		h.mock.Fail(third, mock.Hangs)
		h.whole("apple", orchard)
		h.wait()
		h.signIn() // the one from the start has run out
		if run := asks[boundary.Run](h, runAt("apple", "3")); len(run.Builds) > 0 {
			h.t.Fatalf("the third run has been taken in: %+v", run)
		}

		c.dump, c.atCopy = h.mustInContainer(readme(h.t, ">"), nil), h.past()

		h.mock.Mend(third)
		c.later = h.whole("apple", orchard)
		h.wait()
		c.atStop = h.past()
		h.stop()
		// A copy that is not put back whole can leave its own database behind.
		h.t.Cleanup(func() { h.mustInContainer(`dropdb --if-exists -U "$POSTGRES_USER" putback`, nil) })
		tell(c)
	})
}

func TestACopyThatIsPutBack(t *testing.T) {
	for name, lost := range map[string]string{
		"after the database was lost":      `dropdb -U "$POSTGRES_USER" "$POSTGRES_DB"`,
		"in the place of a newer database": `psql -U "$POSTGRES_USER" "$POSTGRES_DB" -c "CREATE TABLE later (run bigint REFERENCES run)"`,
	} {
		t.Run(name, func(t *testing.T) {
			inCopiedHouse(t, func(c *copied) {
				c.mustInContainer(lost, nil)
				c.mock.Fail("/jenkins", mock.Refuses)

				c.mustInContainer(readme(c.t, "<"), c.dump)
				c.start()
				c.wait()

				same(t, "the past, against the one when the copy was made", c.past(), c.atCopy)

				c.mock.Mend("/jenkins")
				c.wait()
				before := c.past()
				c.later.Delete()
				c.wait()

				same(t, "the past without the run that was recorded after the copy, against the one with it", c.past(), before)
				same(t, "the runs once Jenkins is back", c.runs(orchard), []string{"apple 4 failed", "apple 3 failed", "apple 2 failed", "apple 1 failed"})
				same(t, "number of parts of the run that was recorded after the copy", len(described(asks[boundary.Run](c.house, runAt("apple", "4")))), 2)
			})
		})
	}
}

func TestACopyThatIsCutShortCostsNoFigure(t *testing.T) {
	inCopiedHouse(t, func(c *copied) {
		c.mock.Fail("/jenkins", mock.Refuses)

		// A copy begins with the list of what it holds and ends with the figures, so that only some of these are missing.
		_, err := c.inContainer(readme(c.t, "<"), c.dump[:len(c.dump)-200])
		c.start()
		c.wait()

		if _, failed := errors.AsType[*exec.ExitError](err); !failed {
			t.Errorf("putting the copy that is cut short back gives %v, want that the command fails", err)
		}
		same(t, "the past, against the one before", c.past(), c.atStop)
	})
}

// The mock clock stands still while the database is asked something, so this takes real time.
func TestADatabaseThatHangs(t *testing.T) {
	t.Parallel()
	h := newHouse(t, mock.Empty())
	h.mock.Run("clover", meadow).End("SUCCESS")
	run := h.mock.Run("apple", orchard)
	h.start()
	clover := runAt("clover", "1")
	h.soon("the ended run is in the history", func() bool { return h.status(clover) == http.StatusOK })
	// The page of a past run is open too: its topic is read from the storage.
	s := h.watch("run:clover/1", "status")
	h.soon("the screen shows both", func() bool { return s.raw("run:clover/1") != "" && s.raw("status") != "" })
	assertKept(s, "before the trouble")

	back := test.Locked(t, h.database)
	run.End("SUCCESS")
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
	h.assertNotKept(s, "while the database hangs")

	got := <-answered
	same(t, "answer to a question about the past", []any{got.status, got.err}, []any{http.StatusServiceUnavailable, nil})
	if got.took < 10*time.Second || got.took > 15*time.Second {
		t.Errorf("the answer took %v, want 10 to 15 s", got.took)
	}

	back()
	h.soon("the screen says that figures are kept again", func() bool { return shown[boundary.Status](s, "status").Keeping.Ok })
	same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})
}

func TestAStoredWaitAndAStorageThatGoesBeforeItIsRead(t *testing.T) {
	const first, second, third = "machine, bigbox used by pear 1 apple.compile", "machine, bigbox offline", "machine, bigbox used by plum 1 -"
	taken := func(h *house, bigbox *mock.Machine) {
		h.mock.Fail("/jenkins/job/plum/1", mock.Refuses)
		bigbox.Offline("")
		bigbox.Use(h.mock.Run("plum", meadow))
	}
	for name, c := range map[string]struct {
		// before is what happens to the machine before the run is seen again, and after what happens then.
		before, after func(h *house, bigbox *mock.Machine, starts func())
		want          []string
	}{
		"the wait is over after the run is seen again": {
			func(*house, *mock.Machine, func()) {}, func(_ *house, _ *mock.Machine, starts func()) { starts() }, []string{first, second},
		},
		"the wait is over before the run is seen again": {
			func(_ *house, _ *mock.Machine, starts func()) { starts() }, func(*house, *mock.Machine, func()) {}, []string{first, second},
		},
		"something else holds the build when the run is seen again": {
			func(h *house, bigbox *mock.Machine, _ func()) { taken(h, bigbox) }, func(_ *house, _ *mock.Machine, starts func()) { starts() },
			[]string{first, second, third},
		},
		"something else holds the build once the run is seen again": {
			func(*house, *mock.Machine, func()) {}, func(h *house, bigbox *mock.Machine, starts func()) {
				taken(h, bigbox)
				h.wait()
				starts()
			}, []string{first, second, third},
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				bigbox := h.mock.Machine("bigbox", "big")
				bigbox.Use(h.bakes("pear", meadow).run)
				run := h.mock.Run("apple", orchard)
				console := run.Console
				console.Plan(placedPlan)
				compile := console.Stage(console.Branch("apple"), "compile (apple)", "")
				h.start()
				h.wait()
				bigbox.Free()
				bigbox.Offline("Unplugged")
				h.wait()
				stored := asks[boundary.Run](h, runAt("apple", "1")).Builds[0].Waits
				assertWaited(h.t, "what the build waited for before the stop", stored, first, second)
				h.stop()
				time.Sleep(time.Minute)

				// While Jenkins hangs, Souschef asks the storage for nothing, so it is gone before anything is read.
				h.mock.Fail("/jenkins", mock.Hangs)
				h.start()
				back := test.Gone(h.t, h.database)
				starts := func() {
					bigbox.Offline("")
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

				build := asks[boundary.Run](h, runAt("apple", "1")).Builds[0]
				assertWaited(h.t, "what the build has waited for", build.Waits, c.want...)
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
