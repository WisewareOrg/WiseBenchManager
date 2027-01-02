package main

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

func TestTheSpaceInEachBuildCache(t *testing.T) {
	inHouse(t, func(t *testing.T, h *house) {
		h.mock.Project("field") // it has no cache
		h.mock.Cache("orchard", "sstate").Quota(1000)
		sources := h.mock.Cache("orchard", "downloads")
		sources.Put("source", 1203)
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

func TestEverythingUsedOnceChangesNoCache(t *testing.T) {
	inHouse(t, func(t *testing.T, h *house) {
		addresses := h.stocked(h.start)
		h.watch("status", "now", "run:apple/1", "run:pear/1")
		h.wait()

		for _, address := range addresses {
			same(t, "status of "+address, h.status(address), http.StatusOK)
		}
		h.signOut()
		h.wait()

		// Bakery gives nothing to whoever has not signed in.
		same(t, "the requests to Jenkins and bakery that could change something", h.mock.Changed(), []string{"POST /bakery/api/v1/auth/dev-login"})
	})
}
