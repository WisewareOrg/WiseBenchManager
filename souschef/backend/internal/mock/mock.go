// Package mock is a mock Jenkins and bakery, for the test of the whole server and for the check that opens every page.
// It makes up a project that shares no name with a real one: the job group/orchard, whose lanes are apple and pear. Run
// 1 is over and one of its tests failed, run 2 was stopped by hand, and run 3 goes on.
package mock

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Commit is what every run built.
var Commit = strings.Repeat("b", 40)

const (
	plan = `{"v":2,"extra":1,"lanes":[` + `{"lane":"apple","steps":[` + steps + `]},{"lane":"pear","steps":[` + steps + `]}]}`

	steps = `{"id":"compile","kind":"build","label":"Compile","runs_on":"big"},` +
		`{"id":"unit","kind":"test","label":"Unit checks","runs_on":"big"},{"id":"pack","kind":"other"},` +
		`{"id":"soak","kind":"test","label":"Soak runs","runs_on":"rig","after":["unit"]}`
)

type run struct {
	number  int
	result  string
	started time.Time
	console string
}

// Mock is the two upstreams.
type Mock struct {
	runs   []run
	down   atomic.Bool
	mu     sync.Mutex
	broken map[string]bool
}

// Fail makes Jenkins answer nothing but errors from here on.
func (m *Mock) Fail() { m.down.Store(true) }

// Break makes whatever is asked at a path that ends in suffix answer HTTP 500, until Mend.
func (m *Mock) Break(suffix string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken == nil {
		m.broken = map[string]bool{}
	}
	m.broken[suffix] = true
}

// Mend undoes Break.
func (m *Mock) Mend(suffix string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.broken, suffix)
}

