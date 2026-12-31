package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

const (
	orchard = "https://git.example/group/orchard.git"
	meadow  = "git@git.example:meadow"
)

// house is a whole Souschef in front of a mock Jenkins and bakery. In a synctest bubble all of it runs on the mock
// clock, and only its database is reached over a real socket.
type house struct {
	t        *testing.T
	mock     *mock.Mock
	database string
	env      map[string]string
	// over is how Souschef reaches the mock, and still waits until nothing moves any more.
	over  http.RoundTripper
	still func()
	// at is where the browser finds Souschef.
	at      string
	browser *http.Client
	stop    func()
}

// inHouse runs a test in a bubble, with a mock that holds nothing and a Souschef that is not started yet.
func inHouse(t *testing.T, tell func(h *house)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		h := newHouse(t, mock.Empty())
		h.still = synctest.Wait
		tell(h)
	})
}

func newHouse(t *testing.T, upstreams *mock.Mock) *house {
	t.Helper()
	up := httptest.NewTestServer(t, upstreams)
	h := &house{t: t, mock: upstreams, database: test.Database(t), over: up.Client().Transport, still: func() {}, stop: func() {}}
	h.env = map[string]string{
		"JENKINS_URL": "http://upstream.example.com/jenkins", "JENKINS_USER": "reader", "JENKINS_PASSWORD": "secret",
		"BAKERY_URL": "http://upstream.example.com/bakery", "BAKERY_ORG": "org", "SOUSCHEF_DEV_LOGIN": "1", "DB_URL": h.database,
	}
	t.Cleanup(func() { h.stop() })
	return h
}

// start starts Souschef on the house's database and signs the browser in.
func (h *house) start() {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	handler, end, err := assemble(ctx, func(name string) string { return h.env[name] }, h.t.TempDir(), h.over)
	if err != nil {
		cancel()
		h.t.Fatal(err)
	}
	server := httptest.NewTestServer(h.t, handler)
	h.at, h.browser = "http://souschef.example.com", server.Client()
	h.stop = func() {
		cancel()
		server.Close()
		end()
		h.stop = func() {}
	}
	h.signIn()
}

func (h *house) signIn() {
	h.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.browser.Jar = jar
	res, err := h.browser.PostForm(h.at+"/auth/no-password", nil)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		h.t.Fatal(err)
	}
	if at, err := url.Parse(h.at); err != nil || len(jar.Cookies(at)) == 0 {
		h.t.Fatalf("the browser is not signed in: %v", err)
	}
}

// wait lets the stated 10 s pass, and then all that they set going.
func (h *house) wait() {
	time.Sleep(10 * time.Second)
	h.still()
}

func (h *house) get(address string) (status int, body string) {
	h.t.Helper()
	res, err := h.browser.Get(h.at + address)
	if err != nil {
		h.t.Fatal(err)
	}
	text, err := io.ReadAll(res.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		h.t.Fatal(err)
	}
	return res.StatusCode, string(text)
}

func (h *house) status(address string) int {
	h.t.Helper()
	status, _ := h.get(address)
	return status
}

// asks gives the answer at an address, and fails the test unless it is 200.
func asks[T any](h *house, address string) T {
	h.t.Helper()
	status, body := h.get(address)
	var out T
	if err := json.Unmarshal([]byte(body), &out); err != nil || status != http.StatusOK {
		h.t.Fatalf("%s: %d %s", address, status, body)
	}
	return out
}

func buildsAt(project, machine, before string) string {
	return "/api/projects/" + url.PathEscape(project) + "/machines/" + url.PathEscape(machine) + "/builds/" + before
}

// builds gives each page of the past builds of a project, with its address, the newest first.
func (h *house) builds(p boundary.ProjectEntry) iter.Seq2[string, boundary.BuildRows] {
	return func(yield func(string, boundary.BuildRows) bool) {
		h.t.Helper()
		for _, m := range p.Machines {
			for before := new("0"); before != nil; {
				address := buildsAt(p.Project, m.Machine, *before)
				page := asks[boundary.BuildRows](h, address)
				if !yield(address, page) {
					return
				}
				before = page.Next
			}
		}
	}
}

// runs lists the past runs of a project as "<job> <run> <state>", the newest first.
func (h *house) runs(project string) []string {
	h.t.Helper()
	var out []string
	for _, p := range asks[[]boundary.ProjectEntry](h, "/api/projects") {
		if p.Project != project {
			continue
		}
		for _, page := range h.builds(p) {
			out = append(out, said(page.Rows)...)
		}
	}
	return out
}

func said(rows []boundary.BuildRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s %s %s", r.Job, r.Run, r.State))
	}
	return out
}

// past is every address about the past, found by following the names in the answers, with its answer.
func (h *house) past() map[string]string {
	h.t.Helper()
	_, projects := h.get("/api/projects")
	out := map[string]string{"/api/projects": projects}
	for _, p := range asks[[]boundary.ProjectEntry](h, "/api/projects") {
		for address := range h.builds(p) {
			_, out[address] = h.get(address)
		}
	}
	return out
}

