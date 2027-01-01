package upstream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// serving is a server that answers with handle, and its address.
func serving(t *testing.T, handle http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(handle)
	t.Cleanup(s.Close)
	return s.URL
}

func reply(w http.ResponseWriter, text string) {
	if _, err := io.WriteString(w, text); err != nil {
		panic(err)
	}
}

func brokenOff(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "10")
	reply(w, "abc")
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

func TestAnErrorNamesTheUpstreamAndNeverItsAddress(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for want, c := range map[string]struct {
		address string
		handle  http.HandlerFunc
		wait    time.Duration
	}{
		"the address of Jenkins cannot be used": {address: "http://[::1"},
		"Jenkins is unreachable":                {address: gone.URL},
		"Jenkins answered HTTP 500":             {handle: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }},
		"the answer of Jenkins broke off":       {handle: brokenOff},
		"Jenkins sent an answer that cannot be read": {handle: func(w http.ResponseWriter, _ *http.Request) {
			reply(w, "<html>")
		}},
		"Jenkins did not answer in time": {wait: 20 * time.Millisecond, handle: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }},
	} {
		address := c.address
		if c.handle != nil {
			address = serving(t, c.handle)
		}
		ctx := t.Context()
		if c.wait > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, c.wait)
			defer cancel()
		}
		var into map[string]any
		err := Jenkins{URL: address}.JSON(ctx, "/api/json", &into)
		if err == nil || err.Error() != want {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestAnAnswerThatIsNotFoundIsToldApart(t *testing.T) {
	j := Jenkins{URL: serving(t, http.NotFound)}
	if err := j.JSON(t.Context(), "/api/json", new(any)); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
	if _, _, err := j.Artifact(t.Context(), "a/b", 3, "out/x y.img"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestTheConsoleGoesOnWhereItStopped(t *testing.T) {
	var asked, state string
	j := Jenkins{URL: serving(t, func(w http.ResponseWriter, r *http.Request) {
		asked, state = r.URL.RequestURI(), r.Header.Get("X-ConsoleAnnotator")
		w.Header().Set("X-ConsoleAnnotator", "next")
		w.Header().Set("X-Text-Size", "12")
		w.Header().Set("X-More-Data", "true")
		reply(w, "hello")
	})}
	got, err := j.Console(t.Context(), "dir/job", 7, Chunk{Next: 5, State: "before"})
	if err != nil || got != (Chunk{HTML: "hello", Next: 12, More: true, State: "next"}) {
		t.Errorf("got %+v, %v", got, err)
	}
	if asked != "/job/dir/job/job/7/logText/progressiveHtml?start=5" || state != "before" {
		t.Errorf("asked %s with %q", asked, state)
	}
}

func TestTheConsoleFailsWithTheUpstream(t *testing.T) {
	for name, handle := range map[string]http.HandlerFunc{
		"refused":   func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) },
		"broke off": brokenOff,
	} {
		if _, err := (Jenkins{URL: serving(t, handle)}).Console(t.Context(), "job", 1, Chunk{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestAFileOfARunIsOpenedUnderItsEscapedName(t *testing.T) {
	var asked string
	j := Jenkins{URL: serving(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.EscapedPath()
		reply(w, "image")
	})}
	file, size, err := j.Artifact(t.Context(), "dir/job", 2, "out/a b.img")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(file)
	if err != nil || string(body) != "image" || size != 5 || asked != "/job/dir/job/job/2/artifact/out/a%20b.img" {
		t.Errorf("%q, %d, %q, %v", body, size, asked, err)
	}
}

// bakery is a bakery with one project and its cache, which signs in anyone and gives each path the status that answers
// says; a path it does not list is 404.
func bakery(t *testing.T, answers map[string]int) (*Bakery, *atomic.Int32) {
	t.Helper()
	var logins atomic.Int32
	at := serving(t, func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if path == "/auth/dev-login" {
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "bakery_session", Value: "s", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			return
		}
		status, ok := answers[path]
		if !ok {
			status = http.StatusNotFound
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			reply(w, `{"items":[{"slug":"p","backends":["sstate"]}]}`)
		}
	})
	return &Bakery{URL: at, Org: "o"}, &logins
}

func TestTheListOfProjectsMustBeReadable(t *testing.T) {
	for want, status := range map[string]int{
		"Bakery has no organisation o": http.StatusNotFound,
		"Bakery answered HTTP 403":     http.StatusForbidden,
		"Bakery answered HTTP 500":     http.StatusInternalServerError,
	} {
		b, _ := bakery(t, map[string]int{"/orgs/o/projects": status})
		if _, err := b.Objects(t.Context()); err == nil || err.Error() != want {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestNoBakeryHoldsNoObjects(t *testing.T) {
	var none *Bakery
	if _, err := none.Objects(t.Context()); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
	b, _ := bakery(t, map[string]int{"/orgs/o/projects": 200})
	if _, err := b.Objects(t.Context()); !errors.Is(err, ErrNotFound) {
		t.Errorf("a project whose objects are not there: %v", err)
	}
}

func TestAProjectWithoutACacheIsPassedOver(t *testing.T) {
	m := mock.Empty()
	m.Project("field")
	m.Cache("orchard", "sstate").Put("first", 7)
	b := &Bakery{URL: serving(t, m.ServeHTTP) + "/bakery", Org: "org"}

	got, err := b.Objects(t.Context())

	if want := []Object{{Key: "first", Size: 7}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

func TestBakerySignsInAgainWhenItNoLongerTakesTheSession(t *testing.T) {
	b, logins := bakery(t, map[string]int{"/orgs/o/projects": 401})
	if _, err := b.Objects(t.Context()); err == nil || err.Error() != "Bakery answered HTTP 401" {
		t.Errorf("got %v", err)
	}
	if logins.Load() != 2 {
		t.Errorf("%d sign-ins for an answer of 401 and one more try", logins.Load())
	}
}

func TestBakeryReportsASignInItIsRefused(t *testing.T) {
	refused := serving(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/auth/dev-login") {
			http.SetCookie(w, &http.Cookie{Name: "other", Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			return
		}
		w.WriteHeader(403)
	})
	if _, err := (&Bakery{URL: refused, Org: "o"}).Objects(t.Context()); err == nil || err.Error() != "Bakery refused the sign-in" {
		t.Errorf("no session cookie: %v", err)
	}
	down := serving(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) })
	if _, err := (&Bakery{URL: down, Org: "o"}).Objects(t.Context()); err == nil || err.Error() != "Bakery answered HTTP 403" {
		t.Errorf("sign-in answered 403: %v", err)
	}
}
