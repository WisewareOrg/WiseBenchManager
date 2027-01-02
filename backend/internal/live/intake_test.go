package live_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/limits"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

func TestEveryPastRunIsListedUnderItsProject(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.mock.Ended("apple", "", "FAILURE") // before it had fetched the source
		h.mock.Ended("pear", "https://reader:secret@git.example/group/orchard.git", "ABORTED")
		h.mock.Ended("fields/clover", meadow, "SUCCESS")
		h.mock.Ended("apple", orchard, "SUCCESS")
		h.mock.Ended("tidy", "", "SUCCESS")
		h.mock.Run("pear", orchard)

		h.start()
		h.wait()

		names := map[string]string{}
		for _, p := range stored(h.past.Projects(t.Context()))(t) {
			names[p.Project] = p.Name
		}
		same(t, "projects and their names", names, map[string]string{
			orchard: "orchard", meadow: "meadow", "tidy": "tidy",
		})
		same(t, "runs of two jobs with one source", h.runs(orchard), []string{"apple 2 passed", "pear 1 stopped", "apple 1 failed"})
		same(t, "runs of a job in a folder", h.runs(meadow), []string{"fields/clover 1 passed"})
		same(t, "runs of a job without a source", h.runs("tidy"), []string{"tidy 1 passed"})
	})
}

func TestARunThatCannotBeReadIsListedAndTheOthersAreWhole(t *testing.T) {
	for name, how := range map[string]mock.How{"Jenkins refuses it": mock.Refuses, "Jenkins hangs": mock.Hangs} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Ended("apple", orchard, "SUCCESS")
				h.mock.Ended("clover", meadow, "FAILURE")
				h.mock.Ended("pear", orchard, "ABORTED")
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

func TestARunThatGoesBeforeItCouldBeReadStaysListed(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		const details = "/jenkins/job/apple/1"
		run := h.mock.Ended("apple", orchard, "FAILURE")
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
			onMockClock(t, func(t *testing.T, h *reader) {
				const older = "/jenkins/job/apple/1"
				h.mock.Ended("apple", orchard, "FAILURE")
				h.mock.Ended("clover", meadow, "SUCCESS")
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

func TestAStorageThatIsGoneFromTheStartOnlyDelaysTheRuns(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.mock.Ended("apple", orchard, "FAILURE")
		// While Jenkins hangs, Souschef asks the storage for nothing, so it is gone before anything is read.
		h.mock.Fail("/jenkins", mock.Hangs)
		h.start()
		back := test.Gone(t, h.database)
		h.mock.Mend("/jenkins")
		h.wait()
		back()
		h.wait()

		same(t, "the past once the storage is back", h.runs(orchard), []string{"apple 1 failed"})
	})
}

func TestAProjectWhoseNamesAreAllNewAndAJobThatIsMadeAgain(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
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
				mock.BuiltFrom(commit)...)
			time.Sleep(time.Hour)
			tug := c.Stage(lane, "tug (velvet-9)", "spindle")
			result, closing := "PASSED", "1 passed"
			if fails {
				result, closing = "FAILED", "1 failed"
			}
			step := c.Step(tug, "+ pytest -v seams", "===== test session starts =====", "collecting ... collected 1 item",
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

		projects := stored(h.past.Projects(t.Context()))(t)
		if len(projects) != 1 || len(projects[0].Machines) != 1 {
			t.Fatalf("projects %+v, want one with one kind of machine", projects)
		}
		same(t, "names of the project and its machine", []string{projects[0].Name, projects[0].Machines[0].Machine}, []string{"tapestry", "velvet-9"})
		same(t, "both runs of that number", h.runs(source), []string{job + " 1 passed", job + " " + older + " failed"})
		for name, want := range map[string][]string{
			"1":   {second, "Knit the cloth passed", "Tug at the seams passed", "seams/test_hem.py::test_holds passed"},
			older: {first, "Knit the cloth passed", "Tug at the seams failed", "seams/test_hem.py::test_holds failed"},
		} {
			run := h.finished(job, name)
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

func TestWhatATestRecordedIsKeptWithItsRun(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		h.start()
		run := h.mock.Run("apple", orchard)
		check := run.Console.Stage(run.Console.Branch("apple"), "check (apple)", "rig")
		run.Console.Step(check, "+ pytest -v checks", "===== test session starts =====", "collecting ... collected 4 items")
		var cases []mock.Case
		for _, recorded := range []map[string]string{
			{"requirement": "REQ-001"},
			{"requirement": "REQ-002", "heat_s": "5", "heat_s_max": "inf"},
			{"requirement": "REQ-003", "boot_time_s": "75", "boot_time_s_max": "60", "boot_time_s_max_requirement": "REQ-004"},
			nil,
		} {
			cases = append(cases, mock.Case{Class: "checks.test_a", Name: fmt.Sprintf("test_%d", len(cases)+1), Status: "PASSED", Properties: recorded})
		}
		run.Report(mock.Suite{In: []int{check}, Cases: cases})
		run.End("SUCCESS")
		h.wait()

		found := h.finished("apple", "1")

		same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})
		var requirements []string
		var values []boundary.Value
		for _, r := range found.Tests[0].Results {
			requirements = append(requirements, r.Name+" "+test.OrDash(r.Requirement))
			values = append(values, r.Values...)
		}
		same(t, "the requirement of each test", requirements, []string{"test_1 REQ-001", "test_2 REQ-002", "test_3 REQ-003", "test_4 -"})
		same(t, "what they measured", values, []boundary.Value{
			{Name: "heat", Value: 5, Unit: new("s"), Limits: []boundary.Limit{}},
			limits.Judge(boundary.Value{Name: "boot time", Value: 75, Unit: new("s"), Limits: limits.Of(new(60.0), new("REQ-004"), nil, nil)}),
		})
	})
}

