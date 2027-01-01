package main

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

const bakeries = "/bakery/api/v1/orgs/org/projects"

// figure is a number of bytes as a test states it.
func figure(bytes *int64) string {
	if bytes == nil {
		return "not known"
	}
	return fmt.Sprint(*bytes)
}

// space is what a screen shows of each build cache, by project and kind.
func space(s *screen) map[string]string {
	s.t.Helper()
	out := map[string]string{}
	for _, c := range shown[boundary.Now](s, "now").Caches {
		text := fmt.Sprintf("holds %s, left %s", figure(c.Bytes), figure(c.Left))
		if c.Stale {
			text += ", out of date"
		} else if c.At != 0 {
			text += ", with a time that only an old figure has"
		}
		out[c.Project+" "+c.Kind] = text
	}
	return out
}

// output is the key under which bakery keeps an output of a piece of software.
func output(software, version string) string {
	return "00/sstate:" + software + ":apple-poky-linux:" + version + ":r0:apple:12:ab12_package.tar.zst"
}

// fills is what a screen shows of the contents of each build cache: its space, and that of each piece of software.
func fills(s *screen) map[string]string {
	s.t.Helper()
	out := map[string]string{}
	for _, c := range shown[boundary.Now](s, "now").Caches {
		software := "not known"
		if c.Software != nil {
			pieces := []string{}
			for _, p := range c.Software {
				pieces = append(pieces, fmt.Sprintf("%s %d", p.Software, p.Bytes))
			}
			software = "[" + strings.Join(pieces, ", ") + "]"
		}
		out[c.Project+" "+c.Kind] = figure(c.Bytes) + ": " + software
	}
	return out
}

func TestWhatFillsEachBuildCache(t *testing.T) {
	inHouse(t, func(h *house) {
		h.mock.Cache("field", "sstate")
		first, second, sources := h.mock.Cache("orchard", "sstate"), h.mock.Cache("meadow", "sstate"), h.mock.Cache("orchard", "downloads")
		first.Put(output("kernel", "6.1"), 200)
		first.Put(output("kernel", "6.2"), 100)
		first.Put(output("app", "1.0"), 50)
		first.Put(output("lib", "1.0"), 10)
		second.Put(output("lib", "1.0"), 7)
		second.Put(output("tool", "1.0"), 9)
		sources.Put("kernel-6.1.tar.xz", 400)
		h.start()
		s := h.watch("now")
		want := map[string]string{
			"field sstate": "0: []", "orchard sstate": "360: [kernel 300, app 50, lib 10]", "meadow sstate": "16: [tool 9, lib 7]", "orchard downloads": "400: not known",
		}
		for _, moment := range []struct {
			name    string
			happens func()
			now     string
		}{
			{"at first", func() {}, want["orchard sstate"]},
			{"a small piece grows past a larger one", func() { first.Put(output("lib", "1.1"), 80) }, "440: [kernel 300, lib 90, app 50]"},
			{"all of another is removed", func() {
				first.Remove(output("kernel", "6.1"))
				first.Remove(output("kernel", "6.2"))
			}, "140: [lib 90, app 50]"},
			{"two take up as much", func() { first.Put(output("app", "1.1"), 40) }, "180: [app 90, lib 90]"},
			{"bakery is lost", func() { h.mock.Fail("/bakery", mock.Refuses) }, "180: [app 90, lib 90]"},
		} {
			moment.happens()
			h.wait()

			want["orchard sstate"] = moment.now
			same(t, "what fills the caches: "+moment.name, fills(s), want)
		}
	})
}

