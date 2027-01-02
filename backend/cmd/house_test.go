package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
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
func inHouse(t *testing.T, tell func(t *testing.T, h *house)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		h := newHouse(t, mock.Empty())
		h.still = synctest.Wait
		tell(t, h)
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

// stated is how soon an open page shows what has changed.
const stated = 10 * time.Second

// wait lets the stated time pass, and then all that it set going.
func (h *house) wait() {
	time.Sleep(stated)
	h.still()
}

func (h *house) get(address string) (status int, body string) {
	h.t.Helper()
	res, err := h.browser.Get(h.at + address)
	return test.Arrived(h.t, res, err)
}

func (h *house) post(address string) (status int, body string) {
	h.t.Helper()
	res, err := h.browser.PostForm(h.at+address, nil)
	return test.Arrived(h.t, res, err)
}

func (h *house) status(address string) int {
	h.t.Helper()
	status, _ := h.get(address)
	return status
}

// answered gives the answer at an address, read and as it was sent, and fails the test unless it is 200.
func answered[A any](h *house, address string) (A, string) {
	h.t.Helper()
	status, body := h.get(address)
	var out A
	if err := json.Unmarshal([]byte(body), &out); err != nil || status != http.StatusOK {
		h.t.Fatalf("%s: %d %s", address, status, body)
	}
	return out, body
}

func asks[A any](h *house, address string) A {
	h.t.Helper()
	out, _ := answered[A](h, address)
	return out
}

// kindAt is where all is that is said of one kind of machine in a project.
func kindAt(project, machine string) string {
	return "/api/projects/" + url.PathEscape(project) + "/machines/" + url.PathEscape(machine)
}

func listAt(project, machine, list, before string) string {
	return kindAt(project, machine) + "/" + list + "/" + before
}

func insightsAt(project, machine string) string { return kindAt(project, machine) + "/insights" }

func latestAt(project, machine string) string { return kindAt(project, machine) + "/latest" }

func rebuiltAt(project, machine string) string { return kindAt(project, machine) + "/rebuilt" }

func imagesAt(project, machine string) string { return listAt(project, machine, "images", "0") }

func imageAt(project, machine, name string) string {
	return listAt(project, machine, "images/of", url.PathEscape(name))
}

func productAt(project, machine, product string) string {
	return listAt(project, machine, "products", url.PathEscape(product))
}

func testAt(project, machine, name string) string {
	return listAt(project, machine, "tests/of", url.PathEscape(name))
}

func runAt(job, run string) string {
	return "/api/runs/" + url.PathEscape(job) + "/" + url.PathEscape(run)
}

func buildAt(job, run, part string) string {
	return "/api/builds/" + url.PathEscape(job) + "/" + url.PathEscape(run) + "/" + url.PathEscape(part)
}

func needsAt(job, run, part string) string { return buildAt(job, run, part) + "/dependencies" }

func logAt(job, run string) string { return runAt(job, run) + "/log" }

func fileAt(job, run, path string) string {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/download/" + url.PathEscape(job) + "/" + url.PathEscape(run) + "/" + strings.Join(parts, "/")
}

func outputAt(job, run, part string) string {
	return runAt(job, run) + "/tests/" + url.PathEscape(part) + "/output"
}

// row is what the rows of every list have; a run that failed before anything in it started has no part.
type row struct {
	Job, Run  string
	StartedAt int64
	Part      *string
}

type page struct {
	Rows []row
	Next *string
	// sent is the page as it was sent.
	sent string
}

// lists gives each page of the past builds and test runs of a project, with its address, the newest first.
func (h *house) lists(p boundary.ProjectEntry) iter.Seq2[string, page] {
	return func(yield func(string, page) bool) {
		h.t.Helper()
		for _, m := range p.Machines {
			for _, list := range []string{"builds", "tests"} {
				for before := new("0"); before != nil; {
					address := listAt(p.Project, m.Machine, list, *before)
					read, sent := answered[page](h, address)
					read.sent = sent
					if !yield(address, read) {
						return
					}
					before = read.Next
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
				address := runAt(r.Job, r.Run)
				if _, known := found[address]; !known {
					found[address] = asks[boundary.Run](h, address)
				}
			}
		}
	}
	var out []string
	for _, r := range slices.SortedFunc(maps.Values(found), func(a, b boundary.Run) int { return cmp.Compare(b.StartedAt, a.StartedAt) }) {
		out = append(out, fmt.Sprintf("%s %s %s", r.Job, r.Run, r.State))
	}
	return out
}

// past is every address about the past, found by following the names in the answers, with its answer.
func (h *house) past() map[string]string {
	h.t.Helper()
	out := map[string]string{}
	keep := func(address string) { _, out[address] = answered[any](h, address) }
	projects, sent := answered[[]boundary.ProjectEntry](h, "/api/projects")
	out["/api/projects"] = sent
	for _, p := range projects {
		for address, page := range h.lists(p) {
			out[address] = page.sent
			for _, r := range page.Rows {
				out[runAt(r.Job, r.Run)] = h.figures(r.Job, r.Run)
				if r.Part != nil && strings.Contains(address, "/builds/") {
					keep(buildAt(r.Job, r.Run, *r.Part))
					keep(needsAt(r.Job, r.Run, *r.Part))
				}
			}
		}
		for _, m := range p.Machines {
			keep(rebuiltAt(p.Project, m.Machine))
			keep(latestAt(p.Project, m.Machine))
			for _, made := range m.Products {
				keep(productAt(p.Project, m.Machine, made.Name))
			}
			images, sent := answered[boundary.ImageRows](h, imagesAt(p.Project, m.Machine))
			out[imagesAt(p.Project, m.Machine)] = sent
			for _, r := range images.Rows {
				keep(imageAt(p.Project, m.Machine, r.Name))
			}
			insights, sent := answered[boundary.Insights](h, insightsAt(p.Project, m.Machine))
			out[insightsAt(p.Project, m.Machine)] = sent
			for _, r := range insights.Reliability {
				keep(testAt(p.Project, m.Machine, r.Test))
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

// soon waits, at most the stated time as it really passes, until something holds.
func (h *house) soon(what string, holds func() bool) {
	h.t.Helper()
	for end := time.Now().Add(stated); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if holds() {
			return
		}
	}
	h.t.Fatalf("not within %s: %s", stated, what)
}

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
	h.screens = append(h.screens, s)
	go func() {
		defer res.Body.Close() //nolint:errcheck // the browser has left
		for topic, payload := range test.Messages(h.t, res.Body) {
			s.mu.Lock()
			s.latest[topic] = payload
			s.mu.Unlock()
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

// freePort is an address of this machine that nothing listens on.
func freePort(t *testing.T) string {
	t.Helper()
	port, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := port.Close(); err != nil {
		t.Fatal(err)
	}
	return port.Addr().String()
}

func waitUntilItAnswers(t *testing.T, at string) {
	t.Helper()
	for range 500 {
		if res, err := http.Get(at + "/healthz"); err == nil {
			if err := res.Body.Close(); err != nil {
				t.Error(err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the server never answered")
}

var same = test.Same

// as makes the browser one that has these cookies and no other.
func (h *house) as(cookies []*http.Cookie) {
	h.t.Helper()
	at, err := url.Parse(h.at)
	if err != nil {
		h.t.Fatal(err)
	}
	h.newJar()
	h.browser.Jar.SetCookies(at, cookies)
}

// stocked gives the outside something of every kind that Souschef can be asked for, starts Souschef over that, and gives
// every address that there is.
func (h *house) stocked(start func()) []string {
	h.t.Helper()
	h.mock.Cache("orchard", "sstate").Put("first", 100)
	h.mock.Cache("orchard", "downloads").Put("first", 100)
	h.mock.BuiltAndTested("apple", orchard)
	h.mock.Keeps("apple", orchard, mock.ImagesPlan, map[string]int{"out/apple.img": 500}).End("SUCCESS")
	h.mock.Bakes("pear", orchard).TestsOn("rig1")
	start()
	h.wait()
	out := h.everything(runAt("pear", "1"))
	assertWholeContract(h.t, out)
	return out
}

// everything is each address that Souschef offers, but for the streams: the past, each run with its log and its files, and
// the pages.
func (h *house) everything(goesOn string) []string {
	h.t.Helper()
	out := slices.Collect(maps.Keys(h.past()))
	runs := slices.DeleteFunc(slices.Clone(out), func(address string) bool { return !strings.HasPrefix(address, "/api/runs/") })
	out = append(out, "/", "/builds/orchard/apple", goesOn)
	for _, address := range append(runs, goesOn) {
		run := asks[boundary.Run](h, address)
		out = append(out, logAt(run.Job, run.Run))
		for _, f := range run.Files {
			out = append(out, fileAt(run.Job, run.Run, f.Path))
		}
		for _, x := range run.Tests {
			if x.State == boundary.PartStateRunning {
				out = append(out, outputAt(run.Job, run.Run, x.Key))
			}
		}
	}
	return slices.Sorted(slices.Values(out))
}

// contract is every address of the contract, as a pattern for path.Match.
func contract(t *testing.T) []string {
	t.Helper()
	text, err := os.ReadFile("../../boundary/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, address := range regexp.MustCompile(`(?m)^  (/\S+):$`).FindAllSubmatch(text, -1) {
		out = append(out, regexp.MustCompile(`\{\w+\}`).ReplaceAllString(string(address[1]), "*"))
	}
	if len(out) == 0 {
		t.Fatal("no address is found in the contract")
	}
	return out
}

// fits says whether an address is one of a pattern.
func fits(t *testing.T, pattern, address string) bool {
	t.Helper()
	out, err := path.Match(pattern, address)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// assertWholeContract fails the test when the contract has an address that is not among these.
func assertWholeContract(t *testing.T, addresses []string) {
	t.Helper()
	for _, pattern := range contract(t) {
		if !slices.ContainsFunc(addresses, func(address string) bool { return fits(t, pattern, address) }) {
			t.Fatalf("nothing asks for %s of the contract", pattern)
		}
	}
}
