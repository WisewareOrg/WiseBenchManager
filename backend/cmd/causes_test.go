package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// bake is a build: for what kind of machine, what it makes, which pieces it makes again, how the last of them ends, and the
// versions of what each piece is made from.
type bake struct {
	machine, product string
	again            []string
	end              string
	versions         map[string]string
}

const (
	passes  = "Succeeded"
	fails   = "Failed"
	stopped = "Aborted"
)

// signatures are the steps of a build as `build.json` has them: an image is a cake on a plate, the sdk is bread, and both need
// flour.
func (b bake) signatures(t *testing.T) string {
	t.Helper()
	tasks := map[string]any{}
	hash := func(software string) string { return software + " " + b.versions[software] }
	made := map[string]string{"flour": "", "cake": "flour", "plate": ""}
	if b.product == "sdk" {
		made = map[string]string{"flour": "", "bread": "flour"}
	}
	for software, need := range made {
		own, needs := hash(software), []string{}
		if need != "" {
			own, needs = own+" from "+hash(need), []string{need + ":do_package"}
		}
		tasks[software+":do_package"] = map[string]any{"hash": own, "out": own, "needs": needs, "inputs": map[string]string{"SRC_URI": b.versions[software]}}
	}
	text, err := json.Marshal(map[string]any{"v": 1, "tasks": tasks})
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// kneads starts a build in a stage of a run, up to the last piece that it makes again. What it gives lets that piece end, and
// the build with it. A build without versions keeps no record.
func (h *house) kneads(run *mock.Run, lane int, stage string, b bake) (ends func()) {
	h.t.Helper()
	c := run.Console
	in := c.Stage(lane, stage, "bigbox")
	step := c.Step(in, "Loading cache...done.",
		fmt.Sprintf("Sstate summary: Wanted 4 Local %d Mirrors 0 Missed %d Current 0 (0%% match, 0%% complete)", 4-len(b.again), len(b.again)))
	task := func(software, event string) { c.Line(step, "NOTE: recipe "+software+"-1-r0: task do_package: "+event) }
	last := len(b.again) - 1
	for i, software := range b.again {
		task(software, "Started")
		time.Sleep(time.Minute)
		if i < last {
			task(software, passes)
		}
	}
	return func() {
		defer c.End(in)
		if b.end == stopped {
			c.Abort(step)
			return
		}
		if last >= 0 {
			task(b.again[last], b.end)
		}
		if b.end == fails {
			c.Line(step, "NOTE: Tasks Summary: Attempted 4 tasks of which 0 didn't need to be rerun and 1 failed.")
			c.Fail(step, 1)
			return
		}
		c.Line(step, "NOTE: Tasks Summary: Attempted 4 tasks of which 0 didn't need to be rerun and all succeeded.")
	}
}

// starts begins a run with one build. What it gives lets both end.
func (h *house) starts(b bake) (ends func()) {
	h.t.Helper()
	run := h.mock.Run("apple", orchard)
	run.Console.Plan(fmt.Sprintf(`{"lanes":[{"lane":%q,"steps":[{"id":"compile","kind":"build","makes":[{"name":%q,"image":false}]}]}]}`, b.machine, b.product))
	if b.versions != nil {
		run.Keep("records/"+b.machine+".tar.gz", mock.Packed(map[string]string{"build.json": b.signatures(h.t)}))
	}
	built := h.kneads(run, run.Console.Branch(b.machine), "compile", b)
	return func() {
		built()
		run.End(map[string]string{passes: "SUCCESS", fails: "FAILURE", stopped: "ABORTED"}[b.end])
	}
}

// why says of each piece that a build made again what set that off.
func (h *house) why(run, machine string) map[string]string {
	h.t.Helper()
	out := map[string]string{}
	for _, r := range asks[boundary.BuildDetail](h, buildAt("apple", run, machine+".compile")).Rebuilt {
		var causes []string
		for _, c := range r.Causes {
			causes = append(causes, c.Software+" "+c.Step+" "+strings.Join(c.Inputs, " "))
		}
		if r.NotHeld {
			causes = append(causes, "gone from the caches")
		}
		if causes == nil {
			causes = []string{"not known"}
		}
		out[r.Software] = strings.Join(causes, ", ")
	}
	return out
}

const (
	flourChanged = "flour package SRC_URI"
	gone         = "gone from the caches"
	notKnown     = "not known"
)

type versions = map[string]string

func TestWhichBuildARebuildIsComparedWith(t *testing.T) {
	builds := []struct {
		name string
		bake
		want map[string]string
	}{
		{"the first", bake{"apple", "image", []string{"flour", "cake", "plate"}, passes, versions{"flour": "1"}},
			map[string]string{"flour": notKnown, "cake": notKnown, "plate": notKnown}},
		{"another product, with a piece of its own", bake{"apple", "sdk", []string{"bread"}, passes, versions{"flour": "1"}}, map[string]string{"bread": notKnown}},
		{"flour changes and fails, so the cake is never come to", bake{"apple", "image", []string{"flour"}, fails, versions{"flour": "2"}},
			map[string]string{"flour": flourChanged}},
		{"the same source, and both are made", bake{"apple", "image", []string{"flour", "cake"}, passes, versions{"flour": "2"}},
			map[string]string{"flour": flourChanged, "cake": flourChanged}},
		{"flour changes again, and the cake fails", bake{"apple", "image", []string{"flour", "cake"}, fails, versions{"flour": "3"}},
			map[string]string{"flour": flourChanged, "cake": flourChanged}},
		{"the same source, stopped at the cake", bake{"apple", "image", []string{"flour", "cake"}, stopped, versions{"flour": "3"}},
			map[string]string{"flour": gone, "cake": flourChanged}},
		{"another machine, for which nothing was made before", bake{"pear", "image", []string{"cake"}, passes, versions{"flour": "3"}}, map[string]string{"cake": notKnown}},
		{"the same source for the first machine, and it passes", bake{"apple", "image", []string{"cake"}, passes, versions{"flour": "3"}}, map[string]string{"cake": flourChanged}},
		{"the plate changes, and comes from the caches", bake{"apple", "image", nil, passes, versions{"flour": "3", "plate": "2"}}, map[string]string{}},
		{"a build without a record", bake{"apple", "image", []string{"plate"}, passes, nil}, map[string]string{"plate": notKnown}},
		{"nothing changes, and the plate is gone from the caches", bake{"apple", "image", []string{"plate"}, passes, versions{"flour": "3", "plate": "2"}},
			map[string]string{"plate": gone}},
		{"the plate changes again", bake{"apple", "image", []string{"plate"}, passes, versions{"flour": "3", "plate": "3"}},
			map[string]string{"plate": "plate package SRC_URI"}},
		{"the other product, with the flour that changed long ago", bake{"apple", "sdk", []string{"bread"}, passes, versions{"flour": "3"}}, map[string]string{"bread": flourChanged}},
	}
	inHouse(t, func(h *house) {
		h.start()
		for n, c := range builds {
			h.starts(c.bake)()
			h.wait()

			same(t, c.name, h.why(fmt.Sprint(n+1), c.machine), c.want)
		}

		const first = "/jenkins/job/apple/1"
		asked := h.mock.Asked(first)
		h.stop()
		test.Outdate(t, h.database)
		h.start()
		h.wait()
		if h.mock.Asked(first) == asked {
			t.Fatal("the first run was not read again")
		}

		for n, c := range builds {
			same(t, c.name+", read again after an update", h.why(fmt.Sprint(n+1), c.machine), c.want)
		}
	})
}

func TestAnOlderRunThatEndsAfterANewerOne(t *testing.T) {
	inHouse(t, func(h *house) {
		flour := func(version string) bake {
			return bake{"apple", "image", []string{"cake"}, passes, versions{"flour": version}}
		}
		h.start()
		h.starts(flour("1"))()
		olderEnds := h.starts(flour("2"))
		h.starts(flour("2"))()
		h.wait()

		newer := map[string]string{"cake": flourChanged}
		same(t, "the newer run, while the older one goes on", h.why("3", "apple"), newer)

		olderEnds()
		h.wait()

		same(t, "the older run", h.why("2", "apple"), map[string]string{"cake": flourChanged})
		same(t, "the newer run, once the older one has ended", h.why("3", "apple"), newer)
	})
}

func TestTheStorageFailsWhileCausesAreWorkedOut(t *testing.T) {
	inHouse(t, func(h *house) {
		const archive = "/jenkins/job/apple/2/artifact"
		for _, flour := range []string{"1", "2"} {
			h.starts(bake{"apple", "image", []string{"cake"}, passes, versions{"flour": flour}})()
		}
		h.mock.Fail(archive, mock.Refuses)
		h.start()
		h.wait()
		s := h.watch("status")
		h.wait()
		same(t, "the second run, before its record can be had", h.why("2", "apple"), map[string]string{"cake": notKnown})
		listed := []string{"apple 2 passed", "apple 1 passed"}

		back := test.Lack(t, h.database, "signature")
		h.mock.Mend(archive)
		h.wait()

		same(t, "the past, while the signatures cannot be read", h.runs(orchard), listed)
		same(t, "whether figures can be kept then", shown[boundary.Status](s, "status").Keeping.Ok, false)

		back()
		h.wait()

		same(t, "the past, once they can", h.runs(orchard), listed)
		same(t, "whether figures can be kept then", shown[boundary.Status](s, "status").Keeping.Ok, true)
		same(t, "the second run", h.why("2", "apple"), map[string]string{"cake": flourChanged})
	})
}

func TestTwoBuildsInOneRun(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		b := bake{"apple", "image", []string{"flour", "cake"}, passes, versions{"flour": "1"}}
		run := h.mock.Run("apple", orchard)
		run.Console.Plan(`{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"again","kind":"build"}]}]}`)
		lane := run.Console.Branch("apple")
		first := h.kneads(run, lane, "compile", b)
		h.wait()
		at := needsAt("apple", "1", "apple.compile")
		same(t, "status of the dependencies while the build goes on", h.status(at), http.StatusNotFound)

		first()
		run.Keep("records/apple.tar.gz", mock.Packed(map[string]string{"build.json": b.signatures(t)}))
		second := h.kneads(run, lane, "again", b)
		h.wait()

		graph := boundary.Graph{Software: []string{"cake", "flour", "plate"}, Needs: [][]int{{0, 1}}}
		same(t, "dependencies of the first build, while the run goes on", asks[boundary.Graph](h, at), graph)

		second()
		run.Keep("records/apple~2.tar.gz", mock.Packed(map[string]string{"build.json": b.signatures(t)}))
		run.End("SUCCESS")
		h.wait()

		same(t, "the first build", h.why("1", "apple"), map[string]string{"flour": notKnown, "cake": notKnown})
		var again []string
		for _, r := range asks[boundary.BuildDetail](h, buildAt("apple", "1", "apple.again")).Rebuilt {
			again = append(again, fmt.Sprintf("%s, gone from the caches: %t", r.Software, r.NotHeld))
		}
		slices.Sort(again)
		same(t, "the second build", again, []string{"cake, gone from the caches: true", "flour, gone from the caches: true"})
		same(t, "dependencies of the first build, once the run has ended", asks[boundary.Graph](h, at), graph)
	})
}