// assertKeeping fails the test unless that is said of whether figures can be kept.
func (h *reader) assertKeeping(when, want string) {
	h.t.Helper()
	same(h.t, "what is said of the storage "+when, test.Keeping(h.t, h.status().Keeping, h.database), want)
}

func TestAnEndedRunThatCannotBeKept(t *testing.T) {
	for name, trouble := range test.Troubles {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Ended("pear", orchard, "SUCCESS")
				h.mock.Hide("pear")
				h.start()
				h.wait()
				h.assertKeeping("before the trouble", test.FiguresKept)

				back := trouble(t, h.database)
				h.mock.Show("pear")
				h.wait()

				h.assertKeeping("10 s after the run was found", test.FiguresNotKept)

				back()
				h.wait()

				h.assertKeeping("once the storage is right again", test.FiguresKept)
				same(t, "the past", h.runs(orchard), []string{"pear 1 passed"})
			})
		})
	}
}

// The codes are PostgreSQL's, one of each class that says that the data is at fault.
func TestARunWhoseDataTheStorageRefusesHoldsUpNoOther(t *testing.T) {
	for name, code := range map[string]string{"a number out of range": "22003", "a key that is taken": "23505", "a limit exceeded": "54000"} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				const details = "/jenkins/job/clover/1"
				const refused = "the storage refuses the figures of clover #1"
				logged := test.Logged(t)
				h.start() // makes the tables
				h.stop()
				back := test.Unfit(t, h.database, "clover", code)
				h.mock.Ended("clover", meadow, "FAILURE")
				h.mock.Ended("apple", orchard, "SUCCESS")

				h.start()
				h.wait()
				asked := h.mock.Asked(details)
				h.mock.Ended("apple", orchard, "FAILURE")
				h.wait()

				same(t, "the runs beside it", h.runs(orchard), []string{"apple 2 failed", "apple 1 passed"})
				same(t, "the run, under the name of its job as long as nothing else of it is stored", h.runs("clover"), []string{"clover 1 failed"})
				same(t, "how often Jenkins was asked for the run", h.mock.Asked(details), asked)
				if said := h.status().Keeping; said.Ok || said.Error == nil || *said.Error != refused {
					t.Errorf("figures are kept: %t, %s; want that they are not, as %s", said.Ok, test.OrDash(said.Error), refused)
				}

				h.stop()
				if got := strings.Count(logged.String(), "the data does not fit"); got != 1 || !strings.Contains(logged.String(), "clover #1") {
					t.Errorf("%d lines in the log say why the run is refused, want 1 that names clover #1:\n%s", got, logged.String())
				}
				back()
				h.start()
				h.wait()

				same(t, "the run, once Souschef has started again", h.runs(meadow), []string{"clover 1 failed"})
				h.assertKeeping("once Souschef has started again", test.FiguresKept)
			})
		})
	}
}

