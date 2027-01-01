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
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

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
			same(t, "the caches: "+moment.name, test.Space(shown[boundary.Now](s, "now").Caches), want)
		}

		h.mock.DropCache("field", "sstate")
		h.wait()
		delete(want, "field sstate")
		same(t, "the caches once one of them is gone from bakery", test.Space(shown[boundary.Now](s, "now").Caches), want)

		s.leave()
		h.wait()
		asked := h.mock.Asked("/bakery")
		time.Sleep(time.Hour)
		h.still()
		same(t, "how often bakery was asked once the screen was closed", h.mock.Asked("/bakery"), asked)
	})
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
		h.mock.Whole("apple", orchard)
		h.mock.Keeps("apple", orchard, mock.ImagesPlan, map[string]int{"out/apple.img": 500}).End("SUCCESS")
		h.mock.Bakes("pear", orchard).TestsOn("rig1")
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
