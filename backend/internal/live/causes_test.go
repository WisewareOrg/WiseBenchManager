package live_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// starts begins a run with one build. What it gives lets both end.
func (h *reader) starts(b mock.Bake) (ends func()) {
	h.t.Helper()
	run := h.mock.Run("apple", orchard)
	run.Console.Plan(fmt.Sprintf(`{"lanes":[{"lane":%q,"steps":[{"id":"compile","kind":"build","makes":[{"name":%q,"image":false}]}]}]}`, b.Machine, b.Product))
	if b.Versions != nil {
		run.Keep("records/"+b.Machine+".tar.gz", mock.Packed(b.Signatures()))
	}
	built := run.Kneads(run.Console.Branch(b.Machine), "compile", b)
	return func() {
		built()
		run.End(map[string]string{mock.Passes: "SUCCESS", mock.Fails: "FAILURE", mock.Stops: "ABORTED"}[b.End])
	}
}

// why says of each piece that a build made again what set that off.
func (h *reader) why(run, machine string) map[string]string {
	h.t.Helper()
	return test.Why(h.built("apple", run, machine+".compile"))
}

const flourChanged = "flour package SRC_URI"

// bake is a build of what it makes for a kind of machine, as "<machine> <product>", and the pieces that it makes again, with a
// space between them.
func bake(of, again, end string, versions map[string]string) mock.Bake {
	machine, product, _ := strings.Cut(of, " ")
	return mock.Bake{Machine: machine, Product: product, Again: strings.Fields(again), End: end, Versions: versions}
}

type versions = map[string]string

func TestWhichBuildARebuildIsComparedWith(t *testing.T) {
	builds := []struct {
		name  string
		build mock.Bake
		want  map[string]string
	}{
		{"the first", bake("apple image", "flour cake plate", mock.Passes, versions{"flour": "1"}),
			map[string]string{"flour": test.NotKnown, "cake": test.NotKnown, "plate": test.NotKnown}},
		{"another product, with a piece of its own", bake("apple sdk", "bread", mock.Passes, versions{"flour": "1"}), map[string]string{"bread": test.NotKnown}},
		{"flour changes and fails, so the cake is never come to", bake("apple image", "flour", mock.Fails, versions{"flour": "2"}),
			map[string]string{"flour": flourChanged}},
		{"the same source, and both are made", bake("apple image", "flour cake", mock.Passes, versions{"flour": "2"}),
			map[string]string{"flour": flourChanged, "cake": flourChanged}},
		{"flour changes again, and the cake fails", bake("apple image", "flour cake", mock.Fails, versions{"flour": "3"}),
			map[string]string{"flour": flourChanged, "cake": flourChanged}},
		{"the same source, stopped at the cake", bake("apple image", "flour cake", mock.Stops, versions{"flour": "3"}),
			map[string]string{"flour": test.NotHeld, "cake": flourChanged}},
		{"another machine, for which nothing was made before", bake("pear image", "cake", mock.Passes, versions{"flour": "3"}), map[string]string{"cake": test.NotKnown}},
		{"the same source for the first machine, and it passes", bake("apple image", "cake", mock.Passes, versions{"flour": "3"}), map[string]string{"cake": flourChanged}},
		{"the plate changes, and comes from the caches", bake("apple image", "", mock.Passes, versions{"flour": "3", "plate": "2"}), map[string]string{}},
		{"a build without a record", bake("apple image", "plate", mock.Passes, nil), map[string]string{"plate": test.NotKnown}},
		{"nothing changes, and the plate is gone from the caches", bake("apple image", "plate", mock.Passes, versions{"flour": "3", "plate": "2"}),
			map[string]string{"plate": test.NotHeld}},
		{"the plate changes again", bake("apple image", "plate", mock.Passes, versions{"flour": "3", "plate": "3"}),
			map[string]string{"plate": "plate package SRC_URI"}},
		{"the other product, with the flour that changed long ago", bake("apple sdk", "bread", mock.Passes, versions{"flour": "3"}), map[string]string{"bread": flourChanged}},
	}
	onMockClock(t, func(t *testing.T, h *reader) {
		h.start()
		for n, c := range builds {
			h.starts(c.build)()
			h.wait()

			same(t, c.name, h.why(fmt.Sprint(n+1), c.build.Machine), c.want)
		}

		const first = "/jenkins/job/apple/1"
		asked := h.mock.Asked(first)
		h.stop()
		test.Outdated(t, h.database)
		h.start()
		h.wait()
		if h.mock.Asked(first) == asked {
			t.Fatal("the first run was not read again")
		}

		for n, c := range builds {
			same(t, c.name+", read again after an update", h.why(fmt.Sprint(n+1), c.build.Machine), c.want)
		}
	})
}

func TestAnOlderRunThatEndsAfterANewerOne(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		flour := func(version string) mock.Bake {
			return bake("apple image", "cake", mock.Passes, versions{"flour": version})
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
	onMockClock(t, func(t *testing.T, h *reader) {
		const archive = "/jenkins/job/apple/2/artifact"
		for _, flour := range []string{"1", "2"} {
			h.starts(bake("apple image", "cake", mock.Passes, versions{"flour": flour}))()
		}
		h.mock.Fail(archive, mock.Refuses)
		h.start()
		h.wait()
		h.wait()
		same(t, "the second run, before its record can be had", h.why("2", "apple"), map[string]string{"cake": test.NotKnown})
		listed := []string{"apple 2 passed", "apple 1 passed"}

		back := test.Lacking(t, h.database, "signature")
		h.mock.Mend(archive)
		h.wait()

		same(t, "the past, while the signatures cannot be read", h.runs(orchard), listed)
		same(t, "whether figures can be kept then", h.status().Keeping.Ok, false)

		back()
		h.wait()

		same(t, "the past, once they can", h.runs(orchard), listed)
		same(t, "whether figures can be kept then", h.status().Keeping.Ok, true)
		same(t, "the second run", h.why("2", "apple"), map[string]string{"cake": flourChanged})
	})
}
