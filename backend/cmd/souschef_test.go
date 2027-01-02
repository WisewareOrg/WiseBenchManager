package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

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

// assertPast fails the test at each address whose answer is not the one wanted.
func (h *house) assertPast(want map[string]string) {
	h.t.Helper()
	got := h.past()
	same(h.t, "the addresses of the past", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	for address := range want {
		same(h.t, address, got[address], want[address])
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
			inHouse(t, func(t *testing.T, h *house) {
				runs := []*mock.Run{
					h.mock.BuiltAndTested("apple", orchard), h.mock.Ended("clover", meadow, "SUCCESS"), h.mock.BuiltAndTested("apple", orchard),
				}
				h.start()
				h.wait()
				before := h.undisturbed((*house).wait)

				disturb(h, runs)
				h.wait()

				h.assertPast(before)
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

// takesIn waits until the first runs of the job apple have been read whole and stored. Of a run that was only listed it is not
// known which files it has.
func (h *house) takesIn(runs int) {
	h.t.Helper()
	for n := range runs {
		address := runAt("apple", fmt.Sprint(n+1))
		h.soon(address+" is taken in", func() bool {
			return h.status(address) == http.StatusOK && asks[boundary.Run](h, address).Files != nil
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

	h.assertPast(before)
	same(t, "what the build of the unfinished run waited for", waits(), waited)
	kill(t, program)
}
