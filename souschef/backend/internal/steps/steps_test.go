package steps

import (
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
)

const opens = "===== test session starts ====="

// lines are what a step printed, one every second.
func lines(text ...string) []console.Line {
	o := mock.Output{}
	for i, l := range text {
		o.At(i, l)
	}
	return o
}

func read(text ...string) Step {
	return Read(console.Step{ID: 1, Command: "run", Lines: lines(text...)}, false, false)
}

func view(text ...string) boundary.StepView {
	s := read(text...)
	return s.View()
}

func TestAStepEndsAsItsOutputSays(t *testing.T) {
	bake := []string{"Parsing recipes...done.", "Sstate summary: Wanted 1 Local 1 Mirrors 0 Missed 0 Current 0 (100% match, 100% complete)"}
	closing := "NOTE: Tasks Summary: Attempted 1 tasks of which 0 didn't need to be rerun and "
	for name, c := range map[string]struct {
		text                  []string
		failed, open, aborted bool
		want                  boundary.State
	}{
		"a step still printing":                             {text: []string{"+ ls"}, open: true, want: boundary.StateRunning},
		"a step that ended well":                            {text: []string{"+ ls"}, want: boundary.StatePassed},
		"a step that failed":                                {text: []string{"+ ls"}, failed: true, want: boundary.StateFailed},
		"a step that failed in a run stopped by hand":       {text: []string{"+ ls"}, failed: true, aborted: true, want: boundary.StateAborted},
		"BitBake that finished":                             {text: append(bake, closing+"all succeeded."), want: boundary.StatePassed},
		"BitBake with failed tasks":                         {text: append(bake, closing+"1 failed."), want: boundary.StateFailed},
		"BitBake cut off in a run stopped by hand":          {text: bake, failed: true, aborted: true, want: boundary.StateAborted},
		"BitBake that left no sign of how it ended":         {text: bake, want: boundary.StateUnknown},
		"BitBake that goes on":                              {text: bake, open: true, want: boundary.StateRunning},
		"BitBake whose closing line was lost, but an error": {text: append(bake, "ERROR: no"), want: boundary.StateFailed},
		"pytest that goes on":                               {text: []string{opens}, open: true, want: boundary.StateRunning},
		"pytest that closed with all passing":               {text: []string{opens, "===== 1 passed in 1.00s ====="}, want: boundary.StatePassed},
		"pytest that closed with a failure":                 {text: []string{opens, "t/test_a.py::test_x FAILED [100%]", "===== 1 failed in 1.00s ====="}, want: boundary.StateFailed},
		"pytest whose closing line counts a failure no listed test shows": {
			text: []string{opens, "===== 1 failed in 1.00s ====="}, want: boundary.StateFailed,
		},
		"pytest whose closing line counts an error no listed test shows": {
			text: []string{opens, "===== 1 error in 1.00s ====="}, want: boundary.StateFailed,
		},
		"pytest that passed in a step that failed for another reason": {
			text: []string{opens, "t/test_a.py::test_x PASSED [100%]", "===== 1 passed in 1.00s ====="}, failed: true, want: boundary.StatePassed,
		},
		"pytest cut off in a run stopped by hand":       {text: []string{opens}, aborted: true, want: boundary.StateAborted},
		"pytest whose step failed":                      {text: []string{opens}, failed: true, want: boundary.StateFailed},
		"pytest with a failed test and no closing line": {text: []string{opens, "t/test_a.py::test_x FAILED [100%]"}, want: boundary.StateFailed},
		"pytest that said nothing of how it ended":      {text: []string{opens}, want: boundary.StateUnknown},
	} {
		s := Read(console.Step{ID: 1, Command: "run", Lines: lines(c.text...), Failed: c.failed}, c.open, c.aborted)
		if s.State != c.want {
			t.Errorf("%s: %s, want %s", name, s.State, c.want)
		}
	}
}

func TestACachePushIsReadFromItsReport(t *testing.T) {
	s := read("+ push", "sstate push to http://cache: scanned 9; uploaded 2 (1 MiB); already present 7; failed 1")
	if s.Push == nil || *s.Push != (boundary.CachePush{Scanned: 9, Uploaded: 2, Present: 7, Failed: 1}) {
		t.Errorf("got %+v", s.Push)
	}
	if read("+ ls").Push != nil {
		t.Error("a push where none was reported")
	}
}

