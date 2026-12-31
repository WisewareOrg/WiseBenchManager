package mock

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"strings"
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

// New is a mock with a made-up project that shares no name with a real one: the job group/orchard, whose lanes are apple
// and pear. Its runs lie shortly before now. Run 1 is over and one of its tests failed, run 2 was stopped by hand, and
// run 3 goes on.
func New(now time.Time) *Mock {
	m := Empty()
	for i, r := range []struct {
		result string
		write  func(*Console)
	}{{"FAILURE", over}, {"ABORTED", stopped}, {"", goesOn}} {
		started := now.Add(time.Duration(i-3) * time.Hour)
		if r.result == "" {
			started = now.Add(-10 * time.Minute)
		}
		run := m.begin("group/orchard", "https://git.example/group/orchard.git", started)
		c := run.Console
		c.Node(1, 0, "echo", "")
		c.Line(1, "bench-plan "+plan)
		c.Block(2, 0, "parallel", "")
		c.Block(3, 2, "{ (Branch: apple)", "Branch: apple")
		c.Block(30, 2, "{ (Branch: pear)", "Branch: pear")
		r.write(c)
		run.files = []file{{"records/apple.tar.gz", records(run.number)}}
		if r.result != "" {
			run.end(r.result, c.at)
		}
	}
	first := m.jobs[0].runs[0]
	first.files = append(first.files, file{"out/apple.img", []byte("image")})
	first.report = object{"suites": []object{{"cases": []object{
		{"className": "checks.unit_checks.test_x", "name": "test_a[ORC1]", "status": "PASSED", "duration": 1.5},
		{"className": "checks.unit_checks.test_x", "name": "test_lost", "status": "FAILED", "duration": 2, "errorDetails": "it fell\nfar", "errorStackTrace": "from the tree\nit fell"},
	}}}}
	busy := object{"currentExecutable": object{"url": "http://jenkins/job/group/job/orchard/3/"}}
	m.machines = []object{
		{"displayName": "bigbox", "numExecutors": 1, "assignedLabels": []object{{"name": "big"}, {"name": "bigbox"}}, "executors": []object{busy, {}}},
		{"displayName": "rig1", "numExecutors": 1, "offline": true, "offlineCauseReason": "Unplugged", "assignedLabels": []object{{"name": "rig"}}},
		{"displayName": "main", "numExecutors": 0},
	}
	m.queue = []object{{"id": 1, "why": "Waiting for big", "inQueueSince": 1000, "task": object{"name": "orchard", "url": "http://jenkins/job/group/job/orchard/"}}}
	m.projects = []object{{"slug": "orchard"}, {"slug": "other"}}
	return m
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
