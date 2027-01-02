package upstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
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
	for want, address := range map[string]string{
		"the address of Jenkins cannot be used": "http://[::1",
		"Jenkins is unreachable":                gone.URL,
		"Jenkins answered HTTP 500":             serving(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }),
		"the answer of Jenkins broke off":       serving(t, brokenOff),
		"Jenkins sent an answer that cannot be read": serving(t, func(w http.ResponseWriter, _ *http.Request) {
			reply(w, "<html>")
		}),
	} {
		if err := (Jenkins{URL: address}).JSON(t.Context(), "/api/json", new(any)); err == nil || err.Error() != want {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestHowLongAnAnswerMayTake(t *testing.T) {
	asks := map[string]func(context.Context, string, http.RoundTripper) error{
		"Jenkins": func(ctx context.Context, at string, over http.RoundTripper) error {
			return Jenkins{URL: at, Transport: over}.JSON(ctx, "/api/json", new(any))
		},
		"Jenkins, for a log": func(ctx context.Context, at string, over http.RoundTripper) error {
			_, err := Jenkins{URL: at, Transport: over}.Console(ctx, "job", 1, Chunk{})
			return err
		},
		"Bakery": func(ctx context.Context, at string, over http.RoundTripper) error {
			_, err := (&Bakery{URL: at, Org: "o", Transport: over}).Caches(ctx)
			return err
		},
	}
	for name, c := range map[string]struct {
		// begins is when the first half of the answer comes, and ends when the other does.
		begins, ends time.Duration
		// says is the error, for the name of the upstream; empty for none.
		says string
	}{
		"begins within 8 s":             {8*time.Second - time.Millisecond, 9 * time.Second, ""},
		"begins after 8 s":              {8*time.Second + time.Millisecond, 9 * time.Second, "%s did not answer in time"},
		"ends within a minute":          {0, time.Minute - time.Millisecond, ""},
		"stalls for more than a minute": {0, time.Minute + time.Millisecond, "the answer of %s broke off"},
	} {
		for upstream, ask := range asks {
			t.Run(upstream+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					began := time.Now()
					server := httptest.NewTestServer(t, signingIn(new(atomic.Int32), func(w http.ResponseWriter, _ *http.Request) {
						time.Sleep(time.Until(began.Add(c.begins)))
						w.Write([]byte("{")) //nolint:errcheck,gosec // whoever asked may have gone
						w.(http.Flusher).Flush()
						time.Sleep(time.Until(began.Add(c.ends)))
						w.Write([]byte("}")) //nolint:errcheck,gosec // whoever asked may have gone
					}))

					err := ask(t.Context(), "http://upstream.example.com", server.Client().Transport)

					says := ""
					if err != nil {
						says = err.Error()
					}
					named, _, _ := strings.Cut(upstream, ",")
					if want := strings.ReplaceAll(c.says, "%s", named); says != want {
						t.Errorf("the error is %q, want %q", says, want)
					}
				})
			})
		}
	}
}

func TestAnAnswerThatIsNotFoundIsToldApart(t *testing.T) {
	j := Jenkins{URL: serving(t, http.NotFound)}

	answer := j.JSON(t.Context(), "/api/json", new(any))
	_, _, file := j.Artifact(t.Context(), "a/b", 3, "out/x y.img")

	for what, err := range map[string]error{"an answer in JSON": answer, "a file": file} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("for %s the error is %v, want %v", what, err, ErrNotFound)
		}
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

	test.Same(t, "the error", err, nil)
	test.Same(t, "the chunk", got, Chunk{HTML: "hello", Next: 12, More: true, State: "next"})
	test.Same(t, "the address asked", asked, "/job/dir/job/job/7/logText/progressiveHtml?start=5")
	test.Same(t, "the state handed back", state, "before")
}

func TestAFileOfARunIsOpenedUnderItsEscapedName(t *testing.T) {
	var asked string
	j := Jenkins{URL: serving(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.EscapedPath()
		reply(w, "image")
	}) + "/"}

	// Jenkins names the job of a branch with a slash like this.
	file, size, err := j.Artifact(t.Context(), "dir/fix%2Foven", 2, "out/a b.img")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(file)

	test.Same(t, "the error", err, nil)
	test.Same(t, "the file", string(body), "image")
	test.Same(t, "its size", size, int64(5))
	test.Same(t, "the address asked", asked, "/job/dir/job/fix%252Foven/2/artifact/out/a%20b.img")
}