func (m *Mock) isBroken(path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for suffix := range m.broken {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// New is a mock whose runs lie shortly before now.
func New(now time.Time) *Mock {
	m := &Mock{}
	for i, r := range []struct {
		result string
		write  func(*Console)
	}{{"FAILURE", over}, {"ABORTED", stopped}, {"", goesOn}} {
		c := &Console{at: now.Add(time.Duration(i-3) * time.Hour)}
		started := c.at
		if r.result == "" {
			c.at = now.Add(-10 * time.Minute)
			started = c.at
		}
		c.Node(1, 0, "echo", "")
		c.Line(1, "bench-plan "+plan)
		c.Block(2, 0, "parallel", "")
		c.Block(3, 2, "{ (Branch: apple)", "Branch: apple")
		c.Block(30, 2, "{ (Branch: pear)", "Branch: pear")
		r.write(c)
		m.runs = append(m.runs, run{i + 1, r.result, started, c.String()})
	}
	return m
}

// Console writes a console as Jenkins annotates it; every line is a second after the one before.
type Console struct {
	text strings.Builder
	at   time.Time
}

// String is what was written.
func (c *Console) String() string { return c.text.String() }

// Node opens a step.
func (c *Console) Node(id, in int, name, more string) {
	if in != 0 {
		more += fmt.Sprintf(` enclosingId="%d"`, in)
	}
	fmt.Fprintf(&c.text, "<span class=\"pipeline-new-node\" nodeId=\"%d\" %s>[Pipeline] %s\n</span>", id, more, name)
}

// Block opens a block, such as a branch.
func (c *Console) Block(id, in int, name, label string) {
	more := fmt.Sprintf(`startId="%d"`, id)
	if label != "" {
		more += ` label="` + label + `"`
	}
	c.Node(id, in, name, more)
}

// Line writes a line of a step.
func (c *Console) Line(by int, text string) {
	c.at = c.at.Add(time.Second)
	fmt.Fprintf(&c.text, "<span class=\"pipeline-node-%d\"><span class=\"timestamp\"><b>%s</b> </span>"+
		"<span style=\"display: none\">[%s]</span> %s\n</span>", by, c.at.Format(time.TimeOnly),
		c.at.UTC().Format("2006-01-02T15:04:05.000Z"), html.EscapeString(text))
}

// Stage opens a stage on a machine and gives the id its steps start after.
func (c *Console) Stage(id, in int, name, agent string) int {
	c.Block(id, in, "{ ("+name+")", name)
	c.Block(id+1, id, "node", "")
	c.Line(id+1, "Running on "+agent+" in /w")
	return id + 1
}

// Checkout checks the commit out.
func (c *Console) Checkout(id, in int) {
	c.Node(id, in, "checkout", "")
	c.Line(id, "Checking out Revision "+Commit+" (refs/remotes/origin/main)")
	c.Line(id, `Commit message: "feat: riper"`)
}

// Bitbake is the output of a BitBake call that compiles the kernel; one that goes on stops in the middle of it.
func Bitbake(over bool) []string {
	out := []string{
		"+ bitbake orchard-image", "Loading cache...done.", "Build Configuration:", `BB_VERSION           = "2.8.1"`, `MACHINE              = "apple"`,
		`meta                 = "main:1111111"`, `meta-orchard         = "HEAD:` + Commit + `"`, "",
		"Parsing of 9 .bb files complete (8 cached, 1 parsed). 9 targets, 0 skipped, 0 masked, 0 errors.",
		"Sstate summary: Wanted 4 Local 2 Mirrors 1 Missed 1 Current 0 (75% match, 75% complete)",
		"NOTE: Running setscene task 1 of 3 (/w/meta/recipes-core/lib/lib_1.0.bb:do_package_setscene)",
		"NOTE: recipe lib-1.0-r0: task do_package_setscene: Started",
		"NOTE: recipe lib-1.0-r0: task do_package_setscene: Succeeded",
		"NOTE: Running task 2 of 4 (/w/meta-orchard/recipes-kernel/kernel/kernel_6.1.bb:do_compile)",
		"NOTE: recipe kernel-6.1-r0: task do_compile: Started",
		"WARNING: the oven is <hot>",
	}
	if !over {
		return out
	}
	return append(out, "NOTE: recipe kernel-6.1-r0: task do_compile: Succeeded",
		"NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and all succeeded.")
}

// Step runs a shell step that prints the lines.
func (c *Console) Step(id, in int, lines ...string) {
	c.Node(id, in, "sh", "")
	for _, l := range lines {
		c.Line(id, l)
	}
}

func over(c *Console) {
	n := c.Stage(4, 3, "compile (apple)", "bigbox")
	c.Checkout(6, n)
	c.Step(7, n, Bitbake(true)...)
	c.Step(8, n, "+ push", "sstate push to http://cache: scanned 9; uploaded 2 (1 MiB); already present 7; failed 0")
	n = c.Stage(10, 3, "unit (apple)", "bigbox")
	c.Step(12, n, "+ python -m pytest checks/unit_checks -v", "===== test session starts =====", "collected 2 items",
		"checks/unit_checks/test_x.py::test_a[ORC1] ", "it is ripe", "PASSED [ 50%]",
		"checks/unit_checks/test_x.py::test_b SKIPPED (no ladder) [100%]", "===== 1 passed, 1 skipped in 3.21s =====")
	n = c.Stage(20, 3, "soak (apple)", "rig1")
	c.Step(22, n, "+ with-rig -- pytest -v checks/soak_dir/", "===== test session starts =====", "collected 3 items / 1 deselected / 2 selected",
		"checks/soak_dir/test_y.py::TestY::test_wet PASSED [ 50%]",
		"checks/soak_dir/test_y.py::TestY::test_dry FAILED [100%]", "===== FAILURES =====", "_____ TestY.test_dry _____",
		`    """The barrel stays dry."""`, ">       assert wet == 0", "E       assert 3 == 0", "",
		"tests/soak_dir/test_y.py:12: AssertionError", "===== short test summary info =====",
		"FAILED checks/soak_dir/test_y.py::TestY::test_dry - assert 3 == 0", "===== 1 failed, 1 passed, 1 deselected in 9.00s =====",
		"ERROR: script returned exit code 1")
}

func stopped(c *Console) {
	n := c.Stage(4, 3, "compile (apple)", "bigbox")
	c.Checkout(6, n)
	c.Step(7, n, Bitbake(true)...)
	n = c.Stage(10, 3, "unit (apple)", "bigbox")
	c.Step(12, n, "+ python -m pytest checks/unit_checks -v", "===== test session starts =====", "collected 2 items",
		"checks/unit_checks/test_x.py::test_a[ORC1] FAILED [ 50%]", "checks/unit_checks/test_x.py::test_b ",
		"ERROR: script returned exit code 143")
}

func goesOn(c *Console) {
	n := c.Stage(4, 3, "compile (apple)", "bigbox")
	c.Checkout(6, n)
	c.Step(7, n, Bitbake(false)...)
}

const job = "/jenkins/job/group/job/orchard"

type object = map[string]any

// ServeHTTP answers for Jenkins under /jenkins and for bakery under /bakery.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if m.isBroken(path) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if api, ok := strings.CutPrefix(path, "/bakery/api/v1"); ok {
		bakery(w, r, api)
		return
	}
	if user, password, ok := r.BasicAuth(); !ok || user != "reader" || password != "secret" || m.down.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	switch path {
	case "/jenkins/api/json":
		list := []object{}
		for _, r := range m.runs {
			list = append(list, object{"number": r.number})
		}
		answer(w, object{"jobs": []object{{"fullName": "group", "jobs": []object{{"fullName": "group/orchard", "builds": list}}}}})
		return
	case "/jenkins/computer/api/json":
		busy := object{"currentExecutable": object{"url": "http://jenkins" + job + "/3/", "fullDisplayName": "group » orchard #3"}}
		answer(w, object{"computer": []object{
			{"displayName": "bigbox", "numExecutors": 1, "assignedLabels": []object{{"name": "big"}, {"name": "bigbox"}}, "executors": []object{busy, {}}},
			{"displayName": "rig1", "numExecutors": 1, "offline": true, "offlineCauseReason": "Unplugged", "assignedLabels": []object{{"name": "rig"}}},
			{"displayName": "main", "numExecutors": 0},
		}})
		return
	case "/jenkins/queue/api/json":
		answer(w, object{"items": []object{{"id": 1, "why": "Waiting for big", "inQueueSince": 1000, "task": object{"name": "orchard", "url": "http://jenkins" + job + "/"}}}})
		return
	}
	number, rest, _ := strings.Cut(strings.TrimPrefix(path, job+"/"), "/")
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || n > len(m.runs) {
		http.NotFound(w, r)
		return
	}
	m.runs[n-1].serve(w, r, rest)
}

