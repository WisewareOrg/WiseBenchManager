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

// ended is a run with a build that starts now and ends an hour later.
func (h *house) ended(job, source, result string) *mock.Run {
	run := h.mock.Run(job, source)
	run.Console.Step(run.Console.Stage(0, "compile", "bigbox"), mock.Bitbake(true)...)
	time.Sleep(time.Hour)
	run.End(result)
	return run
}

// whole is a run that builds an image for apple and tests there, which starts now and ends an hour later with a failed test.
func (h *house) whole(job, source string) *mock.Run {
	run := h.mock.Run(job, source)
	c := run.Console
	apple := c.Branch("apple")
	c.Checkout(apple, mock.Commit, mock.Message)
	run.Keep("records/apple.tar.gz", recorded("0.5", fmt.Sprint(time.Now().Unix())))
	baker := c.Step(c.Stage(apple, "image (apple)", "bigbox"), append(mock.Bitbake(true),
		"NOTE: recipe orchard-image-1.0-r0: task do_rootfs: Started", "NOTE: recipe orchard-image-1.0-r0: task do_rootfs: Succeeded")...)
	time.Sleep(time.Hour)
	c.Line(baker, "packed")
	check := c.Stage(apple, "check (apple)", "rig")
	c.Fail(c.Step(check, "+ pytest -v checks/quick", "===== test session starts =====", "collected 2 items",
		"checks/quick/test_a.py::test_ok PASSED [ 50%]", "checks/quick/test_a.py::test_bad FAILED [100%]", "===== 1 failed, 1 passed in 9.00s ====="), 1)
	run.Report(mock.Suite{In: []int{check, apple}, Cases: []mock.Case{
		{Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED", Seconds: 2},
		{Class: "checks.quick.test_a", Name: "test_bad", Status: "FAILED", Seconds: 7, Details: "it fell\nfar"},
	}})
	run.Keep("out/apple.img", []byte("image"))
	run.End("FAILURE")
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
		"Jenkins deletes runs and files that nobody has looked at": func(_ *house, runs []*mock.Run) {
			runs[0].Delete()
			runs[1].Delete()
			runs[2].DropFiles()
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				runs := []*mock.Run{
					h.whole("apple", orchard), h.ended("clover", meadow, "SUCCESS"), h.whole("apple", orchard),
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

// builtFrom is the output of a BitBake call on a commit.
func builtFrom(commit string) []string {
	return strings.Split(strings.ReplaceAll(strings.Join(mock.Bitbake(true), "\n"), mock.Commit, commit), "\n")
}

func TestAProjectWhoseNamesAreAllNewAndAJobThatIsMadeAgain(t *testing.T) {
	inHouse(t, func(h *house) {
		const plan = `{"lanes":[{"lane":"velvet-9","steps":[{"id":"knit","kind":"build","label":"Knit the cloth"},` +
			`{"id":"tug","kind":"test","label":"Tug at the seams"}]}]}`
		const job, source = "mill/loom", "https://git.example/weavers/tapestry.git"
		weave := func(commit string, fails bool) {
			run := h.mock.Run(job, source)
			c := run.Console
			c.Plan(plan)
			lane := c.Branch("velvet-9")
			c.Checkout(lane, commit, mock.Message)
			c.Step(c.Stage(lane, "knit (velvet-9)", "spindle"),
				builtFrom(commit)...)
			time.Sleep(time.Hour)
			tug := c.Stage(lane, "tug (velvet-9)", "spindle")
			result, closing := "PASSED", "1 passed"
			if fails {
				result, closing = "FAILED", "1 failed"
			}
			step := c.Step(tug, "+ pytest -v seams", "===== test session starts =====", "collected 1 item",
				"seams/test_hem.py::test_holds "+result+" [100%]", "===== "+closing+" in 9.00s =====")
			if fails {
				c.Fail(step, 1)
				run.End("FAILURE")
				return
			}
			run.End("SUCCESS")
		}
		first, second := strings.Repeat("1", 40), strings.Repeat("2", 40)
		older := fmt.Sprintf("1~%d", time.Now().Unix())
		weave(first, true)
		h.start()
		h.wait()

		h.mock.DeleteJob(job)
		weave(second, false)
		h.wait()

		projects := asks[[]boundary.ProjectEntry](h, "/api/projects")
		if len(projects) != 1 || len(projects[0].Machines) != 1 {
			t.Fatalf("projects %+v, want one with one kind of machine", projects)
		}
		same(t, "names of the project and its machine", []string{projects[0].Name, projects[0].Machines[0].Machine}, []string{"tapestry", "velvet-9"})
		same(t, "both runs of that number", h.runs(source), []string{job + " 1 passed", job + " " + older + " failed"})
		for name, want := range map[string][]string{
			"1":   {second, "Knit the cloth passed", "Tug at the seams passed", "seams/test_hem.py::test_holds passed"},
			older: {first, "Knit the cloth passed", "Tug at the seams failed", "seams/test_hem.py::test_holds failed"},
		} {
			run := asks[boundary.Run](h, runAt(job, name))
			if len(run.Builds) != 1 || len(run.Tests) != 1 || len(run.Tests[0].Results) != 1 || run.Commit == nil {
				t.Fatalf("run %s: %+v, want a commit, a build and a test run with one test", name, run)
			}
			build, tests := run.Builds[0], run.Tests[0]
			same(t, "commit, build, test run and test of run "+name, []string{
				run.Commit.ID, build.Label + " " + string(build.State), tests.Label + " " + string(tests.State),
				tests.Results[0].Test + " " + string(tests.Results[0].Outcome),
			}, want)
		}
	})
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
	h.within(10*time.Second, what, holds)
}

func (h *house) within(limit time.Duration, what string, holds func() bool) {
	h.t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if holds() {
			return
		}
	}
	h.t.Fatalf("not within %s: %s", limit, what)
}

// untilAskedAgain waits until the mock is asked once more for something below a path that hangs. Souschef gives up after 8 s
// and asks again up to 3 s later.
func (h *house) untilAskedAgain(path string) {
	h.t.Helper()
	asked := h.mock.Asked(path)
	h.within(15*time.Second, "a request for "+path, func() bool { return h.mock.Asked(path) > asked })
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
	before := h.undisturbed()
	h.env["JENKINS_URL"], h.env["BAKERY_URL"] = up.URL+"/jenkins", up.URL+"/bakery"

	const third = "/jenkins/job/apple/3"
	h.mock.Fail(third, mock.Hangs)
	waiting := h.mock.Run("pear", orchard)
	c := waiting.Console
	c.Plan(placedPlan)
	compile := c.Stage(c.Branch("apple"), "compile (apple)", "")
	waiting.Queue(compile, "Waiting for a machine")
	waits := func() []boundary.Wait { return asks[boundary.Run](h, runAt("pear", "1")).Builds[0].Waits }
	program := h.process()
	h.wait()
	c.On(compile, "bigbox")
	c.Step(compile, mock.Bitbake(false)...)
	h.soon("the wait of the build is over", func() bool { w := waits(); return len(w) == 1 && w[0].Until != 0 })
	waited := waits()
	runs[0].Delete()
	h.untilAskedAgain(third)
	kill(t, program)
	h.mock.Mend(third)
	program = h.process()
	h.wait()

	same(t, "the past", h.past(), before)
	same(t, "what the build of the unfinished run waited for", waits(), waited)
	kill(t, program)
}
