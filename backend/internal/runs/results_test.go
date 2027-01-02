package runs

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	shared "github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

func TestEachResultGoesToTheTestRunItCameFrom(t *testing.T) {
	quiet := func(file, dot, counts string) []string {
		return []string{"+ pytest -q checks", opens, file + " " + dot + " [100%]", "===== " + counts + " in 1.00s ====="}
	}
	suite := func(stage int, class, status string) mock.Suite {
		return mock.Suite{In: []int{stage}, Cases: []mock.Case{{Class: class, Name: "test_x", Status: status}}}
	}
	for name, row := range map[string]struct {
		happens func(r *mock.Run, c *mock.Console)
		want    map[string][]string
	}{
		"two machines with the same tests": {func(r *mock.Run, c *mock.Console) {
			apple := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(apple, quiet("checks/test_a.py", ".", "1 passed")...)
			pear := c.Stage(c.Branch("pear"), "check (pear)", "bigbox")
			c.Step(pear, quiet("checks/test_a.py", "s", "1 skipped")...)
			r.Report(suite(pear, "checks.test_a", "SKIPPED"), suite(apple, "checks.test_a", "PASSED"))
		}, map[string][]string{"apple.check": {"checks/test_a.py::test_x passed"}, "pear.check": {"checks/test_a.py::test_x skipped"}}},
		"two sessions in one stage": {func(r *mock.Run, c *mock.Console) {
			check := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(check, quiet("checks/test_a.py", ".", "1 passed")...)
			c.Step(check, quiet("checks/test_b.py", "s", "1 skipped")...)
			r.Report(suite(check, "checks.test_b", "SKIPPED"), suite(check, "checks.test_a", "PASSED"))
		}, map[string][]string{"apple.check": {"checks/test_a.py::test_x passed"}, "apple.check~2": {"checks/test_b.py::test_x skipped"}}},
		"a test run without the output of pytest": {func(r *mock.Run, c *mock.Console) {
			c.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"check","kind":"test"}]}]}`)
			check := c.Stage(c.Branch("apple"), "check (apple)", "bigbox")
			c.Step(check, "+ make check")
			r.Report(suite(check, "Orchard", "PASSED"))
		}, map[string][]string{"apple.check": {"Orchard::test_x passed"}}},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				row.happens(r, r.Console)
				r.End("SUCCESS")
			})

			same(t, "results", results(run), row.want)
			for _, x := range run.Tests {
				same(t, "state of "+x.Key, x.State, boundary.PartStatePassed)
			}
		})
	}
}

func TestTheResultsOfATestRun(t *testing.T) {
	const file = "checks/quick/test_a.py"
	each := pytest("collecting ... collected 8 items / 1 deselected / 7 selected", file+"::test_ok PASSED [ 14%]", file+"::TestA::test_error[X-1] ERROR [ 28%]",
		file+"::test_skip SKIPPED (no ladder) [ 42%]", file+"::test_bad FAILED [ 57%]", file+"::test_xfail XFAIL [ 71%]", file+"::test_xpass XPASS [ 85%]")
	inOrder := []string{
		file + "::test_ok passed", file + "::TestA::test_error[X-1] error", file + "::test_skip skipped", file + "::test_bad failed",
		file + "::test_xfail skipped", file + "::test_xpass passed",
	}
	fails := func(r *mock.Run, step int) {
		r.Console.Fail(step, 1)
		r.End("FAILURE")
	}
	passes := func(r *mock.Run, _ int) { r.End("SUCCESS") }
	even, odd := "_ _ _ _ ", "_ _ _ _ _" // pytest writes it between two frames of a trace
	for name, c := range map[string]struct {
		prints []string
		report []mock.Case
		// ends is nil for a run that goes on.
		ends func(r *mock.Run, step int)
		// total is how many tests there are, or a dash where nobody knows; empty where a row does not ask.
		total string
		want  []string
	}{
		"each kind, in a run that has ended": {
			prints: append(slices.Clone(each), file+"::test_last PASSED [100%]", "===== 1 failed, 2 passed, 1 skipped, 1 deselected, 1 xfailed, 1 xpassed, 1 error in 9.00s ====="),
			ends:   fails, total: "7", want: append(slices.Clone(inOrder), file+"::test_last passed"),
		},
		"each kind, while the last test is on": {
			prints: append(slices.Clone(each), file+"::test_last "), total: "7", want: append(slices.Clone(inOrder), file+"::test_last running"),
		},
		"a run cut short": {
			prints: append(slices.Clone(each), file+"::test_last "),
			ends:   func(r *mock.Run, step int) { r.Console.Abort(step); r.End("ABORTED") },
			total:  "7", want: append(slices.Clone(inOrder), file+"::test_last unfinished"),
		},
		"no results at all": {prints: pytest(), ends: fails, total: "-"},
		"dots, of which pytest names the failures alone": {
			prints: pytest("collected 3 items", file+" .F. [100%]", "===== FAILURES =====", "_____ test_bad _____", "E   it fell",
				"===== short test summary info =====", "FAILED "+file+"::test_bad - it fell", "===== 1 failed, 2 passed in 1.00s ====="),
			ends: fails, total: "3", want: []string{file + "::test_bad failed: E   it fell"},
		},
		"dots alone": {
			prints: pytest("collected 3 items", file+" ... [100%]", "===== 3 passed in 1.00s ====="), ends: passes, total: "3",
		},
		"a failure that only a heading names": {
			prints: pytest("collected 2 items", file+" .F [100%]", "===== FAILURES =====", "_____ TestA.test_b _____", "E   it fell",
				"===== 1 failed, 1 passed in 1.00s ====="),
			total: "2", want: []string{"TestA::test_b failed: E   it fell"},
		},
		"the same, and the report names it too": {
			prints: pytest("collected 1 item", file+" F [100%]", "===== FAILURES =====", "_____ TestA.test_b _____", "E   it fell", "===== 1 failed in 1.00s ====="),
			report: []mock.Case{{Class: "checks.quick.test_a.TestA", Name: "test_b", Status: "FAILED"}},
			ends:   fails, total: "1", want: []string{file + "::TestA::test_b failed: E   it fell"},
		},
		"a trace with lines of an even and an odd width between its frames": {
			prints: pytest("collecting ... collected 1 item", file+"::test_b FAILED [100%]", "===== FAILURES =====", "_____ test_b _____",
				"    climb()", even, "    reach()", odd, "E   it fell", "===== 1 failed in 1.00s ====="),
			total: "1", want: []string{file + "::test_b failed:     climb()\n" + even + "\n    reach()\n" + odd + "\nE   it fell"},
		},
		"a test that the report holds twice, as it failed and then stopped on an error while it cleared up": {
			prints: pytest("collected 1 item", file+" FE [100%]", "===== 1 failed, 1 error in 1.00s ====="),
			report: []mock.Case{
				{Class: "checks.quick.test_a", Name: "test_x", Status: "FAILED", Details: "it fell"},
				{Class: "checks.quick.test_a", Name: "test_x", Status: "FAILED", Details: "the rig is still on"},
			},
			ends: fails, total: "1", want: []string{file + "::test_x failed: it fell"},
		},
		"a report with tests that the console lost": {
			prints: pytest(file+"::test_x PASSED [ 50%]", "===== 1 failed, 1 passed in 1.00s ====="),
			report: []mock.Case{
				{Class: "checks.quick.test_a", Name: "test_x", Status: "PASSED"},
				{Class: "checks.quick.test_a.TestA", Name: "test_lost", Status: "REGRESSION", Details: "it fell"},
				{Class: "checks.quick.test_a.TestA", Name: "test_mended", Status: "FIXED"},
			},
			ends: fails, total: "3",
			want: []string{file + "::test_x passed", file + "::TestA::test_lost failed: it fell", file + "::TestA::test_mended passed"},
		},
		"a report, and a session that says nothing of its end": {
			prints: pytest(file + "::test_x PASSED"),
			report: []mock.Case{
				{Class: "checks.quick.test_a", Name: "test_x", Status: "PASSED"}, {Class: "checks.quick.test_a", Name: "test_y", Status: "PASSED"},
			},
			ends: passes, total: "2", want: []string{file + "::test_x passed", file + "::test_y passed"},
		},
		"a test whose brackets do not close is no test": {prints: pytest(file + "::test_x[a[b]"), total: "-"},
		"a test that says nothing of its end before the next begins": {
			prints: pytest(file+"::test_x ", file+"::test_y PASSED"), total: "-", want: []string{file + "::test_x error", file + "::test_y passed"},
		},
		"a test that passes and then stops on an error while it clears up": {
			prints: pytest(file+"::test_x PASSED [ 50%]", file+"::test_x ERROR [ 50%]", file+"::test_y PASSED [100%]"),
			total:  "-", want: []string{file + "::test_x error", file + "::test_y passed"},
		},
		"a file that cannot be read is no test": {
			prints: pytest("collected 0 items / 1 error", "===== ERRORS =====", "_____ ERROR collecting "+file+" _____", "E   no such module", "===== 1 error in 1.00s ====="),
			total:  "-",
		},
		"a file that cannot be read beside one that can": {
			prints: pytest("collected 5 items / 1 error / 2 deselected / 3 selected", "===== 1 error in 1.00s ====="), total: "3",
		},
		"a summary of another kind holds no tests": {
			prints: pytest(file+"::test_x PASSED", "===== warnings summary =====", file+"::test_z PASSED"), total: "-", want: []string{file + "::test_x passed"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
				step := r.Console.Step(check, c.prints...)
				if c.report != nil {
					r.Report(mock.Suite{In: []int{check}, Cases: c.report})
				}
				if c.ends != nil {
					c.ends(r, step)
				}
			})

			same(t, "results", results(run), map[string][]string{"apple.check": c.want})
			if c.total != "" {
				same(t, "how many tests there are", shared.OrDash(only(t, run.Tests).Total), c.total)
			}
		})
	}
}

func TestWhatIsSaidOfAResult(t *testing.T) {
	const file = "checks/quick/test_a.py"
	// Each line is a second after the one before it, and the stage writes the first.
	ran := pytest(file+"::test_ok ", "warming up", "PASSED [ 25%]", file+"::TestA::test_bad[X-1] ", "FAILED [ 50%]")
	cut := append(slices.Clone(ran), file+"::test_mute ", file+"::test_last ")
	soFar := []string{
		file + " | test_ok | from 4 s | 2000 ms", file + " | TestA::test_bad[X-1] | from 7 s | 1000 ms",
		file + " | test_mute | from 9 s | - ms", file + " | test_last | from 10 s | - ms",
	}
	for name, c := range map[string]struct {
		prints []string
		report []mock.Case
		// ends is empty for a run that goes on.
		ends string
		want []string
	}{
		"a run that goes on": {cut, nil, "", soFar},
		"a run cut short":    {cut, nil, "ABORTED", soFar},
		"a run that has ended, with a report": {
			append(slices.Clone(ran), "===== FAILURES =====", "_____ TestB.test_lost _____", "E   it fell", "===== 2 failed, 2 passed in 1.00s ====="),
			[]mock.Case{{Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED", Seconds: 1.5}, {Class: "checks.quick.test_a", Name: "test_told", Status: "PASSED", Seconds: 3}},
			"FAILURE", []string{
				file + " | test_ok | from 4 s | 1500 ms", file + " | test_told | from - s | 3000 ms",
				file + " | TestA::test_bad[X-1] | from 7 s | 1000 ms", " | TestB::test_lost | from - s | - ms",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
				r.Console.Step(check, c.prints...)
				r.Report(mock.Suite{In: []int{check}, Cases: c.report})
				if c.ends != "" {
					r.End(c.ends)
				}
			})

			results := only(t, run.Tests).Results
			slices.SortFunc(results, func(a, b boundary.Result) int { return cmp.Compare(a.Order, b.Order) })
			var got []string
			for _, x := range results {
				from := "-"
				if x.StartedAt != 0 {
					from = fmt.Sprint((int64(x.StartedAt) - mock.Start.UnixMilli()) / 1000)
				}
				got = append(got, fmt.Sprintf("%s | %s | from %s s | %s ms", x.File, x.Name, from, shared.OrDash(x.Ms)))
			}
			same(t, "file, name, start and length of each test in the order they ran", got, c.want)
		})
	}
}

func TestTheReasonOfEachFailure(t *testing.T) {
	const file = "checks/quick/test_a.py"
	var long []string
	for n := range 250 {
		long = append(long, fmt.Sprintf("E   line %d", n))
	}
	prints := slices.Concat(
		pytest("collecting ... collected 8 items", file+"::test_skip SKIPPED (no ladder) [ 10%]", file+"::test_details FAILED [ 20%]", file+"::test_trace ERROR [ 40%]", file+"::test_long FAILED [ 60%]",
			file+"::test_silent FAILED [ 80%]", file+"::test_ok PASSED [ 90%]", file+"::TestA::test_setup ERROR [ 95%]", file+"::test_brackets[x] FAILED [100%]",
			"===== ERRORS =====", "_____ ERROR at setup of TestA.test_setup _____", "E   no rig",
			"===== FAILURES =====", "_____ test_brackets[x] _____", "E   ['scp', '-S']", "_____ test_details _____",
			"E   what the console has of it", "_____ test_long _____"), long,
		[]string{"===== short test summary info =====", "FAILED " + file + "::test_long - line 0", "FAILED " + file + "::test_brackets[x] - ExecutionError: ['scp', '-S']",
			"===== 4 failed, 1 passed, 1 skipped, 2 errors in 9.00s ====="})

	run := told(t, func(r *mock.Run) {
		check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
		r.Console.Fail(r.Console.Step(check, prints...), 1)
		of := func(name, details, trace string) mock.Case {
			return mock.Case{Class: "checks.quick.test_a", Name: name, Status: "FAILED", Details: details, Trace: trace}
		}
		r.Report(mock.Suite{In: []int{check}, Cases: []mock.Case{
			of("test_details", "took 61.2 s\nallowed are 60 s", "far\naway"), of("test_trace", "", "in the setup:\nno rig"),
			of("test_long", "", ""), of("test_silent", "", ""), {Class: "checks.quick.test_a", Name: "test_ok", Status: "PASSED"},
			{Class: "checks.quick.test_a", Name: "test_skip", Status: "SKIPPED"},
		}})
		r.End("FAILURE")
	})

	got := map[string]string{}
	for _, x := range only(t, run.Tests).Results {
		got[x.Name+" "+string(x.Outcome)] = shared.OrDash(x.Reason)
	}
	want := map[string]string{
		"test_details failed": "took 61.2 s\nallowed are 60 s", "test_trace error": "in the setup:\nno rig",
		"test_long failed": strings.Join(long, "\n"), "test_silent failed": "-", "test_ok passed": "-",
		"TestA::test_setup error": "E   no rig", "test_brackets[x] failed": "E   ['scp', '-S']",
		"test_skip skipped": "-", // only a failure has a reason
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		same(t, "reason of "+name, got[name], want[name])
	}
	same(t, "number of results", len(got), len(want))
}

func TestTheValuesThatATestMeasured(t *testing.T) {
	for name, c := range map[string]struct {
		properties map[string]string
		want       []string
	}{
		"with a largest, beside facts that have no limit": {
			map[string]string{"back_s": "28.7", "back_s_max": "60", "requirement": "REQ-011", "uptime_s": "15.07", "runs": "3", "kernel": "6.12.124-v8"},
			[]string{"back 28.7 s, max 60 by REQ-011"},
		},
		"with a smallest": {
			map[string]string{"free_mb": "120", "free_mb_min": "100.5", "requirement": "REQ-012"}, []string{"free 120 MB, min 100.5 by REQ-012"},
		},
		"with both, from one requirement": {
			map[string]string{"back_s": "41.5", "back_s_max": "60", "back_s_min": "1", "requirement": "REQ-012"},
			[]string{"back 41.5 s, max 60 by REQ-012, min 1 by REQ-012"},
		},
		"with both, from two requirements": {
			map[string]string{
				"back_s": "41.5", "back_s_max": "60", "back_s_max_requirement": "REQ-013", "back_s_min": "1",
				"cold_s": "50", "cold_s_max": "70", "cold_s_min": "2", "cold_s_min_requirement": "REQ-014", "requirement": "REQ-012",
			},
			[]string{"back 41.5 s, max 60 by REQ-013, min 1 by REQ-012", "cold 50 s, max 70 by REQ-012, min 2 by REQ-014"},
		},
		"with a limit whose requirement was not recorded": {
			map[string]string{"load": "2", "load_min": "-3.5", "other_max_requirement": "REQ-012"}, []string{"load 2 -, min -3.5 by -"},
		},
		"two that share a requirement, by their names": {
			map[string]string{"b": "2", "b_max": "0", "a": "1", "a_max": "3", "requirement": "REQ-012"},
			[]string{"a 1 -, max 3 by REQ-012", "b 2 -, max 0 by REQ-012"},
		},
		"two whose properties are in another order than their names": {
			map[string]string{"back_late": "1", "back_late_max": "3", "back_s": "2", "back_s_max": "4"}, []string{"back 2 s, max 4 by -", "back late 1 -, max 3 by -"},
		},
		"with an empty requirement": {
			map[string]string{"back_s": "2", "back_s_max": "4", "back_s_max_requirement": "", "back_s_min": "1", "requirement": ""}, []string{"back 2 s, max 4 by -, min 1 by -"},
		},
		"with every ending of a name": {
			map[string]string{
				"growth_mb": "4", "growth_mb_max": "20", "longest_off_s": "9", "longest_off_s_max": "10", "peak_use": "0.5", "peak_use_max": "0.9",
				"speed_kmh": "7", "speed_kmh_max": "8", "stalls": "0", "stalls_max": "0",
			},
			[]string{
				"growth 4 MB, max 20 by -", "longest off 9 s, max 10 by -", "peak use 0.5 -, max 0.9 by -", "speed kmh 7 -, max 8 by -", "stalls 0 -, max 0 by -",
			},
		},
		"with a limit that is no finite number": {
			map[string]string{
				"a_s": "1", "a_s_max": "inf", "b_s": "2", "b_s_max": "nan", "c_s": "3", "c_s_max": "None", "d_s": "4", "d_s_max": "-inf", "d_s_min": "2",
				"requirement": "REQ-012",
			},
			[]string{"a 1 s", "b 2 s", "c 3 s", "d 4 s, min 2 by REQ-012"},
		},
		"beside what is no finite number or is not there": {
			map[string]string{
				"a_s": "None", "a_s_max": "60", "b_s": "inf", "b_s_max": "60", "c_s": "nan", "c_s_max": "60", "d_s": "fast", "d_s_max": "60",
				"e_s": "", "e_s_max": "60", "f_s": "5", "f_s_max": "60", "g_s_max": "60",
			},
			[]string{"f 5 s, max 60 by -"},
		},
		"none, by a test of a requirement": {map[string]string{"requirement": "REQ-012"}, nil},
		"none":                             {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			run := told(t, func(r *mock.Run) {
				check := r.Console.Stage(r.Console.Branch("apple"), "check (apple)", "bigbox")
				r.Console.Step(check, passing()...)
				r.Report(mock.Suite{In: []int{check}, Cases: []mock.Case{{Class: "checks.quick.test_a", Name: "test_a", Status: "PASSED", Properties: c.properties}}})
				r.End("SUCCESS")
			})

			result := only(t, only(t, run.Tests).Results)

			var got []string
			for _, v := range result.Values {
				line := fmt.Sprintf("%s %v %s", v.Name, v.Value, shared.OrDash(v.Unit))
				for _, l := range v.Limits {
					line += fmt.Sprintf(", %s %v by %s", l.Kind, l.Bound, shared.OrDash(l.Requirement))
				}
				got = append(got, line)
				if v.Limits == nil {
					t.Errorf("the limits of %s are not a list", v.Name)
				}
			}
			same(t, "values", got, c.want)
			same(t, "requirement", shared.OrDash(result.Requirement), cmp.Or(c.properties["requirement"], "-"))
			if result.Values == nil {
				t.Error("the values are not a list")
			}
		})
	}
}
