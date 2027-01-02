package mock

import (
	"fmt"
	"maps"
	"strings"
	"time"
)

const (
	// Orchard is the source of a project.
	Orchard = "https://git.example/group/orchard.git"
	// Meadow is that of another.
	Meadow = "git@git.example:meadow"

	// Image is a file that a run can keep.
	Image = "out/apple.img"

	// BakePlan declares a build and a test run for one lane.
	BakePlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"check","kind":"test"}]}]}`
	// PlacedPlan is BakePlan with the label of the machines that each part needs.
	PlacedPlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","runs_on":"big"},{"id":"check","kind":"test","runs_on":"rig"}]}]}`
	// ImagesPlan has a build that says that the .img files in out are images, and the .bundle files one that is made of them.
	ImagesPlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[` +
		`{"name":"orchard-image","image":true,"files":["out/*.img"]},{"name":"bundle","image":false,"files":["out/*.bundle"]}]}]}]}`

	// Closes is the line that a BitBake call ends with when all has passed.
	Closes = "NOTE: Tasks Summary: Attempted 5 tasks of which 0 didn't need to be rerun and all succeeded."
)

// Keeps starts a run that declares a plan, unless that is empty, and keeps files of a number of bytes.
func (m *Mock) Keeps(job, source, plan string, files map[string]int) *Run {
	run := m.Run(job, source)
	if plan != "" {
		run.Console.Plan(plan)
	}
	for path, size := range files {
		run.Keep(path, make([]byte, size))
	}
	return run
}

// Ended is a run with a build that starts now and ends an hour later.
func (m *Mock) Ended(job, source, result string) *Run {
	run := m.Run(job, source)
	run.Console.Step(run.Console.Stage(0, "compile", "bigbox"), Bitbake(true)...)
	time.Sleep(time.Hour)
	run.End(result)
	return run
}

// BuiltAndTested is a run that builds an image for apple and tests there, which starts now and ends an hour later with a failed test.
func (m *Mock) BuiltAndTested(job, source string) *Run {
	run := m.Run(job, source)
	c := run.Console
	apple := c.Branch("apple")
	c.Checkout(apple, Commit, Message)
	run.Keep("records/apple.tar.gz", Recorded("0.5", fmt.Sprint(time.Now().Unix())))
	baker := c.Step(c.Stage(apple, "image (apple)", "bigbox"), append(Bitbake(true),
		"NOTE: recipe orchard-image-1.0-r0: task do_rootfs: Started", "NOTE: recipe orchard-image-1.0-r0: task do_rootfs: Succeeded")...)
	time.Sleep(time.Hour)
	c.Line(baker, "packed")
	check := c.Stage(apple, "check (apple)", "rig")
	c.Fail(c.Step(check, "+ pytest -v checks/quick", "===== test session starts =====", "collecting ... collected 2 items",
		"checks/quick/test_a.py::test_ok PASSED [ 50%]", "checks/quick/test_a.py::test_bad FAILED [100%]", "===== 1 failed, 1 passed in 9.00s ====="), 1)
	run.Report(Suite{In: []int{check, apple}, Cases: []Case{
		{Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED", Seconds: 2},
		{Class: "checks.quick.test_a", Name: "test_bad", Status: "FAILED", Seconds: 7, Details: "it fell\nfar"},
	}})
	run.Keep(Image, []byte("image"))
	run.End("FAILURE")
	return run
}

// Baking is a run that has its plan and its lane, and whose build goes on with a call of BitBake that has done one of
// its five steps and works on the second.
type Baking struct {
	*Run

	Lane, Compile, Baker int
}

// Bakes starts a Baking.
func (m *Mock) Bakes(job, source string) *Baking {
	b := &Baking{Run: m.Run(job, source)}
	c := b.Console
	c.Plan(BakePlan)
	b.Lane = c.Branch("apple")
	b.Compile = c.Stage(b.Lane, "compile (apple)", "bigbox")
	b.Baker = c.Step(b.Compile, Begins()...)
	b.Says(TaskStarts(1, 5, "kernel", "compile")...)
	b.Says(TaskEnds("kernel", "compile"))
	b.Says(TaskStarts(2, 5, "lib", "compile")...)
	return b
}

// BakingAt describes the run of a Baking that has written nothing more, as test.Described says it.
func BakingAt(run string) []string {
	return []string{run + ": apple.compile running, 1 of 5, on lib compile", run + ": apple.check waiting"}
}

// Says lets the build write something.
func (b *Baking) Says(lines ...string) {
	for _, l := range lines {
		b.Console.Line(b.Baker, l)
	}
}

// Begins are the lines that a BitBake call starts with.
func Begins() []string {
	return []string{"Loading cache...done.", "Build Configuration:", `BB_VERSION           = "2.8.1"`, `MACHINE              = "apple"`, `meta                 = "main:1111111"`, ""}
}

// TaskStarts are the lines of a task that BitBake starts as its nth of so many.
func TaskStarts(n, of int, software, step string) []string {
	return []string{
		fmt.Sprintf("NOTE: Running task %d of %d (/w/meta/recipes-x/%s/%s_1.0.bb:do_%s)", n, of, software, software, step),
		fmt.Sprintf("NOTE: recipe %s-1.0-r0: task do_%s: Started", software, step),
	}
}

// TaskEnds is the line of a task that has passed.
func TaskEnds(software, step string) string {
	return fmt.Sprintf("NOTE: recipe %s-1.0-r0: task do_%s: Succeeded", software, step)
}

// Pytest are the lines that a session of two tests starts with.
func Pytest() []string {
	return []string{"+ pytest -v checks", "===== test session starts =====", "collecting ... collected 2 items"}
}

// TestsOn lets a run test in the lane pear on a machine, and gives the stage and the step of that.
func (r *Run) TestsOn(machine string) (stage, session int) {
	c := r.Console
	stage = c.Stage(c.Branch("pear"), "check (pear)", machine)
	return stage, c.Step(stage, append(Pytest(), "checks/test_a.py::test_1 ")...)
}

// Recorded is what a pipeline keeps of a build whose call of BitBake begins now, with the share of the processor that
// was in use then and the version of its software: what is in its image, and the kernel that it makes. The image has a
// thousand KiB for each version, and its only piece of software a hundred.
func Recorded(processor, version string) []byte { return Packed(Record(processor, version)) }

// Record are the files of Recorded before they are packed.
func Record(processor, version string) map[string]string {
	now := time.Now().Unix()
	const image = "buildhistory/images/apple/glibc/orchard-image/"
	files := Signed(map[string]Signature{Stamp("kernel", "compile"): {
		Task: "do_compile", Hash: version, Out: version, Needs: []string{"lib:do_package"}, Variables: map[string]string{"SRC_URI": version},
	}})
	maps.Copy(files, map[string]string{
		image + "image-info.txt":                   "IMAGESIZE = " + version + "000\n",
		image + "installed-package-sizes.txt":      version + "00\tKiB\tlibfruit74\n",
		image + "installed-package-info.txt":       "libfruit74 libfruit fruit " + version + " " + version + "00\n",
		"tmp/buildstats/now/build_stats":           fmt.Sprintf("Build Started: %d.00 \n", now),
		"tmp/buildstats/now/reduced_proc_stat.log": fmt.Sprintf("%d\n%s 0 0\n\n", now, processor),
	})
	return files
}

// Bake is a build: for what kind of machine, what it makes, which pieces it makes again, how the last of them ends, and the
// versions of what each piece is made from.
type Bake struct {
	Machine, Product string
	Again            []string
	End              string
	Versions         map[string]string
}

// How the last piece of a Bake ends.
const (
	Passes = "Succeeded"
	Fails  = "Failed"
	Stops  = "Aborted"
)

// Signatures are the files that say what the steps of a build were made from: an image is a cake on a plate, the sdk is
// bread, and both need flour.
func (b Bake) Signatures() map[string]string {
	tasks := map[string]Signature{}
	hash := func(software string) string { return software + " " + b.Versions[software] }
	made := map[string]string{"flour": "", "cake": "flour", "plate": ""}
	if b.Product == "sdk" {
		made = map[string]string{"flour": "", "bread": "flour"}
	}
	for software, need := range made {
		own, needs := hash(software), []string{}
		if need != "" {
			own, needs = own+" from "+hash(need), []string{need + ":do_package"}
		}
		tasks[Stamp(software, "package")] = Signature{
			Task: "do_package", Hash: own, Out: own, Needs: needs, Variables: map[string]string{"SRC_URI": b.Versions[software]},
		}
	}
	return Signed(tasks)
}

// Kneads starts a build in a stage of a run, up to the last piece that it makes again. What it gives lets that piece end, and
// the build with it.
func (r *Run) Kneads(lane int, stage string, b Bake) (ends func()) {
	c := r.Console
	in := c.Stage(lane, stage, "bigbox")
	step := c.Step(in, "Loading cache...done.",
		fmt.Sprintf("Sstate summary: Wanted 4 Local %d Mirrors 0 Missed %d Current 0 (0%% match, 0%% complete)", 4-len(b.Again), len(b.Again)))
	task := func(software, event string) { c.Line(step, "NOTE: recipe "+software+"-1-r0: task do_package: "+event) }
	last := len(b.Again) - 1
	for i, software := range b.Again {
		task(software, "Started")
		time.Sleep(time.Minute)
		if i < last {
			task(software, Passes)
		}
	}
	return func() {
		defer c.End(in)
		if b.End == Stops {
			c.Abort(step)
			return
		}
		if last >= 0 {
			task(b.Again[last], b.End)
		}
		if b.End == Fails {
			c.Line(step, "NOTE: Tasks Summary: Attempted 4 tasks of which 0 didn't need to be rerun and 1 failed.")
			c.Fail(step, 1)
			return
		}
		c.Line(step, "NOTE: Tasks Summary: Attempted 4 tasks of which 0 didn't need to be rerun and all succeeded.")
	}
}

// Baked runs BitBake for a minute in a stage of its own.
func (r *Run) Baked(lane int, stage string) {
	baker := r.Console.Step(r.Console.Stage(lane, stage, "bigbox"), Bitbake(true)...)
	time.Sleep(time.Minute)
	r.Console.Line(baker, "packed")
}

// BitbakeDid is what Bitbake did, as test.Did says it.
const BitbakeDid = "lib package_setscene passed, kernel compile passed"

// BuiltFrom is the output of a BitBake call on a commit.
func BuiltFrom(commit string) []string {
	return strings.Split(strings.ReplaceAll(strings.Join(Bitbake(true), "\n"), Commit, commit), "\n")
}