// A run that Jenkins no longer has is in no list, so that only what was read of it before can be kept.
func TestARunThatJenkinsDeletesBeforeItCouldBeKept(t *testing.T) {
	const details = "/jenkins/job/pear/1"
	for name, c := range map[string]struct {
		// meets makes Souschef come as far with the run as the name says while the storage is gone.
		meets func(t *testing.T, h *reader) (back func())
		under string
	}{
		"it was only found": {func(t *testing.T, h *reader) func() {
			h.mock.Hide("pear")
			h.start()
			h.wait()
			back := test.Gone(t, h.database)
			h.mock.Show("pear")
			return back
		}, "pear"},
		"it was read whole": {func(t *testing.T, h *reader) func() {
			h.mock.Fail(details, mock.Hangs)
			h.start()
			synctest.Wait()
			if h.mock.Asked(details) == 0 {
				t.Fatal("the run is not being read")
			}
			back := test.Gone(t, h.database)
			h.mock.Mend(details)
			return back
		}, orchard},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				run := h.mock.Ended("pear", orchard, "FAILURE")
				back := c.meets(t, h)
				h.wait()
				h.assertKeeping("before Jenkins deletes the run", test.FiguresNotKept)

				run.Delete()
				h.wait()
				back()
				h.wait()

				same(t, "the past", h.runs(c.under), []string{"pear 1 failed"})
			})
		})
	}
}

// checks is a run that builds nothing and tests an image that was built from a commit, as it prints. It goes on.
func (h *reader) checks(newest, message, tested string) *mock.Run {
	run := h.mock.Run("apple", orchard)
	c := run.Console
	apple := c.Branch("apple")
	c.Checkout(apple, newest, message)
	check := c.Stage(apple, "check (apple)", "rig")
	c.Step(check, "+ pytest -v checks/quick", "===== test session starts =====", "collecting ... collected 1 item", "board_commit="+tested,
		"checks/quick/test_a.py::test_ok PASSED [100%]", "===== 1 passed in 9.00s =====")
	run.Report(mock.Suite{In: []int{check, apple}, Cases: []mock.Case{
		{Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED", Seconds: 2},
	}})
	return run
}

// committed is a commit as the first digit of its number and its message, with what it is of.
func committed(of string, c *boundary.Commit) string {
	switch {
	case c == nil:
		return of + ": none"
	case c.Message == nil:
		return of + ": " + c.ID[:1] + " without a message"
	}
	return of + ": " + c.ID[:1] + " " + *c.Message
}

// commits lists the commit of a run and of each part of it.
func commits(r boundary.Run) []string {
	out := []string{committed("run", r.Commit)}
	for _, b := range r.Builds {
		out = append(out, committed("part", b.Commit))
	}
	for _, x := range r.Tests {
		out = append(out, committed("part", x.Commit))
	}
	return out
}

// storedCommits lists the commits of a run that has ended, and of the row of each part of it.
func (h *reader) storedCommits(run string) []string {
	h.t.Helper()
	out := commits(h.finished("apple", run))
	for _, b := range stored(h.past.Builds(h.t.Context(), orchard, "apple", "0"))(h.t).Rows {
		if b.Run == run {
			out = append(out, committed("row", b.Commit))
		}
	}
	for _, x := range stored(h.past.Tests(h.t.Context(), orchard, "apple", "0"))(h.t).Rows {
		if x.Run == run {
			out = append(out, committed("row", x.Commit))
		}
	}
	return out
}

func TestEachCommitHasItsOwnMessage(t *testing.T) {
	const climbs, reaches = "feat: a ladder", "fix: a longer ladder"
	first, second, unknown := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40)
	all := func(said string, of ...string) []string {
		var out []string
		for _, one := range of {
			out = append(out, one+": "+said)
		}
		return out
	}
	onMockClock(t, func(t *testing.T, h *reader) {
		builds := func(commit, message string) *mock.Run {
			run := h.mock.Run("apple", orchard)
			apple := run.Console.Branch("apple")
			run.Console.Checkout(apple, commit, message)
			run.Baked(apple, "compile (apple)")
			run.End("SUCCESS")
			return run
		}
		h.start()
		older := builds(first, climbs+"\n\nIt reaches the top.")
		builds(second, reaches)
		h.wait()
		known, unnamed := h.checks(second, reaches, first), h.checks(second, reaches, unknown)
		h.wait()

		same(t, "a run that tests what an older one built, while it goes on", commits(h.unfinished("apple", "3")), all("1 "+climbs, "run", "part"))
		same(t, "a run that tests what no run built, while it goes on", commits(h.unfinished("apple", "4")), all("3 without a message", "run", "part"))

		known.End("SUCCESS")
		unnamed.End("SUCCESS")
		builds(first, climbs+"\n\nIt reaches the top.")
		h.wait()

		want := map[string][]string{
			"1": all("1 "+climbs, "run", "part", "row"), "2": all("2 "+reaches, "run", "part", "row"), "3": all("1 "+climbs, "run", "part", "row"),
			"4": all("3 without a message", "run", "part", "row"), "5": all("1 "+climbs, "run", "part", "row"),
		}
		for run, want := range want {
			same(t, "run "+run+", once all have ended", h.storedCommits(run), want)
		}

		older.Delete()
		h.wait()

		for run, want := range want {
			same(t, "run "+run+", once the first is deleted", h.storedCommits(run), want)
		}
	})
}