// signingIn signs in anyone as bakery does, counts that, and leaves every other question to handle.
func signingIn(logins *atomic.Int32, handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/dev-login" {
			handle(w, r)
			return
		}
		logins.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "bakery_session", Value: "s", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	}
}

func TestTheListOfProjectsMustBeReadable(t *testing.T) {
	for want, status := range map[string]int{
		"Bakery has no organisation o": http.StatusNotFound,
		"Bakery answered HTTP 403":     http.StatusForbidden,
		"Bakery answered HTTP 500":     http.StatusInternalServerError,
	} {
		b := &Bakery{Org: "o", URL: serving(t, signingIn(new(atomic.Int32), func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))}
		if _, err := b.Caches(t.Context()); err == nil || err.Error() != want {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func TestACacheIsReadPageByPage(t *testing.T) {
	// page is what is given after a key: a file of a size, and the key to go on after.
	type page struct {
		size int64
		next string
	}
	for name, c := range map[string]struct {
		pages map[string]page
		bytes int64
		says  string
	}{
		"one page":                        {map[string]page{"": {1, ""}}, 1, ""},
		"three pages":                     {map[string]page{"": {1, "a/b c"}, "a/b c": {10, "d"}, "d": {100, ""}}, 111, ""},
		"a page that leads to itself":     {map[string]page{"": {1, "a"}, "a": {10, "a"}}, 11, ""},
		"a second page that is not given": {map[string]page{"": {1, "a"}}, 0, "Bakery answered HTTP 500"},
	} {
		b := &Bakery{Org: "o", URL: serving(t, signingIn(new(atomic.Int32), func(w http.ResponseWriter, r *http.Request) {
			after := r.FormValue("after_key")
			page, given := c.pages[after]
			switch {
			case !strings.HasSuffix(r.URL.Path, "/objects"):
				reply(w, "{}")
			case !given:
				w.WriteHeader(http.StatusInternalServerError)
			default:
				delete(c.pages, after) // a page is given once
				reply(w, fmt.Sprintf(`{"items": [{"key": "k", "size_bytes": %d}], "next_cursor": %q}`, page.size, page.next))
			}
		})) + "/"}

		got, err := b.Space(t.Context(), Cache{"p", downloads})

		if got.Bytes != c.bytes || (err != nil || c.says != "") && fmt.Sprint(err) != c.says {
			t.Errorf("%s: %d bytes and the error %v, want %d and %q", name, got.Bytes, err, c.bytes, c.says)
		}
	}
}

func TestAProjectWithoutACacheIsPassedOver(t *testing.T) {
	m := mock.Empty()
	m.Project("field")
	m.Cache("orchard", "sstate")
	b := &Bakery{URL: serving(t, m.ServeHTTP) + "/bakery", Org: "org"}

	got, err := b.Caches(t.Context())

	test.Same(t, "the error", err, nil)
	test.Same(t, "the caches", got, []Cache{{Project: "orchard", Kind: "sstate"}})
}

func TestBakerySignsInAgainWhenItNoLongerTakesTheSession(t *testing.T) {
	var logins atomic.Int32
	b := &Bakery{Org: "o", URL: serving(t, signingIn(&logins, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }))}

	_, err := b.Caches(t.Context())

	test.Same(t, "the error", fmt.Sprint(err), "Bakery answered HTTP 401")
	test.Same(t, "how often it signed in", logins.Load(), int32(2))
}

func TestBakeryReportsASignInItIsRefused(t *testing.T) {
	for want, signIn := range map[string]http.HandlerFunc{
		"Bakery refused the sign-in": func(w http.ResponseWriter, _ *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "other", Value: "x", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		},
		"Bakery answered HTTP 403": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) },
	} {
		_, err := (&Bakery{URL: serving(t, signIn), Org: "o"}).Caches(t.Context())

		test.Same(t, "the error", fmt.Sprint(err), want)
	}
}