func TestABitBakeCallIsShownByWhatRunsAndWhatWentWrong(t *testing.T) {
	text := []string{
		"Parsing recipes...done.", "NOTE: Running task 1 of 2 (/w/meta/recipes/lib/lib_1.0.bb:do_compile)",
		"NOTE: recipe lib-1.0-r0: task do_compile: Started", "NOTE: recipe lib-1.0-r0: task do_compile: Failed",
		"NOTE: recipe app-1.0-r0: task do_compile: Started",
	}
	long := "WARNING: " + strings.Repeat("é", 250)
	for i := range 4 {
		text = append(text, "WARNING: slow "+string(rune('a'+i)))
	}
	text = append(text, long)
	for i := range 6 {
		text = append(text, "ERROR: broke "+string(rune('a'+i)))
	}
	v := view(text...).Bitbake
	if len(v.Running) != 1 || v.Running[0].Task != "do_compile" {
		t.Errorf("running %+v", v.Running)
	}
	if len(v.FailedTasks) != 1 || v.FailedTasks[0] != "lib:do_compile" {
		t.Errorf("failed %v", v.FailedTasks)
	}
	if v.WarningCount != 5 || len(v.Warnings) != 3 || v.ErrorCount != 6 || len(v.Errors) != 5 {
		t.Errorf("warnings %d of %d, errors %d of %d", len(v.Warnings), v.WarningCount, len(v.Errors), v.ErrorCount)
	}
	if got := cut(long); len([]rune(got)) != 201 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long line is cut to its first 200 characters and an ellipsis: %d", len([]rune(got)))
	}
}

func TestPytestShowsTestsFilesAndFailuresNoTestClaims(t *testing.T) {
	v := view(opens, "t/test_a.py ..F [100%]", "===== FAILURES =====", "_____ TestA.test_lost _____",
		"E   it fell", "===== 1 failed, 2 passed in 1.00s =====").Pytest
	if len(v.Files) != 1 || v.Files[0].File != "t/test_a.py" || v.Files[0].Suite != "A" ||
		len(v.Files[0].Results) != 3 || v.Files[0].Results[2] != boundary.CellStateFailed {
		t.Errorf("files %+v", v.Files)
	}
	if len(v.Unnamed) != 1 || v.Unnamed[0].ID != "TestA.test_lost" || v.Unnamed[0].Name != "Lost" {
		t.Errorf("unnamed %+v", v.Unnamed)
	}
}

func TestPytestReadsWhatItsOutputLeavesOpen(t *testing.T) {
	for name, c := range map[string]struct {
		text []string
		want string
	}{
		"a test id whose brackets do not close is no test": {
			text: []string{opens, "t/test_a.py::test_x[a[b]"}, want: "",
		},
		"a line that begins like the collection line is not it": {
			text: []string{opens, "collecting tests", "t/test_a.py::test_x PASSED"}, want: "t/test_a.py::test_x",
		},
		"a test that never reported a result when the next one began": {
			text: []string{opens, "t/test_a.py::test_x ", "t/test_a.py::test_y PASSED"}, want: "t/test_a.py::test_x error no result reported",
		},
		"a summary of another kind is skipped": {
			text: []string{opens, "t/test_a.py::test_x PASSED", "===== warnings summary =====", "t/test_a.py::test_z PASSED"},
			want: "t/test_a.py::test_x passed",
		},
	} {
		p := read(c.text...).Pytest
		got := ""
		if len(p.Tests) > 0 {
			got = p.Tests[0].ID + " " + p.Tests[0].Outcome
			if p.Tests[0].Message != nil {
				got += " " + *p.Tests[0].Message
			}
		}
		if !strings.HasPrefix(got, c.want) || (c.want == "" && got != "") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if name[0] == 'a' && strings.Contains(name, "summary") && len(p.Tests) != 1 {
			t.Errorf("%s: %d tests", name, len(p.Tests))
		}
	}
}

