package web

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// serving is the routes over a Live that has read the mock once, and the folder of the pages.
func serving(t *testing.T, m *mock.Mock) (Server, string) {
	t.Helper()
	up := httptest.NewServer(m)
	t.Cleanup(up.Close)
	jenkins := upstream.Jenkins{URL: up.URL + "/jenkins", User: "reader", Password: "secret"}
	all := live.New(jenkins, nil, live.Links{})
	go all.Run(t.Context())
	all.First(t.Context())
	pages := t.TempDir()
	return Server{Live: all, Builds: builds.New(all.Finished, jenkins, ""), Space: &builds.Scale{Objects: (*upstream.Bakery)(nil).Objects}, Jenkins: jenkins, Pages: pages}, pages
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

func TestADownloadThatBreaksOffIsLogged(t *testing.T) {
	s, _ := serving(t, mock.New(time.Now()))
	out := logged(t)
	s.Handler().ServeHTTP(&gone{http.Header{}}, httptest.NewRequest("GET", "/download/group%2Forchard/1/out/apple.img", nil))
	if !strings.Contains(out.String(), "a download broke off: the browser left") {
		t.Errorf("log %q", out)
	}
}

func TestADownloadJenkinsDoesNotGiveIsABadGateway(t *testing.T) {
	m := mock.New(time.Now())
	s, _ := serving(t, m)
	m.Break("/artifact/out/apple.img")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/download/group%2Forchard/1/out/apple.img", nil))
	if w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "127.0.0.1") {
		t.Errorf("%d %q", w.Code, w.Body)
	}
}

func TestAStepOrLastThatIsNoNumberIsNone(t *testing.T) {
	s, _ := serving(t, mock.New(time.Now()))
	whole := httptest.NewRecorder()
	s.Handler().ServeHTTP(whole, httptest.NewRequest("GET", "/api/runs/group%2Forchard/1/log/0/0", nil))
	odd := httptest.NewRecorder()
	s.Handler().ServeHTTP(odd, httptest.NewRequest("GET", "/api/runs/group%2Forchard/1/log/x/y", nil))
	if odd.Code != http.StatusOK || odd.Body.String() != whole.Body.String() {
		t.Errorf("%d %q", odd.Code, odd.Body)
	}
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
	}
}

func TestAStreamEndsWhenItsBrowserLeaves(t *testing.T) {
	s, _ := serving(t, mock.New(time.Now()))
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	ended := make(chan struct{})
	go func() {
		s.stream(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/live?t=core", nil).WithContext(ctx))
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
	res, err := http.Get(up.URL + "/api/live?t=other") //nolint:gosec // the test's own server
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