// Its end is stored at once, but what it left is read later, and by then Jenkins can have deleted it.
func TestFilesThatGoBeforeTheEndOfTheirRunIsRead(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		pear := h.mock.Bakes("pear", orchard)
		pear.Console.Archive(pear.Compile, "Archiving artifacts")
		pear.Keep(image, []byte("image"))
		h.start()
		h.wait()

		h.mock.Fail("/jenkins/job/pear/1", mock.Refuses)
		pear.End("ABORTED")
		h.wait()
		pear.DropFiles()
		h.mock.Mend("/jenkins/job/pear/1")
		h.wait()

		same(t, "the past", h.runs(orchard), []string{"pear 1 stopped"})
		same(t, "its log and files", test.Kept(h.finished("pear", "1")), "log kept, "+image+" deleted")
	})
}

// delayed is a way to Jenkins on which things happen between a list of the runs and its arrival.
type delayed struct {
	http.RoundTripper
	// between has what happens at each of the next lists.
	between chan func()
}

// RoundTrip gives an answer, and a list only once what happens at it is over.
func (d delayed) RoundTrip(r *http.Request) (*http.Response, error) {
	answer, err := d.RoundTripper.RoundTrip(r)
	if r.URL.Path == "/jenkins/api/json" {
		select {
		case happens := <-d.between:
			happens()
		default:
		}
	}
	return answer, err
}

// The run is read and stored at once when it ends, so that a list can be older than what is stored.
func TestAListFromBeforeTheEndOfARunSaysNothingOfIt(t *testing.T) {
	const late = 2 * time.Second // longer than it takes until the run is read without a list
	ends := func(h *reader, pear *mock.Baking) {
		pear.Keep(image, []byte("image"))
		pear.End("SUCCESS")
	}
	for name, between := range map[string][]func(h *reader, pear *mock.Baking){
		"the next list is late": {ends, func(*reader, *mock.Baking) { time.Sleep(late) }},
		"it arrives after the run is stored": {func(h *reader, pear *mock.Baking) {
			ends(h, pear)
			time.Sleep(late)
			h.mock.Fail("/jenkins/job/pear/1", mock.Hangs) // so that a run that is followed anew stays in sight
		}},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				lists := delayed{h.jenkins.Transport, make(chan func(), len(between))}
				h.jenkins.Transport = lists
				pear := h.mock.Bakes("pear", orchard)
				h.start()
				h.wait()

				for _, happens := range between {
					lists.between <- func() { happens(h, pear) }
				}
				time.Sleep(6 * time.Second)
				synctest.Wait()

				same(t, "its log and files", test.Kept(h.finished("pear", "1")), "log kept, "+image+" kept")
			})
		})
	}
}

func TestAFileWhoseSizeJenkinsDoesNotGive(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		run := h.mock.Run("apple", orchard)
		run.Keep(image, []byte("image"))
		run.End("SUCCESS")
		h.mock.Fail("/jenkins/job/apple/1/wfapi/artifacts", mock.Lacks)
		h.start()
		h.wait()

		same(t, "files", h.finished("apple", "1").Files, []boundary.File{{Path: image}})
	})
}

