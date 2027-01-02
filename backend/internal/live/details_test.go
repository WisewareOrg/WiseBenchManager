package live_test

import (
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// What two builds are compared by is tested in store. Here it is what reaches it of the log and the records of each.
func TestWhatBuildsMakeFromRunToRun(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		for _, version := range []string{"1", "2"} {
			run := h.mock.Run("apple", orchard)
			run.Console.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[` +
				`{"name":"orchard-image","image":true,"files":["out/*.img"]}]}]}]}`)
			run.Keep("records/apple.tar.gz", mock.Recorded("0.5", version))
			run.Keep("out/apple.img", []byte("image"))
			compile := run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "bigbox")
			prints := mock.BuiltFrom(strings.Repeat(version, 40))
			ends := slices.IndexFunc(prints, func(line string) bool { return strings.HasSuffix(line, "do_compile: Succeeded") })
			prints = slices.Insert(prints, ends+1, "NOTE: recipe kernel-6.1-r0: task do_package: Started", "NOTE: recipe kernel-6.1-r0: task do_package: Succeeded")
			baker := run.Console.Step(compile, prints[:ends]...)
			time.Sleep(time.Minute)
			for _, line := range prints[ends:] {
				run.Console.Line(baker, line)
			}
			run.End("SUCCESS")
			time.Sleep(time.Hour)
		}
		h.start()
		h.wait()

		second := h.built("apple", "2", "apple.compile")
		builds := stored(h.past.Builds(t.Context(), orchard, "apple", "0"))(t).Rows

		if len(builds) != 2 {
			t.Fatalf("builds %+v, want two", builds)
		}
		const kib = int64(1024)
		first := boundary.BuildPlace{Job: "apple", Run: "1", Part: "apple.compile"}
		same(t, "the second image", second.Images, []boundary.BuildImage{{
			Name: "orchard-image", Bytes: new(2000 * kib), Software: []boundary.Software{{Name: "libfruit", Software: "fruit", Version: "2", Bytes: new(200 * kib)}},
			Since: &first, Changes: []boundary.Change{{Name: "libfruit", Was: new("1"), Now: new("2")}},
		}})
		same(t, "outputs it looked for and found", builds[0].Lookups, &boundary.Lookups{Wanted: 4, Found: 3})
		same(t, "the outputs it made again", second.Outputs, []boundary.Output{{Software: "kernel", Step: "package"}})
		made := stored(h.past.Rebuilt(t.Context(), orchard, "apple"))(t)
		same(t, "what was made again for that kind of machine", made, &boundary.MadeAgain{Runs: 2, Software: []boundary.SoftwareMadeAgain{{Software: "kernel", Ms: 60_000, Runs: 2}}})
		same(t, "the layer that changed", second.Layers, []boundary.ProductLayers{{
			Product: "orchard-image", Count: new(2), Since: &boundary.BuildPlace{Job: "apple", Run: "1", Part: "apple.compile"},
			Changes: []boundary.LayerChange{{Layer: "meta-orchard", Was: new(strings.Repeat("1", 40)), Now: new(strings.Repeat("2", 40))}},
		}})
		kept := map[string]*bool{}
		for _, f := range h.finished("apple", "1").Files {
			kept[f.Path] = f.Image
		}
		same(t, "files, and whether each is an image", kept, map[string]*bool{"records/apple.tar.gz": new(false), "out/apple.img": new(true)})
	})
}

func TestAnArchiveThatCannotBeHad(t *testing.T) {
	const archive = "records/apple.tar.gz"
	for name, how := range map[string]mock.How{"Jenkins refuses it": mock.Refuses, "Jenkins hangs": mock.Hangs, "it breaks off": mock.BreaksOff} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				run := h.mock.Run("apple", orchard)
				run.Keep(archive, mock.Recorded("0.5", "1"))
				run.Baked(run.Console.Branch("apple"), "compile")
				run.End("SUCCESS")
				h.mock.Fail("/jenkins/job/apple/1/artifact", how)
				h.start()
				h.wait()

				same(t, "the past", h.runs(orchard), []string{"apple 1 passed"})

				h.mock.Mend("/jenkins/job/apple/1/artifact")
				time.Sleep(time.Minute)
				h.wait()

				same(t, "what the build did, once its archive can be had", test.Did(h.built("apple", "1", "apple.compile")), mock.BitbakeDid+"; processor 0.5")
			})
		})
	}
	t.Run("it is damaged or holds too much", func(t *testing.T) {
		onMockClock(t, func(t *testing.T, h *reader) {
			for job, pack := range map[string]func(files map[string]string) []byte{
				"apple": mock.Packed, "pear": func(map[string]string) []byte { return []byte("no archive") },
				"plum": func(files map[string]string) []byte {
					files["zeros"] = string(make([]byte, 256<<20))
					return mock.Packed(files)
				},
			} {
				run := h.mock.Run(job, orchard)
				run.Keep(archive, pack(mock.Record("0.5", "1")))
				run.Baked(run.Console.Branch("apple"), "compile")
				run.End("SUCCESS")
			}
			h.start()
			h.wait()
			h.wait()

			for job, load := range map[string]string{"apple": "processor 0.5", "pear": "no load", "plum": "no load"} {
				same(t, "what the build of "+job+" did", test.Did(h.built(job, "1", "apple.compile")), mock.BitbakeDid+"; "+load)
				same(t, "how often Jenkins was asked for the archive of "+job, h.mock.Asked("/jenkins/job/"+job+"/1/artifact"), 1)
			}
		})
	})
	t.Run("only its signatures are damaged", func(t *testing.T) {
		onMockClock(t, func(t *testing.T, h *reader) {
			var logged strings.Builder
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			files := mock.Record("0.5", "1")
			delete(files, "signatures.zst")
			run := h.mock.Run("apple", orchard)
			run.Keep(archive, mock.Packed(files))
			run.Baked(run.Console.Branch("apple"), "compile")
			run.End("SUCCESS")
			h.start()
			h.wait()
			h.wait()

			same(t, "what the build did", test.Did(h.built("apple", "1", "apple.compile")), mock.BitbakeDid+"; processor 0.5")
			same(t, "its dependencies", stored(h.past.Graph(t.Context(), "apple", "1", "apple.compile"))(t).Software, []string(nil))
			same(t, "how often Jenkins was asked for the archive", h.mock.Asked("/jenkins/job/apple/1/artifact"), 1)
			if got := strings.Count(logged.String(), archive+" of apple #1: the signatures cannot be read"); got != 1 {
				t.Errorf("%d lines in the log tell of the damaged signatures, want 1:\n%s", got, logged.String())
			}
		})
	})
}

func TestEachBuildHasItsOwnArchive(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		run := h.mock.Run("apple", orchard)
		c := run.Console
		apple := c.Branch("apple")
		run.Keep("records/apple.tar.gz", mock.Recorded("0.1", "1"))
		run.Baked(apple, "image (apple)")
		run.Keep("records/apple~2.tar.gz", mock.Recorded("0.2", "1"))
		run.Baked(apple, "debug image (apple)")
		check := c.Step(c.Stage(apple, "check (apple)", "rig"), append([]string{"+ pytest -v checks", "===== test session starts =====",
			"collected 1 item", "checks/test_a.py::test_build "}, mock.Bitbake(true)...)...)
		time.Sleep(time.Minute)
		c.Line(check, "PASSED [100%]")
		c.Line(check, "===== 1 passed in 60.00s =====")
		run.Keep("records/pear.tar.gz", mock.Recorded("0.3", "1"))
		run.Baked(c.Branch("pear"), "image (pear)")
		run.End("SUCCESS")
		h.start()
		h.wait()

		got := map[string]string{}
		for _, b := range h.finished("apple", "1").Builds {
			got[b.Key] = test.Did(h.built("apple", "1", b.Key))
		}

		same(t, "what each build did", got, map[string]string{
			"apple.image": mock.BitbakeDid + "; processor 0.1", "apple.debug_image": mock.BitbakeDid + "; processor 0.2",
			"apple.check.build": mock.BitbakeDid + "; no load", "pear.image": mock.BitbakeDid + "; processor 0.3",
		})
	})
}
