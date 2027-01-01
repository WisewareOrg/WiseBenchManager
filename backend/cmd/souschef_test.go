package main

import (
	"cmp"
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
	"path/filepath"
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
	orchard = mock.Orchard
	meadow  = mock.Meadow
	image   = mock.Image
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
	// screens are those that were opened since the start.
	screens []*screen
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
	h.open()
	h.signIn()
}

// open starts Souschef on the house's database, for a browser that has no cookies yet.
func (h *house) open() {
	h.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	pages := h.t.TempDir()
	if err := os.WriteFile(filepath.Join(pages, "index.html"), []byte("the pages"), 0o600); err != nil {
		h.t.Fatal(err)
	}
	handler, end, err := assemble(ctx, func(name string) string { return h.env[name] }, pages, h.over)
	if err != nil {
		cancel()
		h.t.Fatal(err)
	}
	server := httptest.NewTestServer(h.t, handler)
	h.at, h.browser = "http://souschef.example.com", server.Client()
	h.stop = func() {
		// The streams end with the program.
		for _, s := range h.screens {
			s.leave()
		}
		h.screens = nil
		cancel()
		server.Close()
		end()
		h.stop = func() {}
	}
}

// newJar makes the browser one that has no cookies.
func (h *house) newJar() {
	h.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.browser.Jar = jar
}

func (h *house) signIn() {
	h.t.Helper()
	h.newJar()
	h.post("/auth/no-password")
	if len(h.cookies()) == 0 {
		h.t.Fatal("the browser is not signed in")
	}
}

func (h *house) signOut() {
	h.t.Helper()
	h.post("/auth/logout")
}

// cookies are those of the browser, by which Souschef knows it.
func (h *house) cookies() []*http.Cookie {
	h.t.Helper()
	at, err := url.Parse(h.at)
	if err != nil {
		h.t.Fatal(err)
	}
	return h.browser.Jar.Cookies(at)
}

// wait lets the stated 10 s pass, and then all that they set going.
func (h *house) wait() {
	time.Sleep(10 * time.Second)
	h.still()
}

func (h *house) get(address string) (status int, body string) {
	h.t.Helper()
	res, err := h.browser.Get(h.at + address)
	return h.read(res, err)
}

func (h *house) post(address string) (status int, body string) {
	h.t.Helper()
	res, err := h.browser.PostForm(h.at+address, nil)
	return h.read(res, err)
}