func TestWhatIsSaidOfLogsAndFiles(t *testing.T) {
	const archiving = "Archiving artifacts"
	keeps := func(run *mock.Run) { run.Keep(image, []byte("image")) }
	nothing := func(*reader, *mock.Run) {}
	for name, c := range map[string]struct {
		runs func(run *mock.Run)
		// before and after are what happens before Souschef starts, and once it has taken the run in.
		before, after func(h *reader, run *mock.Run)
		want          string
		// old says that the job has 100 newer runs, so that only the list of all runs holds this one.
		old bool
	}{
		"everything is still there":       {keeps, nothing, nothing, "log kept, " + image + " kept", false},
		"the files were deleted":          {keeps, nothing, func(_ *reader, run *mock.Run) { run.DropFiles() }, "log kept, " + image + " deleted", true},
		"the run was deleted whole":       {keeps, nothing, func(_ *reader, run *mock.Run) { run.Delete() }, "log deleted, " + image + " deleted", true},
		"the run never kept a file":       {func(*mock.Run) {}, nothing, nothing, "log kept", false},
		"a run without files was deleted": {func(*mock.Run) {}, nothing, func(_ *reader, run *mock.Run) { run.Delete() }, "log deleted", true},
		"the files were deleted before Souschef came": {func(run *mock.Run) {
			keeps(run)
			run.Console.Archive(run.Console.Stage(0, "compile", "bigbox"), archiving, "Recording fingerprints")
		}, func(_ *reader, run *mock.Run) { run.DropFiles() }, nothing, "log kept, files gone early", false},
		"the archiving found nothing": {func(run *mock.Run) {
			run.Console.Archive(run.Console.Stage(0, "compile", "bigbox"), archiving,
				`No artifacts found that match the file pattern "*.img". Configuration error?`)
		}, nothing, nothing, "log kept", false},
		"the archiving found nothing and failed": {func(run *mock.Run) {
			c := run.Console
			c.Fail(c.Archive(c.Stage(0, "compile", "bigbox"), archiving), 1)
		}, nothing, nothing, "log kept", false},
		"the archiving was stopped": {func(run *mock.Run) {
			c := run.Console
			c.Abort(c.Archive(c.Stage(0, "compile", "bigbox"), archiving))
		}, nothing, nothing, "log kept", false},
		"the archiving was left out": {func(run *mock.Run) {
			run.Console.Archive(run.Console.Stage(0, "compile", "bigbox"), "Skipped archiving because build is not successful")
		}, nothing, nothing, "log kept", false},
		"Jenkins is off": {keeps, nothing, func(h *reader, run *mock.Run) {
			h.mock.Fail("/jenkins", mock.Refuses)
			run.DropFiles()
		}, "log kept, " + image + " kept", false},
		"a list missed the job": {keeps, nothing, func(h *reader, _ *mock.Run) { h.mock.Hide("apple") }, "log deleted, " + image + " deleted", false},
		"a list missed the job once and has it again": {keeps, nothing, func(h *reader, _ *mock.Run) {
			h.mock.Hide("apple")
			time.Sleep(listing)
			synctest.Wait()
			h.mock.Show("apple")
		}, "log kept, " + image + " kept", false},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				run := h.mock.Run("apple", orchard)
				c.runs(run)
				run.End("SUCCESS")
				for n := 0; c.old && n < 100; n++ {
					time.Sleep(time.Minute)
					h.mock.Run("apple", orchard).End("SUCCESS")
				}
				c.before(h, run)
				h.start()
				h.wait()

				c.after(h, run)
				time.Sleep(listing)
				h.wait()

				same(t, "log and files", test.Kept(h.finished("apple", "1")), c.want)
			})
		})
	}
}

// Only the list of all runs, every ten minutes, can tell that so old a run without files was deleted. When the storage
// is gone just then, nobody waits ten minutes more.
func TestWhatIsDeletedWhileTheStorageIsGoneIsMarkedOnceItIsBack(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		old := h.mock.Run("apple", orchard)
		old.End("SUCCESS")
		for range 100 {
			time.Sleep(time.Minute)
			h.mock.Run("apple", orchard).End("SUCCESS")
		}
		h.start()
		h.wait()
		same(t, "log and files before", test.Kept(h.finished("apple", "1")), "log kept")

		back := test.Gone(t, h.database)
		old.Delete()
		time.Sleep(listing)
		back()
		h.wait()

		same(t, "log and files once the storage is back", test.Kept(h.finished("apple", "1")), "log deleted")
	})
}
