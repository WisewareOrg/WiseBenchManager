package live_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

const bakeries = "/bakery/api/v1/orgs/org/projects"

// output is the key under which bakery keeps an output of a piece of software.
func output(software, version string) string {
	return "00/sstate:" + software + ":apple-poky-linux:" + version + ":r0:apple:12:ab12_package.tar.zst"
}

// fills is what is shown of the contents of each build cache, in the order given: its space, and that of each piece of software.
func fills(caches []boundary.Cache) []string {
	var out []string
	for _, c := range caches {
		software := "not known"
		if c.Software != nil {
			pieces := []string{}
			for _, p := range c.Software {
				pieces = append(pieces, fmt.Sprintf("%s %d", p.Software, p.Bytes))
			}
			software = "[" + strings.Join(pieces, ", ") + "]"
		}
		out = append(out, c.Project+" "+c.Kind+" "+test.Figure(c.Bytes)+": "+software)
	}
	return out
}

func TestWhatFillsEachBuildCache(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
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
		h.Watch()
		for _, moment := range []struct {
			name    string
			happens func()
			now     string
		}{
			{"at first", func() {}, "360: [kernel 300, app 50, lib 10]"},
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

			same(t, "what fills the caches: "+moment.name, fills(h.now().Caches), []string{
				"field sstate 0: []", "meadow sstate 16: [tool 9, lib 7]", "orchard downloads 400: not known", "orchard sstate " + moment.now,
			})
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
			onMockClock(t, func(t *testing.T, h *reader) {
				cache := h.mock.Cache("orchard", c.kind)
				for key, size := range c.held {
					cache.Put(key, size)
				}
				h.start()
				h.Watch()
				h.wait()

				same(t, "what fills the cache", fills(h.now().Caches), []string{"orchard " + c.kind + " " + c.want})
			})
		})
	}
}

func TestABuildCacheIsLostAndComesBack(t *testing.T) {
	const orchards = bakeries + "/orchard/backends/sstate"
	for name, c := range map[string]struct {
		lost string
		// other is what is shown of the other cache meanwhile.
		other string
	}{
		"its contents cannot be read": {orchards + "/objects", "holds 50, left not known"},
		"nothing of it can be read":   {orchards, "holds 50, left not known"},
		"no project can be read":      {bakeries, "holds 7, left not known, out of date"},
		"bakery is off":               {"/bakery", "holds 7, left not known, out of date"},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				one, other := h.mock.Cache("orchard", "sstate"), h.mock.Cache("meadow", "sstate")
				one.Quota(1000)
				h.start()
				h.Watch()
				for _, loss := range []struct {
					name string
					how  mock.How
				}{{"it refuses", mock.Refuses}, {"it hangs", mock.Hangs}, {"it makes no sense", mock.Nonsense}} {
					one.Put("first", 100)
					other.Put("first", 7)
					h.wait()
					same(t, "the caches before "+loss.name, test.Space(h.now().Caches), map[string]string{
						"orchard sstate": "holds 100, left 900", "meadow sstate": "holds 7, left not known",
					})

					lost := time.Now()
					h.mock.Fail(c.lost, loss.how)
					one.Put("first", 200)
					other.Put("first", 50)
					h.wait()

					during := map[string]string{"orchard sstate": "holds 100, left 900, out of date", "meadow sstate": c.other}
					same(t, "the caches 10 s after "+loss.name, test.Space(h.now().Caches), during)
					for _, cache := range h.now().Caches {
						read := time.UnixMilli(int64(cache.At))
						if cache.Project == "orchard" && (read.After(lost) || lost.Sub(read) > 10*time.Second) {
							t.Errorf("%s: the figure is said to be of %s, want one from the 10 s before %s", loss.name, read, lost)
						}
					}
					time.Sleep(time.Hour)
					synctest.Wait()
					same(t, "the caches an hour after "+loss.name, test.Space(h.now().Caches), during)

					h.mock.Mend(c.lost)
					h.wait()

					same(t, "the caches 10 s after the end of: "+loss.name, test.Space(h.now().Caches), map[string]string{
						"orchard sstate": "holds 200, left 800", "meadow sstate": "holds 50, left not known",
					})
				}
			})
		})
	}
}

func TestRunsGoOnWithoutBakery(t *testing.T) {
	for name, how := range map[string]mock.How{"it refuses": mock.Refuses, "it hangs": mock.Hangs, "it makes no sense": mock.Nonsense} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Cache("orchard", "sstate")
				pear := h.mock.Bakes("pear", orchard)
				h.start()
				h.Watch()
				h.wait()

				h.mock.Fail("/bakery", how)
				h.wait()
				h.mock.Ended("clover", meadow, "SUCCESS")
				pear.Says(mock.TaskEnds("lib", "compile"))
				h.wait()

				same(t, "what goes on", h.goingOn(), []string{"pear 1: apple.compile running, 2 of 5", "pear 1: apple.check waiting"})
				same(t, "the past", h.runs(meadow), []string{"clover 1 passed"})
			})
		})
	}
}

func TestABuildCacheThatCouldNeverBeRead(t *testing.T) {
	for name, how := range map[string]mock.How{"it refuses": mock.Refuses, "it hangs": mock.Hangs, "it makes no sense": mock.Nonsense} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				const contents = bakeries + "/orchard/backends/sstate"
				h.mock.Cache("orchard", "sstate").Put("first", 100)
				h.mock.Cache("meadow", "sstate").Put("first", 7)
				h.mock.Fail(contents, how)
				h.start()
				h.Watch()
				h.wait()

				same(t, "the caches", test.Space(h.now().Caches), map[string]string{
					"orchard sstate": "holds not known, left not known, out of date", "meadow sstate": "holds 7, left not known",
				})

				h.mock.Mend(contents)
				h.wait()

				same(t, "the cache once it can be read", test.Space(h.now().Caches)["orchard sstate"], "holds 100, left not known")
			})
		})
	}
}