func TestBuildCachesWhoseContentsAreNotAllKnown(t *testing.T) {
	for name, c := range map[string]struct {
		kind string
		held map[string]int64
		want string
	}{
		"no name tells of software": {"sstate", map[string]int64{"first": 30, "second": 4}, "34: not known"},
		"some names do not":         {"sstate", map[string]int64{"first": 30, output("lib", "1.0"): 4}, "34: [lib 4]"},
		"it holds only sources":     {"downloads", map[string]int64{"lib-1.0.tar.gz": 30}, "30: not known"},
		"it holds nothing":          {"sstate", nil, "0: []"},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				cache := h.mock.Cache("orchard", c.kind)
				for key, size := range c.held {
					cache.Put(key, size)
				}
				h.start()
				s := h.watch("now")
				h.wait()

				same(t, "what fills the cache", fills(s), map[string]string{"orchard " + c.kind: c.want})
			})
		})
	}
}

func TestTheSpaceInEachBuildCache(t *testing.T) {
	inHouse(t, func(h *house) {
		h.mock.Project("field") // it has no cache
		h.mock.Cache("orchard", "sstate").Quota(1000)
		sources := h.mock.Cache("orchard", "downloads")
		for n := range 401 { // more than bakery gives at once, twice
			sources.Put(fmt.Sprintf("source-%03d", n), 3)
		}
		h.mock.Cache("orchard", "hashserv").Put("unihash", 5) // it holds no outputs
		h.mock.Cache("elsewhere", "sstate").Put("first", 5)   // the settings leave it out
		h.env["BAKERY_PROJECTS"] = "orchard, meadow, mill, field"
		much, little, full := h.mock.Cache("meadow", "sstate"), h.mock.Cache("mill", "sstate"), h.mock.Cache("mill", "downloads")
		for cache, bytes := range map[*mock.Cache]int64{much: 100, little: 995, full: 600} {
			cache.Quota(1000)
			cache.Put("first", bytes)
		}
		full.Put("second", 400)
		h.start()
		h.watch("status", "run:apple/1")
		h.wait()
		same(t, "how often bakery was asked while nobody looked at the caches", h.mock.Asked("/bakery"), 0)
		want := map[string]string{
			"orchard sstate": "holds 0, left 1000", "orchard downloads": "holds 1203, left not known",
			"meadow sstate": "holds 100, left 900", "mill sstate": "holds 995, left 5", "mill downloads": "holds 1000, left 0",
		}

		s := h.watch("now")
		for _, moment := range []struct {
			name    string
			happens func()
			changes map[string]string
		}{
			{"at first", func() {}, nil},
			{"one grows and another shrinks", func() { much.Put("second", 250); full.Remove("first") },
				map[string]string{"meadow sstate": "holds 350, left 650", "mill downloads": "holds 400, left 600"}},
			{"one goes over its quota", func() { little.Put("second", 10) }, map[string]string{"mill sstate": "holds 1005, left 0"}},
			{"one gets a quota", func() { sources.Quota(2000) }, map[string]string{"orchard downloads": "holds 1203, left 797"}},
			{"a cache is added", func() { h.mock.Cache("field", "sstate").Put("first", 7) }, map[string]string{"field sstate": "holds 7, left not known"}},
		} {
			moment.happens()
			h.wait()

			maps.Copy(want, moment.changes)
			same(t, "the caches: "+moment.name, space(s), want)
		}

		h.mock.DropCache("field", "sstate")
		h.wait()
		delete(want, "field sstate")
		same(t, "the caches once one of them is gone from bakery", space(s), want)

		s.leave()
		h.wait()
		asked := h.mock.Asked("/bakery")
		time.Sleep(time.Hour)
		h.still()
		same(t, "how often bakery was asked once the screen was closed", h.mock.Asked("/bakery"), asked)
	})
}