func (h *house) read(res *http.Response, err error) (status int, body string) {
	h.t.Helper()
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

func listAt(project, machine, list, before string) string {
	return "/api/projects/" + url.PathEscape(project) + "/machines/" + url.PathEscape(machine) + "/" + list + "/" + before
}

func buildsAt(project, machine, before string) string {
	return listAt(project, machine, "builds", before)
}

func insightsAt(project, machine string) string {
	return "/api/projects/" + url.PathEscape(project) + "/machines/" + url.PathEscape(machine) + "/insights"
}

func imagesAt(project, machine, before string) string {
	return listAt(project, machine, "images", before)
}

func imageAt(project, machine, name string) string {
	return listAt(project, machine, "images/of", url.PathEscape(name))
}

func productAt(project, machine, product string) string {
	return listAt(project, machine, "products", url.PathEscape(product))
}

func latestAt(project, machine string) string {
	return "/api/projects/" + url.PathEscape(project) + "/machines/" + url.PathEscape(machine) + "/latest"
}

func rebuiltAt(project, machine string) string {
	return "/api/projects/" + url.PathEscape(project) + "/machines/" + url.PathEscape(machine) + "/rebuilt"
}

func testAt(project, machine, test string) string {
	return listAt(project, machine, "tests/of", url.PathEscape(test))
}

func runAt(job, run string) string {
	return "/api/runs/" + url.PathEscape(job) + "/" + url.PathEscape(run)
}

func buildAt(job, run, part string) string {
	return "/api/builds/" + url.PathEscape(job) + "/" + url.PathEscape(run) + "/" + url.PathEscape(part)
}

func needsAt(job, run, part string) string { return buildAt(job, run, part) + "/dependencies" }

// row is what the rows of every list have; a run that failed before anything in it started has no part.
type row struct {
	Job, Run  string
	StartedAt int64
	Part      *string
}

type page struct {
	Rows []row
	Next *string
}

// lists gives each page of the past builds and test runs of a project, with its address, the newest first.
func (h *house) lists(p boundary.ProjectEntry) iter.Seq2[string, page] {
	return func(yield func(string, page) bool) {
		h.t.Helper()
		for _, m := range p.Machines {
			for _, list := range []string{"builds", "tests"} {
				for before := new("0"); before != nil; {
					address := listAt(p.Project, m.Machine, list, *before)
					page := asks[page](h, address)
					if !yield(address, page) {
						return
					}
					before = page.Next
				}
			}
		}
	}
}

// runs lists the past runs that the builds and test runs of a project lead to, as "<job> <run> <state>", the newest
// first and each once.
func (h *house) runs(project string) []string {
	h.t.Helper()
	found := map[string]boundary.Run{}
	for _, p := range asks[[]boundary.ProjectEntry](h, "/api/projects") {
		if p.Project != project {
			continue
		}
		for _, page := range h.lists(p) {
			for _, r := range page.Rows {
				found[runAt(r.Job, r.Run)] = boundary.Run{}
			}
		}
	}
	for address := range found {
		found[address] = asks[boundary.Run](h, address)
	}
	var out []string
	for _, r := range slices.SortedFunc(maps.Values(found), func(a, b boundary.Run) int { return cmp.Compare(b.StartedAt, a.StartedAt) }) {
		out = append(out, fmt.Sprintf("%s %s %s", r.Job, r.Run, r.State))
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
		for address, page := range h.lists(p) {
			_, out[address] = h.get(address)
			for _, r := range page.Rows {
				out[runAt(r.Job, r.Run)] = h.figures(r.Job, r.Run)
				if r.Part != nil && strings.Contains(address, "/builds/") {
					for _, address := range []string{buildAt(r.Job, r.Run, *r.Part), needsAt(r.Job, r.Run, *r.Part)} {
						_, out[address] = h.get(address)
					}
				}
			}
		}
		for _, m := range p.Machines {
			_, out[rebuiltAt(p.Project, m.Machine)] = h.get(rebuiltAt(p.Project, m.Machine))
			_, out[latestAt(p.Project, m.Machine)] = h.get(latestAt(p.Project, m.Machine))
			address := imagesAt(p.Project, m.Machine, "0")
			_, out[address] = h.get(address)
			for _, r := range asks[boundary.ImageRows](h, address).Rows {
				address := imageAt(p.Project, m.Machine, r.Name)
				_, out[address] = h.get(address)
			}
			for _, made := range m.Products {
				address := productAt(p.Project, m.Machine, made.Name)
				_, out[address] = h.get(address)
			}
			address = insightsAt(p.Project, m.Machine)
			_, out[address] = h.get(address)
			for _, r := range asks[boundary.Insights](h, address).Reliability {
				address := testAt(p.Project, m.Machine, r.Test)
				_, out[address] = h.get(address)
			}
		}
	}
	return out
}

// figures is all that is said of a run but whether Jenkins still has it, its log and its files, which is meant to change.
func (h *house) figures(job, run string) string {
	h.t.Helper()
	r := asks[boundary.Run](h, runAt(job, run))
	r.Log, r.FilesGoneEarly, r.Jenkins = "", false, nil
	for i := range r.Files {
		r.Files[i].Deleted = false
	}
	out, err := json.Marshal(r)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(out)
}

// undisturbed is the past of a second Souschef, on a database of its own, that reads the same Jenkins now until it has settled.
func (h *house) undisturbed(settles func(other *house)) map[string]string {
	h.t.Helper()
	other := newHouse(h.t, h.mock)
	other.still = h.still
	other.start()
	defer other.stop()
	settles(other)
	return other.past()
}

func TestAJobWithMoreRunsThanAPageHoldsLosesNone(t *testing.T) {
	inHouse(t, func(h *house) {
		var want []string
		for n := range 101 {
			h.mock.Ended("apple", orchard, "SUCCESS")
			want = append(want, fmt.Sprintf("apple %d passed", n+1))
		}
		slices.Reverse(want)

		h.start()
		h.wait()

		first := asks[boundary.BuildRows](h, buildsAt(orchard, "apple", "0"))
		same(t, "first page", said(first.Rows), want[:100])
		if first.Next == nil {
			t.Fatal("the first page names no next one, though a run is left")
		}
		last := asks[boundary.BuildRows](h, buildsAt(orchard, "apple", *first.Next))
		same(t, "next page", said(last.Rows), want[100:])
		if last.Next != nil {
			t.Errorf("the last page names a next one: %q", *last.Next)
		}
		for what, address := range map[string]string{
			"a project nobody knows":           buildsAt("nobody", "-", "0"),
			"a project no database can name":   buildsAt("\x00", "-", "0"),
			"a kind of machine nobody knows":   buildsAt(orchard, "nobody", "0"),
			"a place in the list that is none": buildsAt(orchard, "apple", "9999999999999.x.apple"),
			"the insights of no project":       insightsAt("nobody", "-"),
			"the images of no project":         imagesAt("nobody", "-", "0"),
			"the sizes of an unknown image":    imageAt(orchard, "apple", "nobody"),
			"a product for no kind of machine": productAt(orchard, "nobody", "orchard-image"),
			"a test on no kind of machine":     testAt(orchard, "nobody", "a.py::test_a"),
			"what no project made again":       rebuiltAt("nobody", "-"),
			"what was made again for no kind":  rebuiltAt(orchard, "nobody"),
			"the latest results of no project": latestAt("nobody", "-"),
			"the latest results on no machine": latestAt(orchard, "nobody"),
		} {
			same(t, "status of the page of "+what, h.status(address), http.StatusNotFound)
		}
	})
}

func TestTheFiguresStay(t *testing.T) {
	for name, disturb := range map[string]func(h *house, runs []*mock.Run){
		"Souschef starts again while Jenkins is off": func(h *house, _ []*mock.Run) {
			h.stop()
			h.mock.Fail("/jenkins", mock.Refuses)
			h.start()
		},
		"Jenkins deletes runs and files that nobody has looked at": func(_ *house, runs []*mock.Run) {
			runs[0].Delete()
			runs[1].Delete()
			runs[2].DropFiles()
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				runs := []*mock.Run{
					h.mock.Whole("apple", orchard), h.mock.Ended("clover", meadow, "SUCCESS"), h.mock.Whole("apple", orchard),
				}
				h.start()
				h.wait()
				before := h.undisturbed((*house).wait)

				disturb(h, runs)
				h.wait()

				same(t, "the past", h.past(), before)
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
	program := exec.CommandContext(h.t.Context(), os.Args[0], "-pages", h.t.TempDir()) // #nosec G204 G702 -- the test's own program
	program.Env = append(os.Environ(), itself+"=1", "SOUSCHEF_LISTEN="+listen)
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

// soon waits, at most the stated 10 s of real time, until something holds.
func (h *house) soon(what string, holds func() bool) {
	h.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if holds() {
			return
		}
	}
	h.t.Fatalf("not within 10 s: %s", what)
}

// takesIn waits until the first runs of the job apple have been read and stored, which is when they are known to be of their
// project.
func (h *house) takesIn(runs int) {
	h.t.Helper()
	for n := range runs {
		address := runAt("apple", fmt.Sprint(n+1))
		h.soon(address+" is taken in", func() bool {
			return h.status(address) == http.StatusOK && asks[boundary.Run](h, address).Project == orchard
		})
	}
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
	t.Parallel()
	h := newHouse(t, mock.Empty())
	up := httptest.NewServer(h.mock)
	t.Cleanup(up.Close)
	var runs []*mock.Run
	for _, result := range []string{"FAILURE", "SUCCESS", "ABORTED"} {
		run := h.mock.Run("apple", orchard)
		run.End(result)
		runs = append(runs, run)
	}
	before := h.undisturbed(func(other *house) { other.takesIn(len(runs)) })
	h.env["JENKINS_URL"], h.env["BAKERY_URL"] = up.URL+"/jenkins", up.URL+"/bakery"

	const third = "/jenkins/job/apple/3"
	h.mock.Fail(third, mock.Hangs)
	waiting := h.mock.Run("pear", orchard)
	c := waiting.Console
	c.Plan(mock.PlacedPlan)
	compile := c.Stage(c.Branch("apple"), "compile (apple)", "")
	waiting.Queue(compile, "Waiting for a machine")
	waits := func() []boundary.Wait {
		if builds := asks[boundary.Run](h, runAt("pear", "1")).Builds; len(builds) == 1 {
			return builds[0].Waits
		}
		return nil
	}
	program := h.process()
	h.soon("the build waits", func() bool { return len(waits()) == 1 })
	c.On(compile, "bigbox")
	c.Step(compile, mock.Bitbake(false)...)
	h.soon("the wait of the build is over", func() bool { w := waits(); return len(w) == 1 && w[0].Until != 0 })
	waited := waits()
	h.takesIn(2)
	h.soon("the third run is being taken in", func() bool { return h.mock.Asked(third) > 0 })
	kill(t, program)
	// What was stored of the first run is all that is left of it.
	runs[0].Delete()
	h.mock.Mend(third)
	program = h.process()
	h.takesIn(len(runs))
	h.soon("the unfinished run is read again", func() bool { return len(waits()) == 1 })

	same(t, "the past", h.past(), before)
	same(t, "what the build of the unfinished run waited for", waits(), waited)
	kill(t, program)
}