func TestWhetherItIsKnownWhichBuildCachesThereAre(t *testing.T) {
	for name, c := range map[string]struct {
		before func(h *reader)
		want   string
	}{
		"bakery holds nothing":                  {func(*reader) {}, "there are 0"},
		"there is no bakery":                    {func(h *reader) { h.bakery = nil }, "there are 0"},
		"bakery has not answered a single time": {func(h *reader) { h.mock.Fail("/bakery", mock.Refuses) }, "not known"},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				c.before(h)
				h.start()
				h.Watch()
				h.wait()

				caches := h.now().Caches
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
	onMockClock(t, func(t *testing.T, h *reader) {
		cache := h.mock.Cache("orchard", "sstate")
		cache.Put("first", 100)
		h.start()
		leave := h.Watch()
		h.wait()
		leave()
		cache.Put("first", 200)
		h.mock.Fail("/bakery", mock.Hangs)
		time.Sleep(time.Hour)

		h.Watch()
		synctest.Wait()

		same(t, "the cache at once, while bakery hangs", test.Space(h.now().Caches), map[string]string{"orchard sstate": "holds 100, left not known, out of date"})

		h.mock.Mend("/bakery")
		h.wait()

		same(t, "the cache once it can be read", test.Space(h.now().Caches), map[string]string{"orchard sstate": "holds 200, left not known"})
	})
}

// images is what is shown of the kept images.
func images(i boundary.KeptImages) string {
	text := fmt.Sprintf("%d take %s", i.Count, test.Figure(i.Bytes))
	if i.Bytes == nil {
		text += fmt.Sprintf(", %d known, %d not read", i.KnownBytes, i.SizeUnknown)
	}
	if i.Stale {
		text += ", out of date"
	}
	return text
}

func TestTheSpaceOfTheKeptImages(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		var first, second, third *mock.Run
		h.start()
		h.Watch()
		for _, moment := range []struct {
			name    string
			happens func()
			want    string
		}{
			{"none is kept", func() {}, "0 take 0"},
			{"a run that goes on keeps one, beside a log", func() {
				first = h.mock.Keeps("apple", orchard, mock.ImagesPlan, map[string]int{"out/apple.img": 500, "out/notes.log": 30, "records/apple.tar.gz": 4})
			}, "1 take 500"},
			{"that run has ended", func() { first.End("SUCCESS") }, "1 take 500"},
			{"another run keeps one and a bundle", func() {
				second = h.mock.Keeps("pear", orchard, mock.ImagesPlan, map[string]int{"out/pear.img": 70, "out/pear.bundle": 8})
				second.End("FAILURE")
			}, "3 take 578"},
			{"a job has a hundred newer runs", func() {
				for range 100 {
					h.mock.Run("apple", orchard).End("SUCCESS")
				}
			}, "3 take 578"},
			{"Jenkins is lost", func() { h.mock.Fail("/jenkins", mock.Refuses) }, "3 take 578, out of date"},
			{"Jenkins is back", func() { h.mock.Mend("/jenkins") }, "3 take 578"},
			{"the files of the first run are deleted", func() { first.DropFiles() }, "2 take 78"},
			{"the other run is deleted whole", func() { second.Delete() }, "0 take 0"},
			{"a run that goes on keeps one", func() { third = h.mock.Keeps("plum", orchard, mock.ImagesPlan, map[string]int{"out/plum.img": 9}) }, "1 take 9"},
			{"its files are deleted while it goes on", func() { third.DropFiles() }, "0 take 0"},
		} {
			moment.happens()
			h.wait()

			same(t, "the kept images: "+moment.name, images(h.now().Images), moment.want)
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
		"the size of one is not told":                  {mock.ImagesPlan, map[string]int{"out/pear.img": 70}, pear + "/wfapi/artifacts", "2 take not known, 500 known, 1 not read"},
		"the plan does not say which files are images": {mock.BakePlan, map[string]int{"out/pear.img": 70}, "", "1 take not known, 500 known, 0 not read"},
		"there is no plan":                             {"", map[string]int{"out/pear.img": 70}, "", "1 take not known, 500 known, 0 not read"},
		"the run cannot be read":                       {mock.ImagesPlan, map[string]int{"out/pear.img": 70}, pear, "1 take not known, 500 known, 0 not read"},
		"Jenkins has not answered a single time":       {mock.ImagesPlan, map[string]int{"out/pear.img": 70}, "/jenkins", "0 take not known, 0 known, 0 not read, out of date"},
		"only records, and nothing says what they are": {"", map[string]int{"records/pear.tar.gz": 70}, "", "1 take 500"},
		"the size of a file that is no image is not told": {
			mock.ImagesPlan, map[string]int{"out/notes.log": 70}, pear + "/wfapi/artifacts", "1 take 500",
		},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(t *testing.T, h *reader) {
				h.mock.Keeps("apple", orchard, mock.ImagesPlan, map[string]int{"out/apple.img": 500}).End("SUCCESS")
				h.mock.Keeps("pear", orchard, c.plan, c.files).End("SUCCESS")
				if c.lost != "" {
					h.mock.Fail(c.lost, mock.Lacks)
				}
				h.start()
				h.Watch()
				h.wait()

				same(t, "the kept images", images(h.now().Images), c.want)
			})
		})
	}
}