// undisturbed is the past of a second Souschef, on a database of its own, that reads the same Jenkins now.
func (h *house) undisturbed() map[string]string {
	h.t.Helper()
	other := newHouse(h.t, h.mock)
	other.still = h.still
	other.start()
	defer other.stop()
	other.wait()
	return other.past()
}

// ended is a run that starts now and ends an hour later.
func (h *house) ended(job, source, result string) *mock.Run {
	run := h.mock.Run(job, source)
	time.Sleep(time.Hour)
	run.End(result)
	return run
}

func TestEveryPastRunIsListedUnderItsProject(t *testing.T) {
	inHouse(t, func(h *house) {
		h.ended("apple", "", "FAILURE") // before it had fetched the source
		h.ended("pear", "https://reader:secret@git.example/group/orchard.git", "ABORTED")
		h.ended("fields/clover", meadow, "SUCCESS")
		h.ended("apple", orchard, "SUCCESS")
		h.ended("tidy", "", "SUCCESS")
		h.mock.Run("pear", orchard)

		h.start()
		h.wait()

		names := map[string]string{}
		for _, p := range asks[[]boundary.ProjectEntry](h, "/api/projects") {
			names[p.Project] = p.Name
		}
		same(t, "projects and their names", names, map[string]string{
			orchard: "orchard", meadow: "meadow", "tidy": "tidy",
		})
		same(t, "runs of two jobs with one source", h.runs(orchard), []string{"apple 2 passed", "pear 1 stopped", "apple 1 failed"})
		same(t, "runs of a job in a folder", h.runs(meadow), []string{"fields/clover 1 passed"})
		same(t, "runs of a job without a source", h.runs("tidy"), []string{"tidy 1 passed"})
		for address, answer := range h.past() {
			if strings.Contains(answer, "secret") {
				t.Errorf("%s tells the password of the source: %s", address, answer)
			}
		}
	})
}

func TestAJobWithMoreRunsThanAPageHoldsLosesNone(t *testing.T) {
	inHouse(t, func(h *house) {
		var want []string
		for n := range 101 {
			h.ended("apple", orchard, "SUCCESS")
			want = append(want, fmt.Sprintf("apple %d passed", n+1))
		}
		slices.Reverse(want)

		h.start()
		h.wait()

		first := asks[boundary.BuildRows](h, buildsAt(orchard, "-", "0"))
		same(t, "first page", said(first.Rows), want[:100])
		if first.Next == nil {
			t.Fatal("the first page names no next one, though a run is left")
		}
		last := asks[boundary.BuildRows](h, buildsAt(orchard, "-", *first.Next))
		same(t, "next page", said(last.Rows), want[100:])
		if last.Next != nil {
			t.Errorf("the last page names a next one: %q", *last.Next)
		}
		for what, address := range map[string]string{
			"a project nobody knows":           buildsAt("nobody", "-", "0"),
			"a project no database can name":   buildsAt("\x00", "-", "0"),
			"a kind of machine nobody knows":   buildsAt(orchard, "nobody", "0"),
			"a place in the list that is none": buildsAt(orchard, "-", "9999999999999.x.apple"),
		} {
			same(t, "status of the page of "+what, h.status(address), http.StatusNotFound)
		}
	})
}

func TestARunThatCannotBeReadIsListedAndTheOthersAreWhole(t *testing.T) {
	for name, how := range map[string]mock.How{"Jenkins refuses it": mock.Refuses, "Jenkins hangs": mock.Hangs} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.ended("apple", orchard, "SUCCESS")
				h.ended("clover", meadow, "FAILURE")
				h.ended("pear", orchard, "ABORTED")
				h.mock.Fail("/jenkins/job/clover/1", how)

				h.start()
				h.wait()

				same(t, "runs under the name of the job that cannot be read", h.runs("clover"), []string{"clover 1 failed"})
				same(t, "runs of the other jobs", h.runs(orchard), []string{"pear 1 stopped", "apple 1 passed"})

				h.mock.Mend("/jenkins/job/clover/1")
				h.wait()

				same(t, "runs under the source, once mended", h.runs(meadow), []string{"clover 1 failed"})
				same(t, "runs left under the name of the job, once mended", h.runs("clover"), []string(nil))
			})
		})
	}
}

func TestTheFiguresStay(t *testing.T) {
	for name, disturb := range map[string]func(h *house, runs []*mock.Run){
		"Souschef starts again while Jenkins is off": func(h *house, _ []*mock.Run) {
			h.stop()
			h.mock.Fail("/jenkins", mock.Refuses)
			h.start()
		},
		"Jenkins deletes runs that nobody has looked at": func(_ *house, runs []*mock.Run) {
			runs[0].Delete()
			runs[1].Delete()
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				runs := []*mock.Run{
					h.ended("apple", orchard, "FAILURE"), h.ended("clover", meadow, "SUCCESS"), h.ended("apple", orchard, "ABORTED"),
				}
				h.start()
				h.wait()
				before := h.undisturbed()

				disturb(h, runs)
				h.wait()

				same(t, "the past", h.past(), before)
			})
		})
	}
}

