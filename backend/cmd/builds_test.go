package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// recorded is what a pipeline keeps of a build whose call of BitBake begins now, with the share of the processor that
// was in use then.
func recorded(processor string) []byte {
	now := time.Now().Unix()
	return mock.Packed(map[string]string{
		"tmp/buildstats/now/build_stats":           fmt.Sprintf("Build Started: %d.00 \n", now),
		"tmp/buildstats/now/reduced_proc_stat.log": fmt.Sprintf("%d\n%s 0 0\n\n", now, processor),
	})
}

// did says what is told of a build: its steps in their order, and the use of the processor as it began.
func (h *house) did(job, run, part string) string {
	h.t.Helper()
	got := asks[boundary.BuildDetail](h, buildAt(job, run, part))
	var steps []string
	for _, s := range got.Steps {
		steps = append(steps, fmt.Sprintf("%s %s %s", s.Software, s.Step, s.State))
	}
	out := strings.Join(steps, ", ")
	if got.Load == nil || len(got.Load.Processor) == 0 || got.Load.Processor[0] == nil {
		return out + "; no load"
	}
	return fmt.Sprintf("%s; processor %g", out, *got.Load.Processor[0])
}

// baked runs BitBake for a minute in a stage of its own.
func baked(run *mock.Run, lane int, stage string) {
	baker := run.Console.Step(run.Console.Stage(lane, stage, "bigbox"), mock.Bitbake(true)...)
	time.Sleep(time.Minute)
	run.Console.Line(baker, "packed")
}

const bothSteps = "lib package_setscene passed, kernel compile passed"

func TestWhatABuildDidIsKeptAsSoonAsItEnds(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		records := recorded("0.5")
		b := h.bakes("apple", orchard)
		h.wait()
		at := buildAt("apple", "1", "apple.compile")
		same(t, "status while the build goes on", h.status(at), http.StatusNotFound)

		b.says(ends("lib", "compile"), closes)
		b.run.Console.End(b.compile)
		h.wait()

		const steps = "kernel compile passed, lib compile passed"
		same(t, "what the build did, before its archive is there", h.did("apple", "1", "apple.compile"), steps+"; no load")

		b.run.Keep("records/apple.tar.gz", records)
		h.wait()

		const all = steps + "; processor 0.5"
		same(t, "what the build did, while its run goes on", h.did("apple", "1", "apple.compile"), all)
		same(t, "status of a test run that has not started", h.status(buildAt("apple", "1", "apple.check")), http.StatusNotFound)

		b.run.DropFiles()
		h.stop()
		h.start()
		h.wait()

		same(t, "what the build did, after a restart and without its archive", h.did("apple", "1", "apple.compile"), all)

		b.run.End("SUCCESS")
		h.wait()

		same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})
		same(t, "what the build did, once its run has ended", h.did("apple", "1", "apple.compile"), all)
	})
}

func TestAnArchiveThatCannotBeHad(t *testing.T) {
	const archive = "records/apple.tar.gz"
	for name, how := range map[string]mock.How{"Jenkins refuses it": mock.Refuses, "Jenkins hangs": mock.Hangs, "it breaks off": mock.BreaksOff} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				run := h.mock.Run("apple", orchard)
				run.Keep(archive, recorded("0.5"))
				baked(run, run.Console.Branch("apple"), "compile")
				run.End("SUCCESS")
				h.mock.Fail("/jenkins/job/apple/1/artifact", how)
				h.start()
				h.wait()

				same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})

				h.mock.Mend("/jenkins/job/apple/1/artifact")
				time.Sleep(time.Minute)
				h.wait()

				same(t, "what the build did, once its archive can be had", h.did("apple", "1", "apple.compile"), bothSteps+"; processor 0.5")
			})
		})
	}
	t.Run("it is damaged", func(t *testing.T) {
		inHouse(t, func(h *house) {
			run := h.mock.Run("apple", orchard)
			run.Keep(archive, []byte("no archive"))
			baked(run, run.Console.Branch("apple"), "compile")
			run.End("SUCCESS")
			h.start()
			h.wait()
			h.wait()

			same(t, "what the build did", h.did("apple", "1", "apple.compile"), bothSteps+"; no load")
			same(t, "how often Jenkins was asked for the archive", h.mock.Asked("/jenkins/job/apple/1/artifact"), 1)
		})
	})
}

func TestEachBuildHasItsOwnArchive(t *testing.T) {
	inHouse(t, func(h *house) {
		run := h.mock.Run("apple", orchard)
		c := run.Console
		apple := c.Branch("apple")
		run.Keep("records/apple.tar.gz", recorded("0.1"))
		baked(run, apple, "image (apple)")
		run.Keep("records/apple~2.tar.gz", recorded("0.2"))
		baked(run, apple, "debug image (apple)")
		check := c.Step(c.Stage(apple, "check (apple)", "rig"), append([]string{"+ pytest -v checks", "===== test session starts =====",
			"collected 1 item", "checks/test_a.py::test_build "}, mock.Bitbake(true)...)...)
		time.Sleep(time.Minute)
		c.Line(check, "PASSED [100%]")
		c.Line(check, "===== 1 passed in 60.00s =====")
		run.Keep("records/pear.tar.gz", recorded("0.3"))
		baked(run, c.Branch("pear"), "image (pear)")
		run.End("SUCCESS")
		h.start()
		h.wait()

		got := map[string]string{}
		for _, b := range asks[boundary.Run](h, runAt("apple", "1")).Builds {
			got[b.Key] = h.did("apple", "1", b.Key)
		}

		same(t, "what each build did", got, map[string]string{
			"apple.image": bothSteps + "; processor 0.1", "apple.debug_image": bothSteps + "; processor 0.2",
			"apple.check.build": bothSteps + "; no load", "pear.image": bothSteps + "; processor 0.3",
		})
	})
}