func (x run) serve(w http.ResponseWriter, r *http.Request, path string) {
	switch path {
	case "api/json":
		answer(w, object{"number": x.number, "result": x.result, "building": x.result == "", "timestamp": x.started.UnixMilli(), "actions": []object{{}}})
	case "wfapi/artifacts":
		files := []object{{"name": "apple.tar.gz", "path": "records/apple.tar.gz", "size": 900}}
		if x.number == 1 {
			files = append(files, object{"name": "apple.img", "path": "out/apple.img", "size": 5})
		}
		answer(w, files)
	case "artifact/out/apple.img":
		write(w, []byte("image"))
	case "artifact/records/apple.tar.gz":
		write(w, records(x.number))
	case "testReport/api/json":
		if x.number != 1 {
			http.NotFound(w, r)
			return
		}
		answer(w, object{"suites": []object{{"cases": []object{
			{"className": "checks.unit_checks.test_x", "name": "test_a[ORC1]", "status": "PASSED", "duration": 1.5},
			{"className": "checks.unit_checks.test_x", "name": "test_lost", "status": "FAILED", "duration": 2, "errorDetails": "it fell\nfar", "errorStackTrace": "from the tree\nit fell"},
		}}}})
	case "logText/progressiveHtml":
		start, err := strconv.Atoi(r.FormValue("start"))
		if err != nil || start > len(x.console) {
			start = len(x.console)
		}
		w.Header().Set("X-Text-Size", strconv.Itoa(len(x.console)))
		w.Header().Set("X-More-Data", strconv.FormatBool(x.result == ""))
		write(w, []byte(x.console[start:]))
	default:
		http.NotFound(w, r)
	}
}

// records is the archive a run keeps of its build; the kernel grows with each run.
func records(number int) []byte {
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipped)
	at := "buildhistory/images/apple/glibc/orchard-image/"
	for name, text := range map[string]string{
		at + "image-info.txt":             "IMAGESIZE = 5000\n",
		at + "installed-package-info.txt": fmt.Sprintf("kernel-image kernel-image kernel 6.1 %d\nlib lib lib 1.0 500\n", 3000*number),
		at + "depends.dot":                "\"kernel-image\" -> \"lib\"\n",
	} {
		must(archive.WriteHeader(&tar.Header{Name: name, Size: int64(len(text)), Mode: 0o600, Typeflag: tar.TypeReg}))
		_, err := archive.Write([]byte(text))
		must(err)
	}
	must(archive.Close())
	must(zipped.Close())
	return out.Bytes()
}

func bakery(w http.ResponseWriter, r *http.Request, path string) {
	if path == "/auth/dev-login" && r.Method == http.MethodPost {
		http.SetCookie(w, &http.Cookie{Name: "bakery_session", Value: "mock", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		return
	}
	if c, err := r.Cookie("bakery_session"); err != nil || c.Value != "mock" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch path {
	case "/orgs/org/projects":
		answer(w, object{"items": []object{{"slug": "orchard"}, {"slug": "other"}}})
	case "/orgs/org/projects/orchard/usage":
		answer(w, object{"items": []object{{"kind": "sstate", "objects_count": 2, "logical_bytes": 3 << 20, "measured_at": "2030-01-01T00:00:00Z", "retention_window": "2160h0m0s"}}})
	case "/orgs/org/projects/orchard/backends":
		answer(w, object{"items": []object{{"kind": "sstate", "enabled": true}}})
	case "/orgs/org/projects/orchard/backends/sstate/objects":
		page := object{"items": []object{{"key": "0/sstate:kernel:a:6.1:r0:a:12:aa_package.tar", "size_bytes": 2 << 20}}, "next_cursor": "0"}
		if r.FormValue("after_key") == "0" {
			page = object{"items": []object{{"key": "0/sstate:lib:a:1.0:r0:a:12:bb_package.tar", "size_bytes": 1 << 20}}}
		}
		answer(w, page)
	case "/instance":
		answer(w, object{"gc_enabled": true, "gc_interval": "6h0m0s", "gc_grace_period": "24h0m0s"})
	default:
		// This account may not see it.
		w.WriteHeader(http.StatusForbidden)
	}
}

func answer(w http.ResponseWriter, body any) {
	out, err := json.Marshal(body)
	must(err)
	write(w, out)
}

func write(w http.ResponseWriter, body []byte) {
	_, err := w.Write(body)
	must(err)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