func TestABuildCacheIsLostAndComesBack(t *testing.T) {
	const orchards = bakeries + "/orchard/backends/sstate"
	for name, c := range map[string]struct {
		lost string
		// both says that the other cache is lost too.
		both bool
	}{
		"its contents cannot be read": {orchards + "/objects", false},
		"nothing of it can be read":   {orchards, false},
		"no project can be read":      {bakeries, true},
		"bakery is off":               {"/bakery", true},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				one, other := h.mock.Cache("orchard", "sstate"), h.mock.Cache("meadow", "sstate")
				one.Quota(1000)
				one.Put("first", 100)
				h.start()
				s := h.watch("now")
				h.wait()
				before, otherBefore := "holds 100, left 900", "holds 0, left not known"
				same(t, "the caches before the loss", space(s), map[string]string{"orchard sstate": before, "meadow sstate": otherBefore})

				for n, how := range []mock.How{mock.Refuses, mock.Hangs, mock.Nonsense} {
					size := int64(1000 * (n + 1))
					lost := time.Now()
					h.mock.Fail(c.lost, how)
					one.Put("first", 100+int64(n)+1)
					other.Put("first", size)
					h.wait()

					otherNow := fmt.Sprintf("holds %d, left not known", size)
					during := otherNow
					if c.both {
						during = otherBefore + ", out of date"
					}
					same(t, fmt.Sprintf("the caches 10 s after loss %d", n+1), space(s), map[string]string{
						"orchard sstate": before + ", out of date", "meadow sstate": during,
					})
					for _, cache := range shown[boundary.Now](s, "now").Caches {
						read := time.UnixMilli(int64(cache.At))
						if cache.Project == "orchard" && (read.After(lost) || lost.Sub(read) > 10*time.Second) {
							t.Errorf("loss %d: the figure is said to be of %s, want one from the 10 s before %s", n+1, read, lost)
						}
					}
					time.Sleep(time.Hour)
					h.still()
					same(t, "the lost cache an hour later", space(s)["orchard sstate"], before+", out of date")

					h.mock.Mend(c.lost)
					h.wait()

					before, otherBefore = fmt.Sprintf("holds %d, left %d", 101+n, 899-n), otherNow
					same(t, fmt.Sprintf("the caches 10 s after return %d", n+1), space(s), map[string]string{"orchard sstate": before, "meadow sstate": otherNow})
				}
			})
		})
	}
}

func TestABuildCacheThatCouldNeverBeRead(t *testing.T) {
	for name, how := range map[string]mock.How{"it refuses": mock.Refuses, "it hangs": mock.Hangs, "it makes no sense": mock.Nonsense} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				const contents = bakeries + "/orchard/backends/sstate"
				h.mock.Cache("orchard", "sstate").Put("first", 100)
				h.mock.Cache("meadow", "sstate").Put("first", 7)
				h.mock.Fail(contents, how)
				h.start()
				s := h.watch("now")
				h.wait()

				same(t, "the caches", space(s), map[string]string{
					"orchard sstate": "holds not known, left not known, out of date", "meadow sstate": "holds 7, left not known",
				})

				h.mock.Mend(contents)
				h.wait()

				same(t, "the cache once it can be read", space(s)["orchard sstate"], "holds 100, left not known")
			})
		})
	}
}

func TestWhetherItIsKnownWhichBuildCachesThereAre(t *testing.T) {
	for name, c := range map[string]struct {
		before func(h *house)
		want   string
	}{
		"bakery holds nothing":                  {func(*house) {}, "there are 0"},
		"there is no bakery":                    {func(h *house) { h.env["BAKERY_URL"] = "" }, "there are 0"},
		"bakery has not answered a single time": {func(h *house) { h.mock.Fail("/bakery", mock.Refuses) }, "not known"},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				c.before(h)
				h.start()
				s := h.watch("now")
				h.wait()

				caches := shown[boundary.Now](s, "now").Caches
				got := fmt.Sprintf("there are %d", len(caches))
				if caches == nil {
					got = "not known"
				}
				same(t, "which caches there are", got, c.want)
			})
		})
	}
}