func TestAFailureTakesItsPlaceFromTheLastLineThatRaised(t *testing.T) {
	p := read(opens, "t/test_a.py::TestA::test_x FAILED [100%]", "===== FAILURES =====", "_____ TestA.test_x _____",
		"E   it fell", "lib/helper.py:7: ValueError", "===== 1 failed in 1.00s =====").Pytest
	if p.Tests[0].Brief == nil || p.Tests[0].Brief.At == nil || *p.Tests[0].Brief.At != "lib/helper.py:7" {
		t.Errorf("brief %+v", p.Tests[0].Brief)
	}
}

func TestAFailureTheSummaryNamesButNoListedTestClaimsKeepsItsMessage(t *testing.T) {
	p := read(opens, "===== FAILURES =====", "_____ TestA.test_lost _____", "E   it fell", "===== short test summary info =====",
		"FAILED t/test_a.py::TestA::test_lost - it fell", "===== 1 failed in 1.00s =====").Pytest
	if len(p.Unnamed) != 1 || p.Unnamed[0].Message == nil || *p.Unnamed[0].Message != "it fell" {
		t.Errorf("unnamed %+v", p.Unnamed)
	}
}

func TestTheReportCompletesWhatTheConsoleLost(t *testing.T) {
	report := &Report{}
	report.Suites = append(report.Suites, struct {
		Cases []Case `json:"cases"`
	}{Cases: []Case{
		{Class: "t.test_a", Name: "test_x", Status: "PASSED", Duration: 1.5},
		{Class: "t.test_a", Name: "test_x", Status: "PASSED", Duration: 9},
		{Class: "t.test_a.TestA", Name: "test_lost", Status: "FAILED", Details: "it fell\nfar", Trace: "from the tree\nit fell"},
		{Class: "t.test_a.TestA", Name: "test_odd", Status: "FIXED"},
		{Class: "t.test_a", Name: "test_skip", Status: "SKIPPED"},
		{Class: "t.test_b", Name: "test_other", Status: "PASSED"},
	}})
	s := read(opens, "t/test_a.py::test_x PASSED [ 50%]", "===== FAILURES =====", "_____ TestA.test_lost _____", "E   it fell",
		"===== 1 failed, 1 passed in 1.00s =====")
	s.Complete(report)
	var got []string
	for _, x := range s.Pytest.Tests {
		got = append(got, x.ID+" "+x.Outcome)
	}
	want := "t/test_a.py::TestA::test_lost failed,t/test_a.py::TestA::test_odd passed,t/test_a.py::test_skip skipped,t/test_a.py::test_x passed"
	if strings.Join(got, ",") != want {
		t.Errorf("got %v", got)
	}
	lost := s.Pytest.Tests[0]
	if lost.Message == nil || *lost.Message != "it fell" || lost.Brief == nil {
		t.Errorf("the failure the console held was lost: %+v", lost)
	}
	if x := s.Pytest.Tests[3]; x.Took == nil || *x.Took != 1500 {
		t.Errorf("the first of two reports of a test is taken: %+v", x.Took)
	}
}

func TestOutputOfATestComesFromTheConsoleAndElseTheReport(t *testing.T) {
	report := &Report{}
	report.Suites = append(report.Suites, struct {
		Cases []Case `json:"cases"`
	}{Cases: []Case{{Class: "t.test_a.TestA", Name: "test_x", Status: "FAILED", Trace: "tree 1\ntree 2"}}})
	s := read(opens, "t/test_a.py::TestA::test_x ", "it printed", "FAILED [ 50%]", "t/test_a.py::TestA::test_y PASSED",
		"===== FAILURES =====", "_____ TestA.test_y _____", "E   from the console", "===== 1 failed, 1 passed in 1.00s =====")
	out, failure, ok := s.Output("t/test_a.py::TestA::test_x", report)
	if !ok || len(out) != 1 || out[0] != "it printed" || strings.Join(failure, "|") != "tree 1|tree 2" {
		t.Errorf("from the report: %v %v %v", out, failure, ok)
	}
	if _, failure, _ := s.Output("t/test_a.py::TestA::test_y", nil); len(failure) != 1 || failure[0] != "E   from the console" {
		t.Errorf("from the console: %v", failure)
	}
	if _, _, ok := s.Output("t/test_a.py::none", report); ok {
		t.Error("a test that is not there")
	}
	plain := read("+ ls")
	if _, _, ok := plain.Output("t/test_a.py::test_x", report); ok {
		t.Error("a step that ran no pytest")
	}
}