func TestARunThatGoesBeforeItCouldBeReadStaysListed(t *testing.T) {
	inHouse(t, func(h *house) {
		const details = "/jenkins/job/apple/1"
		run := h.ended("apple", orchard, "FAILURE")
		h.mock.Fail(details, mock.Refuses)
		h.start()
		h.wait()

		run.Delete()
		h.mock.Mend(details)
		h.wait()
		asked := h.mock.Asked(details)
		h.wait()

		same(t, "runs under the name of the job", h.runs("apple"), []string{"apple 1 failed"})
		same(t, "how often Jenkins was asked for a run it no longer has", h.mock.Asked(details), asked)
	})
}

func TestTheStorageGoesAwayAndComesBack(t *testing.T) {
	inHouse(t, func(h *house) {
		h.ended("apple", orchard, "SUCCESS")
		h.start()
		h.wait()
		addresses := slices.Sorted(maps.Keys(h.past()))

		back := test.Gone(t, h.database)
		h.ended("apple", orchard, "FAILURE")
		h.wait()

		for _, address := range addresses {
			same(t, address+" while the storage is gone", h.status(address), http.StatusServiceUnavailable)
		}

		back()
		h.wait()

		same(t, "runs once the storage is back", h.runs(orchard), []string{"apple 2 failed", "apple 1 passed"})
	})
}

func TestTheStorageGoesWhileRunsAreRead(t *testing.T) {
	for name, answered := range map[string]bool{"the run is then read": true, "Jenkins never answers": false} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				const older = "/jenkins/job/apple/1"
				h.ended("apple", orchard, "FAILURE")
				h.ended("clover", meadow, "SUCCESS")
				h.mock.Fail(older, mock.Hangs)
				h.start()
				synctest.Wait()
				if h.mock.Asked(older) == 0 {
					t.Fatal("the older run is not being read")
				}

				back := test.Gone(t, h.database)
				if answered {
					h.mock.Mend(older)
				}
				h.wait()
				back()
				if !answered {
					h.mock.Mend(older)
				}
				h.wait()

				same(t, "runs of the older run's source", h.runs(orchard), []string{"apple 1 failed"})
				same(t, "runs of the other's source", h.runs(meadow), []string{"clover 1 passed"})
			})
		})
	}
}

// itself, when it is set, makes the test's program run Souschef in place of the tests.
const itself = "SOUSCHEF_TEST_RUNS_ITSELF"

func TestMain(m *testing.M) {
	if os.Getenv(itself) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// process starts Souschef as a program of its own, on the house's database, and signs the browser in.
func (h *house) process() *exec.Cmd {
	h.t.Helper()
	listen := freePort(h.t)
	program := exec.CommandContext(h.t.Context(), os.Args[0], "-listen", listen, "-pages", h.t.TempDir()) // #nosec G204 G702 -- the test's own program
	program.Env = append(os.Environ(), itself+"=1")
	for name, value := range h.env {
		program.Env = append(program.Env, name+"="+value)
	}
	program.Stderr = h.t.Output()
	if err := program.Start(); err != nil {
		h.t.Fatal(err)
	}
	h.at, h.browser = "http://"+listen, &http.Client{}
	waitUntilItAnswers(h.t, h.at)
	h.signIn()
	return program
}

// untilAskedAgain waits, at most the stated 10 s, until the mock is asked once more for something below a path.
func (h *house) untilAskedAgain(path string) {
	h.t.Helper()
	asked := h.mock.Asked(path)
	for range 10_000 {
		if h.mock.Asked(path) > asked {
			return
		}
		time.Sleep(time.Millisecond)
	}
	h.t.Fatalf("nothing asked for %s", path)
}

func kill(t *testing.T, program *exec.Cmd) {
	t.Helper()
	if err := program.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := program.Wait(); err == nil {
		t.Fatal("Souschef ended by itself before it was killed")
	}
}

func TestSouschefIsKilledWhileItTakesInARun(t *testing.T) {
	h := newHouse(t, mock.Empty())
	up := httptest.NewServer(h.mock)
	t.Cleanup(up.Close)
	var runs []*mock.Run
	for _, result := range []string{"FAILURE", "SUCCESS", "ABORTED"} {
		run := h.mock.Run("apple", orchard)
		run.End(result)
		runs = append(runs, run)
	}
	before := h.undisturbed()
	h.env["JENKINS_URL"], h.env["BAKERY_URL"] = up.URL+"/jenkins", up.URL+"/bakery"

	const third = "/jenkins/job/apple/3"
	h.mock.Fail(third, mock.Hangs)
	program := h.process()
	h.wait()
	runs[0].Delete()
	h.untilAskedAgain(third)
	kill(t, program)
	h.mock.Mend(third)
	program = h.process()
	h.wait()

	same(t, "the past", h.past(), before)
	kill(t, program)
}
