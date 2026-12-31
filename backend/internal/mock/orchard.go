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
	for i, write := range []func(*Run){over, stopped, goesOn} {
		started := now.Add(time.Duration(i-3) * time.Hour)
		if i == 2 {
			started = now.Add(-10 * time.Minute)
		}
		run := m.Past("group/orchard", "https://git.example/group/orchard.git", started)
		run.files = []file{{"records/apple.tar.gz", records(run.number)}}
		run.Console.Plan(plan)
		write(run)
	}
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

// compiled opens the two lanes and builds in the first, and gives that lane.
func compiled(c *Console, whole bool) (apple int) {
	apple = c.Branch("apple")
	c.Branch("pear")
	stage := c.Stage(apple, "compile (apple)", "bigbox")
	c.Checkout(stage, Commit)
	c.Step(stage, Bitbake(whole)...)
	return apple
}

func over(r *Run) {
	c := r.Console
	apple := compiled(c, true)
	unit := c.Stage(apple, "unit (apple)", "bigbox")
	c.Step(unit, "+ python -m pytest checks/unit_checks -v", "===== test session starts =====", "collected 2 items",
		"checks/unit_checks/test_x.py::test_a[ORC1] ", "it is ripe", "PASSED [ 50%]",
		"checks/unit_checks/test_x.py::test_b SKIPPED (no ladder) [100%]", "===== 1 passed, 1 skipped in 3.21s =====")
	soak := c.Stage(apple, "soak (apple)", "rig1")
	c.Fail(c.Step(soak, "+ with-rig -- pytest -v checks/soak_dir/", "===== test session starts =====",
		"collected 3 items / 1 deselected / 2 selected",
		"checks/soak_dir/test_y.py::TestY::test_wet PASSED [ 50%]",
		"checks/soak_dir/test_y.py::TestY::test_dry FAILED [100%]", "===== FAILURES =====", "_____ TestY.test_dry _____",
		`    """The barrel stays dry."""`, ">       assert wet == 0", "E       assert 3 == 0", "",
		"tests/soak_dir/test_y.py:12: AssertionError", "===== short test summary info =====",
		"FAILED checks/soak_dir/test_y.py::TestY::test_dry - assert 3 == 0", "===== 1 failed, 1 passed, 1 deselected in 9.00s ====="), 1)
	r.files = append(r.files, file{"out/apple.img", []byte("image")})
	r.Report(
		Suite{In: []int{unit, apple}, Cases: []Case{
			{Class: "checks.unit_checks.test_x", Name: "test_a[ORC1]", Status: "PASSED", Seconds: 1.5},
			{Class: "checks.unit_checks.test_x", Name: "test_b", Status: "SKIPPED"},
		}},
		Suite{In: []int{soak, apple}, Cases: []Case{
			{Class: "checks.soak_dir.test_y.TestY", Name: "test_wet", Status: "PASSED", Seconds: 2},
			{Class: "checks.soak_dir.test_y.TestY", Name: "test_dry", Status: "FAILED", Seconds: 7, Details: "assert 3 == 0", Trace: "assert 3 == 0"},
		}})
	r.End("FAILURE")
}

func stopped(r *Run) {
	c := r.Console
	apple := compiled(c, true)
	c.Abort(c.Step(c.Stage(apple, "unit (apple)", "bigbox"), "+ python -m pytest checks/unit_checks -v",
		"===== test session starts =====", "collected 2 items",
		"checks/unit_checks/test_x.py::test_a[ORC1] FAILED [ 50%]", "checks/unit_checks/test_x.py::test_b "))
	r.End("ABORTED")
}

func goesOn(r *Run) { compiled(r.Console, false) }

// records is the archive a run keeps of its build; the kernel grows with each run.
func records(number int) []byte {
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipped)
	at := "buildhistory/images/apple/glibc/orchard-image/"
	for name, text := range map[string]string{
		at + "image-info.txt":             "IMAGESIZE = 5000\n",
		at + "installed-package-info.txt": fmt.Sprintf("kernel-image kernel-image kernel 6.1 %d\nlib lib lib 1.0 500\n", 3000*number),
	} {
		must(archive.WriteHeader(&tar.Header{Name: name, Size: int64(len(text)), Mode: 0o600, Typeflag: tar.TypeReg}))
		_, err := archive.Write([]byte(text))
		must(err)
	}
	must(archive.Close())
	must(zipped.Close())
	return out.Bytes()
}