func TestAScreenThatIsOpenedLongAfterTheLastOne(t *testing.T) {
	inHouse(t, func(h *house) {
		cache := h.mock.Cache("orchard", "sstate")
		cache.Put("first", 100)
		h.start()
		first := h.watch("now")
		h.wait()
		first.leave()
		cache.Put("first", 200)
		h.mock.Fail("/bakery", mock.Hangs)
		time.Sleep(time.Hour)

		s := h.watch("now")
		synctest.Wait()

		same(t, "the cache at once, while bakery hangs", space(s), map[string]string{"orchard sstate": "holds 100, left not known, out of date"})

		h.mock.Mend("/bakery")
		h.wait()

		same(t, "the cache once it can be read", space(s), map[string]string{"orchard sstate": "holds 200, left not known"})
	})
}

// imagesPlan is a plan whose build says that the .img files in out are images, and the .bundle files one that is made of them.
const imagesPlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[` +
	`{"name":"orchard-image","image":true,"files":["out/*.img"]},{"name":"bundle","image":false,"files":["out/*.bundle"]}]}]}]}`

// images is what a screen shows of the kept images.
func images(s *screen) string {
	s.t.Helper()
	i := shown[boundary.Now](s, "now").Images
	text := fmt.Sprintf("%d take %s", i.Count, figure(i.Bytes))
	if i.Bytes == nil {
		text += fmt.Sprintf(", %d known, %d not read", i.KnownBytes, i.SizeUnknown)
	}
	if i.Stale {
		text += ", out of date"
	}
	return text
}

// keeps starts a run whose plan is given, and lets it keep files of a number of bytes.
func (h *house) keeps(job, plan string, files map[string]int) *mock.Run {
	run := h.mock.Run(job, orchard)
	if plan != "" {
		run.Console.Plan(plan)
	}
	for path, size := range files {
		run.Keep(path, make([]byte, size))
	}
	return run
}

func TestTheSpaceOfTheKeptImages(t *testing.T) {
	inHouse(t, func(h *house) {
		var first, second, third *mock.Run
		h.start()
		s := h.watch("now")
		for _, moment := range []struct {
			name    string
			happens func()
			want    string
		}{
			{"none is kept", func() {}, "0 take 0"},
			{"a run that goes on keeps one, beside a log", func() {
				first = h.keeps("apple", imagesPlan, map[string]int{"out/apple.img": 500, "out/notes.log": 30, "records/apple.tar.gz": 4})
			}, "1 take 500"},
			{"that run has ended", func() { first.End("SUCCESS") }, "1 take 500"},
			{"another run keeps one and a bundle", func() {
				second = h.keeps("pear", imagesPlan, map[string]int{"out/pear.img": 70, "out/pear.bundle": 8})
				second.End("FAILURE")
			}, "3 take 578"},
			{"Jenkins is lost", func() { h.mock.Fail("/jenkins", mock.Refuses) }, "3 take 578, out of date"},
			{"Jenkins is back", func() { h.mock.Mend("/jenkins") }, "3 take 578"},
			{"the files of the first run are deleted", func() { first.DropFiles() }, "2 take 78"},
			{"the other run is deleted whole", func() { second.Delete() }, "0 take 0"},
			{"a run that goes on keeps one", func() { third = h.keeps("plum", imagesPlan, map[string]int{"out/plum.img": 9}) }, "1 take 9"},
			{"its files are deleted while it goes on", func() { third.DropFiles() }, "0 take 0"},
		} {
			moment.happens()
			h.wait()

			same(t, "the kept images: "+moment.name, images(s), moment.want)
		}
	})
}

func TestTheSpaceOfImagesThatAreNotAllKnown(t *testing.T) {
	const pear = "/jenkins/job/pear/1"
	for name, c := range map[string]struct {
		plan  string
		files map[string]int
		// lost is what Jenkins does not give of that run.
		lost string
		want string
	}{
		"the size of one is not told":                  {imagesPlan, map[string]int{"out/pear.img": 70}, pear + "/wfapi/artifacts", "2 take not known, 500 known, 1 not read"},
		"the plan does not say which files are images": {bakePlan, map[string]int{"out/pear.img": 70}, "", "1 take not known, 500 known, 0 not read"},
		"there is no plan":                             {"", map[string]int{"out/pear.img": 70}, "", "1 take not known, 500 known, 0 not read"},
		"the run cannot be read":                       {imagesPlan, map[string]int{"out/pear.img": 70}, pear, "1 take not known, 500 known, 0 not read"},
		"Jenkins has not answered a single time":       {imagesPlan, map[string]int{"out/pear.img": 70}, "/jenkins", "0 take not known, 0 known, 0 not read, out of date"},
		"only records, and nothing says what they are": {"", map[string]int{"records/pear.tar.gz": 70}, "", "1 take 500"},
		"the size of a file that is no image is not told": {
			imagesPlan, map[string]int{"out/notes.log": 70}, pear + "/wfapi/artifacts", "1 take 500",
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.keeps("apple", imagesPlan, map[string]int{"out/apple.img": 500}).End("SUCCESS")
				h.keeps("pear", c.plan, c.files).End("SUCCESS")
				if c.lost != "" {
					h.mock.Fail(c.lost, mock.Lacks)
				}
				h.start()
				s := h.watch("now")
				h.wait()

				same(t, "the kept images", images(s), c.want)
			})
		})
	}
}

// everything is each address that Souschef offers, but for the streams: the past, each run with its log and its files, and
// the pages. The test fails when the contract has an address that is not among them.
func (h *house) everything(goesOn ...string) []string {
	h.t.Helper()
	out := slices.Collect(maps.Keys(h.past()))
	out = append(out, "/", "/builds/orchard/apple")
	runs := goesOn
	for _, address := range out {
		if strings.HasPrefix(address, "/api/runs/") {
			runs = append(runs, address)
		}
	}
	for _, address := range runs {
		run := asks[boundary.Run](h, address)
		out = append(out, address, logAt(run.Job, run.Run))
		for _, f := range run.Files {
			out = append(out, fileAt(run.Job, run.Run, f.Path))
		}
		for _, x := range run.Tests {
			if x.State == boundary.PartStateRunning {
				out = append(out, outputAt(run.Job, run.Run, x.Key))
			}
		}
	}
	slices.Sort(out)
	contract, err := os.ReadFile("../../boundary/openapi.yaml")
	if err != nil {
		h.t.Fatal(err)
	}
	named := regexp.MustCompile(`(?m)^  (/\S+):$`).FindAllSubmatch(contract, -1)
	if len(named) == 0 {
		h.t.Fatal("no address is found in the contract")
	}
	for _, path := range named {
		one := regexp.MustCompile("^" + regexp.MustCompile(`\{\w+\}`).ReplaceAllString(string(path[1]), "[^/]+") + "$")
		if !slices.ContainsFunc(out, one.MatchString) {
			h.t.Fatalf("nothing asks for %s of the contract", path[1])
		}
	}
	return slices.Compact(out)
}

func TestEverythingUsedOnceChangesNoCache(t *testing.T) {
	inHouse(t, func(h *house) {
		h.mock.Cache("orchard", "sstate").Put("first", 100)
		h.mock.Cache("orchard", "downloads").Put("first", 100)
		h.whole("apple", orchard)
		h.keeps("apple", imagesPlan, map[string]int{"out/apple.img": 500}).End("SUCCESS")
		testsOn(h.bakes("pear", orchard).run, "rig1")
		h.start()
		h.watch("status", "now", "run:apple/1", "run:pear/1")
		h.wait()

		for _, address := range h.everything(runAt("pear", "1")) {
			same(t, "status of "+address, h.status(address), http.StatusOK)
		}
		h.signOut()
		h.wait()

		// Bakery gives nothing to whoever has not signed in.
		same(t, "the requests to Jenkins and bakery that could change something", h.mock.Changed(), []string{"POST /bakery/api/v1/auth/dev-login"})
	})
}
