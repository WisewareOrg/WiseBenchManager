package main

import (
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// recorded is what a pipeline keeps of a build whose call of BitBake begins now, with the share of the processor that
// was in use then and the version of its software: what is in its image, and the kernel that it makes. The image has a
// thousand KiB for each version, and its only piece of software a hundred.
func recorded(processor, version string) []byte { return mock.Packed(record(processor, version)) }

// record are the files of recorded before they are packed.
func record(processor, version string) map[string]string {
	now := time.Now().Unix()
	const image = "buildhistory/images/apple/glibc/orchard-image/"
	files := mock.Signed(map[string]mock.Signature{mock.Stamp("kernel", "compile"): {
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
		records := recorded("0.5", "1")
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
		same(t, "its layers, while its run goes on", asks[boundary.BuildDetail](h, at).Layers, []boundary.ProductLayers{{Product: "Compile", Count: new(1)}})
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

func TestWhatBuildsMakeFromRunToRun(t *testing.T) {
	inHouse(t, func(h *house) {
		for _, version := range []string{"1", "2"} {
			run := h.mock.Run("apple", orchard)
			run.Console.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[` +
				`{"name":"orchard-image","image":true,"files":["out/*.img"]}]}]}]}`)
			run.Keep("records/apple.tar.gz", recorded("0.5", version))
			run.Keep("out/apple.img", []byte("image"))
			compile := run.Console.Stage(run.Console.Branch("apple"), "compile (apple)", "bigbox")
			prints := builtFrom(strings.Repeat(version, 40))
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

		images := asks[boundary.ImageRows](h, imagesAt(orchard, "apple", "0")).Rows
		builds := asks[boundary.ProductHistory](h, productAt(orchard, "apple", "orchard-image")).Builds
		second := asks[boundary.BuildDetail](h, buildAt("apple", "2", "apple.compile"))

		if len(images) != 2 || len(builds) != 2 || len(second.Images) != 1 {
			t.Fatalf("images %+v, builds %+v, images of the second build %+v: want two, two and one", images, builds, second.Images)
		}
		const kib = int64(1024)
		first := boundary.BuildPlace{Job: "apple", Run: "1", Part: "apple.compile"}
		same(t, "the second image", second.Images, []boundary.BuildImage{{
			Name: "orchard-image", Bytes: new(2000 * kib), Software: []boundary.Software{{Name: "libfruit", Software: "fruit", Version: "2", Bytes: new(200 * kib)}},
			Since: &first, Changes: []boundary.Change{{Name: "libfruit", Was: new("1"), Now: new("2")}},
		}})
		same(t, "its size, and how much it grew", []any{images[0].Bytes, images[0].Grew, images[0].Sized}, []any{new(2000 * kib), new(1000 * kib), true})
		same(t, "what made the difference", images[0].Changes, []boundary.SoftwareChange{{Software: "fruit", Was: new("1"), Now: new("2"), Grew: new(100 * kib)}})
		sizes := asks[boundary.ImageHistory](h, imageAt(orchard, "apple", "orchard-image"))
		if len(sizes.Images) != 2 {
			t.Fatalf("sizes %+v, want those of two images", sizes)
		}
		same(t, "size of each image", []*int64{sizes.Images[0].Bytes, sizes.Images[1].Bytes}, []*int64{new(1000 * kib), new(2000 * kib)})
		same(t, "size of the software in each", sizes.Software, []boundary.SoftwareHistory{{Software: "fruit", Version: new("2"), Bytes: []*int64{new(100 * kib), new(200 * kib)}}})
		same(t, "the outputs it made again", second.Outputs, []boundary.Output{{Software: "kernel", Step: "package"}})
		made := asks[boundary.MadeAgain](h, rebuiltAt(orchard, "apple"))
		same(t, "what was made again for that kind of machine", made, boundary.MadeAgain{Runs: 2, Software: []boundary.SoftwareMadeAgain{{Software: "kernel", Ms: 60_000, Runs: 2}}})
		same(t, "the layer that changed", second.Layers, []boundary.ProductLayers{{
			Product: "orchard-image", Count: new(2), Since: &boundary.BuildPlace{Job: "apple", Run: "1", Part: "apple.compile"},
			Changes: []boundary.LayerChange{{Layer: "meta-orchard", Was: new(strings.Repeat("1", 40)), Now: new(strings.Repeat("2", 40))}},
		}})
		same(t, "builds, the oldest first", []string{builds[0].Run, builds[1].Run}, []string{"1", "2"})
		same(t, "share that was found", *builds[0].Share, 0.75)
		kept := map[string]*bool{}
		for _, f := range asks[boundary.Run](h, runAt("apple", "1")).Files {
			kept[f.Path] = f.Image
		}
		same(t, "files, and whether each is an image", kept, map[string]*bool{"records/apple.tar.gz": new(false), "out/apple.img": new(true)})
	})
}

func TestAnArchiveThatCannotBeHad(t *testing.T) {
	const archive = "records/apple.tar.gz"
	for name, how := range map[string]mock.How{"Jenkins refuses it": mock.Refuses, "Jenkins hangs": mock.Hangs, "it breaks off": mock.BreaksOff} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				run := h.mock.Run("apple", orchard)
				run.Keep(archive, recorded("0.5", "1"))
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
	t.Run("only its signatures are damaged", func(t *testing.T) {
		inHouse(t, func(h *house) {
			var logged strings.Builder
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			files := record("0.5", "1")
			delete(files, "signatures.zst")
			run := h.mock.Run("apple", orchard)
			run.Keep(archive, mock.Packed(files))
			baked(run, run.Console.Branch("apple"), "compile")
			run.End("SUCCESS")
			h.start()
			h.wait()
			h.wait()

			same(t, "what the build did", h.did("apple", "1", "apple.compile"), bothSteps+"; processor 0.5")
			same(t, "its dependencies", asks[boundary.Graph](h, needsAt("apple", "1", "apple.compile")).Software, []string(nil))
			same(t, "how often Jenkins was asked for the archive", h.mock.Asked("/jenkins/job/apple/1/artifact"), 1)
			if got := strings.Count(logged.String(), archive+" of apple #1: the signatures cannot be read"); got != 1 {
				t.Errorf("%d lines in the log tell of the damaged signatures, want 1:\n%s", got, logged.String())
			}
		})
	})
}

func TestEachBuildHasItsOwnArchive(t *testing.T) {
	inHouse(t, func(h *house) {
		run := h.mock.Run("apple", orchard)
		c := run.Console
		apple := c.Branch("apple")
		run.Keep("records/apple.tar.gz", recorded("0.1", "1"))
		baked(run, apple, "image (apple)")
		run.Keep("records/apple~2.tar.gz", recorded("0.2", "1"))
		baked(run, apple, "debug image (apple)")
		check := c.Step(c.Stage(apple, "check (apple)", "rig"), append([]string{"+ pytest -v checks", "===== test session starts =====",
			"collected 1 item", "checks/test_a.py::test_build "}, mock.Bitbake(true)...)...)
		time.Sleep(time.Minute)
		c.Line(check, "PASSED [100%]")
		c.Line(check, "===== 1 passed in 60.00s =====")
		run.Keep("records/pear.tar.gz", recorded("0.3", "1"))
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
