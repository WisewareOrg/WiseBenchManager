package live_test

import (
	"context"
	"net/http/httptest"
	"reflect"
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

const orchard = "https://git.example/group/orchard.git"

// reader is a Live that reads a mock Jenkins and bakery. It runs on the mock clock, and only its database is reached over
// a real socket.
type reader struct {
	*live.Live
	t       *testing.T
	mock    *mock.Mock
	jenkins upstream.Jenkins
	// bakery is nil when there is none.
	bakery *upstream.Bakery
}

// onMockClock runs a test with upstreams that hold nothing and a Live that is not started yet.
func onMockClock(t *testing.T, tell func(h *reader)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		m := mock.Empty()
		over := httptest.NewTestServer(t, m).Client().Transport
		tell(&reader{
			t: t, mock: m,
			jenkins: upstream.Jenkins{URL: "http://upstream.example.com/jenkins", User: "reader", Password: "secret", Transport: over},
			bakery:  &upstream.Bakery{URL: "http://upstream.example.com/bakery", Org: "org", Transport: over},
		})
	})
}

// start lets the Live read until the test ends.
func (h *reader) start() {
	h.t.Helper()
	past, err := store.Open(h.t.Context(), test.Database(h.t))
	if err != nil {
		h.t.Fatal(err)
	}
	h.Live = live.New(h.jenkins, h.bakery, past)
	ctx, stop := context.WithCancel(context.Background())
	var loops sync.WaitGroup
	loops.Go(func() { h.Run(ctx) })
	h.t.Cleanup(func() {
		stop()
		loops.Wait()
		past.Close()
	})
}

// wait lets the stated 10 s pass, and then all that they set going.
func (h *reader) wait() {
	time.Sleep(10 * time.Second)
	synctest.Wait()
}

// now is what goes on.
func (h *reader) now() boundary.Now {
	h.t.Helper()
	now, ok := h.Topic("now").(boundary.Now)
	if !ok {
		h.t.Fatal("nothing is said of what goes on")
	}
	return now
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}
