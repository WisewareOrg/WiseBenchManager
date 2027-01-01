package live_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	orchard = mock.Orchard
	meadow  = mock.Meadow
	image   = mock.Image
	// listing is longer than the ten minutes after which every run is listed again.
	listing = 11 * time.Minute
)

// reader is a Live that reads a mock Jenkins and bakery. It runs on the mock clock, and only its database is reached over
// a real socket.
type reader struct {
	*live.Live

	t        *testing.T
	mock     *mock.Mock
	database string
	jenkins  upstream.Jenkins
	// bakery is nil when there is none.
	bakery *upstream.Bakery
	past   *store.Store
	stop   func()
}

// onMockClock runs a test with upstreams that hold nothing and a Live that is not started yet.
func onMockClock(t *testing.T, tell func(h *reader)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		m := mock.Empty()
		over := httptest.NewTestServer(t, m).Client().Transport
		h := &reader{
			t: t, mock: m, database: test.Database(t), stop: func() {},
			jenkins: upstream.Jenkins{URL: "http://upstream.example.com/jenkins", User: "reader", Password: "secret", Transport: over},
			bakery:  &upstream.Bakery{URL: "http://upstream.example.com/bakery", Org: "org", Transport: over},
		}
		t.Cleanup(func() { h.stop() })
		tell(h)
	})
}

// start makes a new Live on the database and lets it read until it is stopped or the test ends.
func (h *reader) start() {
	h.t.Helper()
	past, err := store.Open(h.t.Context(), h.database)
	if err != nil {
		h.t.Fatal(err)
	}
	h.past, h.Live = past, live.New(h.jenkins, h.bakery, past)
	ctx, cancel := context.WithCancel(context.Background())
	var loops sync.WaitGroup
	loops.Go(func() { h.Run(ctx) })
	h.stop = func() {
		cancel()
		loops.Wait()
		past.Close()
		h.stop = func() {}
	}
}

// wait lets the stated 10 s pass, and then all that they set going.
func (h *reader) wait() {
	time.Sleep(10 * time.Second)
	synctest.Wait()
}

// now is what goes on.
func (h *reader) now() boundary.Now { return topic[boundary.Now](h, "now") }

// status is what is said of Jenkins and of the storage.
func (h *reader) status() boundary.Status { return topic[boundary.Status](h, "status") }

func topic[T any](h *reader, name string) T {
	h.t.Helper()
	said, ok := h.Topic(name).(T)
	if !ok {
		h.t.Fatalf("nothing is said of %s", name)
	}
	return said
}

// goingOn describes every run that goes on, by job.
func (h *reader) goingOn() []string { return test.GoingOn(h.now()) }

// unfinished is a run as it is held until its end is stored.
func (h *reader) unfinished(job, run string) boundary.Run {
	h.t.Helper()
	found := h.OnNow(job, run)
	if found == nil {
		h.t.Fatalf("no run %s of %s goes on", run, job)
	}
	return *found
}

// finished is a run as the storage has it.
func (h *reader) finished(job, run string) boundary.Run {
	h.t.Helper()
	if h.OnNow(job, run) != nil {
		h.t.Fatalf("run %s of %s goes on", run, job)
	}
	return *stored(h.past.Run(h.t.Context(), job, run))(h.t)
}

// built is what the storage has of a build of a run that has ended.
func (h *reader) built(job, run, part string) boundary.BuildDetail {
	h.t.Helper()
	return *stored(h.past.Build(h.t.Context(), job, run, part))(h.t)
}

// stored gives what the storage answers, and ends the test when that is an error.
func stored[T any](found T, err error) func(t *testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
}

// runs lists the past runs that the builds and test runs of a project lead to, as "<job> <run> <state>", the newest
// first and each once.
func (h *reader) runs(project string) []string {
	h.t.Helper()
	found := map[string]boundary.Run{}
	projects, err := h.past.Projects(h.t.Context())
	for _, p := range projects {
		for _, m := range p.Machines {
			if p.Project != project {
				continue
			}
			builds, unread := h.past.Builds(h.t.Context(), project, m.Machine, "0")
			tests, lacking := h.past.Tests(h.t.Context(), project, m.Machine, "0")
			if err = errors.Join(err, unread, lacking); err != nil {
				break
			}
			for _, r := range builds.Rows {
				found[r.Job+" "+r.Run] = h.finished(r.Job, r.Run)
			}
			for _, r := range tests.Rows {
				found[r.Job+" "+r.Run] = h.finished(r.Job, r.Run)
			}
		}
	}
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, r := range slices.SortedFunc(maps.Values(found), func(a, b boundary.Run) int { return cmp.Compare(b.StartedAt, a.StartedAt) }) {
		out = append(out, fmt.Sprintf("%s %s %s", r.Job, r.Run, r.State))
	}
	return out
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}
