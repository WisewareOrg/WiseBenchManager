package web

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// serving is the routes over a Live that has read the mock once, and the folder of the pages.
func serving(t *testing.T, m *mock.Mock) (Server, string) {
	t.Helper()
	up := httptest.NewServer(m)
	t.Cleanup(up.Close)
	jenkins := upstream.Jenkins{URL: up.URL + "/jenkins", User: "reader", Password: "secret"}
	past, err := store.Open(t.Context(), test.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	all := live.New(jenkins, nil, past)
	ctx, stop := context.WithCancel(t.Context())
	var loops sync.WaitGroup
	loops.Go(func() { all.Run(ctx) })
	t.Cleanup(func() {
		stop()
		loops.Wait()
		past.Close()
	})
	all.First(t.Context())
	pages := t.TempDir()
	return Server{Live: all, Jenkins: jenkins, Past: past, Pages: pages}, pages
}

// gone is the connection of a browser that has left: nothing can be written to it.
type gone struct{ header http.Header }

func (g *gone) Header() http.Header       { return g.header }
func (g *gone) WriteHeader(int)           {}
func (g *gone) Write([]byte) (int, error) { return 0, errors.New("the browser left") }

func logged(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &out
}

func TestAnAnswerThatBreaksOffIsLogged(t *testing.T) {
	out := logged(t)
	answer(&gone{http.Header{}}, "ok", nil)
	if !strings.Contains(out.String(), "an answer broke off: the browser left") {
		t.Errorf("log %q", out)
	}
}

func TestADownloadThatBreaksOffIsLoggedAndAborted(t *testing.T) {
	s, _ := serving(t, mock.New(time.Now()))
	out := logged(t)
	defer func() {
		if ended := recover(); ended != http.ErrAbortHandler { //nolint:errorlint // net/http compares it so as well
			t.Errorf("the answer ends with %v, want it aborted", ended)
		}
		if !strings.Contains(out.String(), "broke off: the browser left") {
			t.Errorf("log %q", out)
		}
	}()

	// The run goes on, so its files are known without the storage.
	s.Handler().ServeHTTP(&gone{http.Header{}}, httptest.NewRequest("GET", "/download/group%2Forchard/3/records/apple.tar.gz", nil))
}

func TestPagesAreFilesOfTheFolderAndAnyOtherAddressIsThePage(t *testing.T) {
	s, pages := serving(t, mock.New(time.Now()))
	for name, text := range map[string]string{"index.html": "the page", "_app/immutable/a.js": "script", "other.txt": "other"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(pages, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pages, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string][2]string{
		"/_app/immutable/a.js": {"script", "public, max-age=31536000, immutable"},
		"/other.txt":           {"other", "no-cache"},
		"/builds/x/1/apple":    {"the page", "no-cache"},
		"/_app":                {"the page", "no-cache"},
	} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Body.String() != want[0] || w.Header().Get("Cache-Control") != want[1] {
			t.Errorf("%s: %q, %q", path, w.Body, w.Header().Get("Cache-Control"))
		}
		if got := w.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
			t.Errorf("%s is sent with the policy %q, so another website can show it inside its own page", path, got)
		}
	}
}

func TestNoPathLeadsOutOfThePages(t *testing.T) {
	s, pages := serving(t, mock.New(time.Now()))
	outside := filepath.Join(filepath.Dir(pages), "outside.txt")
	for file, text := range map[string]string{filepath.Join(pages, "index.html"): "the page", outside: "not for the browser"} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	up := httptest.NewServer(s.Handler())
	t.Cleanup(up.Close)

	for _, path := range []string{
		"/../outside.txt", "/_app/../../outside.txt", "/..%2Foutside.txt", "/%2e%2e/outside.txt", "/%2e%2e%2foutside.txt",
		"/_app/..%2f..%2foutside.txt", "/..%5Coutside.txt", "/" + outside, "/" + url.PathEscape(outside),
	} {
		res, err := http.Get(up.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		if err := errors.Join(err, res.Body.Close()); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode < http.StatusBadRequest && string(body) != "the page" {
			t.Errorf("%s gives %d %s, want the page or a refusal", path, res.StatusCode, body)
		}
	}
}

func TestAStreamEndsWhenItsBrowserLeaves(t *testing.T) {
	s, _ := serving(t, mock.New(time.Now()))
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	ended := make(chan struct{})
	go func() {
		s.stream(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/live?t=status", nil).WithContext(ctx))
		close(ended)
	}()
	time.Sleep(50 * time.Millisecond)
	leave()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("the stream goes on")
	}
}

func TestAStreamBeatsWhileNothingChanges(t *testing.T) {
	t.Parallel()
	s, _ := serving(t, mock.New(time.Now()))
	up := httptest.NewServer(s.Handler())
	t.Cleanup(up.Close)
	res, err := http.Get(up.URL + "/api/live?t=other")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // the test is over
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		if strings.Contains(lines.Text(), `"topic":"beat"`) {
			return
		}
	}
	t.Error("the stream ended without a beat")
}
