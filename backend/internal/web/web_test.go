package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// connection is that of a browser, to which nothing can be written once it has left.
type connection struct {
	*httptest.ResponseRecorder
	left atomic.Bool
}

func (c *connection) Write(more []byte) (int, error) {
	if c.left.Load() {
		return 0, errors.New("the browser left")
	}
	return c.ResponseRecorder.Write(more)
}

func TestWhatBreaksOffIsLogged(t *testing.T) {
	onMockClock(t, func(t *testing.T, s *site) {
		run := s.mock.Run("apple", orchard)
		run.Keep(image, []byte("image"))
		run.End("SUCCESS")
		s.start()
		for address, c := range map[string]struct {
			// ends is what the answer panics with. A browser takes one that is not aborted for the whole.
			ends any
			says string
		}{
			"/healthz":    {nil, "an answer broke off: the browser left"},
			fileAt(image): {http.ErrAbortHandler, "a download broke off: the browser left"},
		} {
			out := test.Logged(t)
			gone := &connection{ResponseRecorder: httptest.NewRecorder()}
			gone.left.Store(true)

			var ended any
			func() {
				defer func() { ended = recover() }()
				s.handler.ServeHTTP(gone, httptest.NewRequest("GET", address, nil))
			}()

			same(t, "how the answer of "+address+" ends", ended, c.ends)
			if !strings.Contains(out.String(), c.says) {
				t.Errorf("the log of %s is %q, want %q in it", address, out, c.says)
			}
		}
	})
}

// writes puts a file into a folder.
func writes(t *testing.T, folder, name, text string) {
	t.Helper()
	at := filepath.Join(folder, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o750), os.WriteFile(at, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func TestPagesAreFilesOfTheFolderAndAnyOtherAddressIsThePage(t *testing.T) {
	onMockClock(t, func(t *testing.T, s *site) {
		writes(t, s.pages, "index.html", "the page")
		writes(t, s.pages, "_app/immutable/a.js", "script")
		writes(t, s.pages, "other.txt", "other")
		s.start()

		for address, want := range map[string][]string{
			"/_app/immutable/a.js": {"script", "public, max-age=31536000, immutable"},
			"/other.txt":           {"other", "no-cache"},
			"/builds/x/1/apple":    {"the page", "no-cache"},
			"/_app":                {"the page", "no-cache"},
		} {
			got := s.get(address)
			same(t, address+", and how long it is kept", []string{got.body, got.header.Get("Cache-Control")}, want)
		}
	})
}

func TestNoPathLeadsOutOfThePages(t *testing.T) {
	onMockClock(t, func(t *testing.T, s *site) {
		writes(t, s.pages, "index.html", "the page")
		writes(t, filepath.Dir(s.pages), "outside.txt", "not for the browser")
		outside := filepath.Join(filepath.Dir(s.pages), "outside.txt")
		s.start()

		for _, path := range []string{
			"/../outside.txt", "/_app/../../outside.txt", "/..%2Foutside.txt", "/%2e%2e/outside.txt", "/%2e%2e%2foutside.txt",
			"/_app/..%2f..%2foutside.txt", "/..%5Coutside.txt", "/" + outside, "/" + url.PathEscape(outside),
		} {
			if got := s.get(path); got.status < http.StatusBadRequest && got.body != "the page" {
				t.Errorf("%s gives %d %s, want the page or a refusal", path, got.status, got.body)
			}
		}
	})
}

func TestAStreamEndsWhenItsBrowserLeaves(t *testing.T) {
	onMockClock(t, func(t *testing.T, s *site) {
		s.start()
		ctx, leave := context.WithCancel(t.Context())
		browser := &connection{ResponseRecorder: httptest.NewRecorder()}
		var ended atomic.Bool
		go func() {
			s.handler.ServeHTTP(browser, httptest.NewRequest("GET", "/api/live?t=status", nil).WithContext(ctx))
			ended.Store(true)
		}()
		synctest.Wait()
		said := browser.Body.String()
		if ended.Load() || !strings.Contains(said, `"topic":"status"`) {
			t.Fatalf("the stream has ended: %t, and has said %q", ended.Load(), said)
		}
		// The pages take the time from it.
		if !strings.Contains(said, `"topic":"beat"`) {
			t.Errorf("the stream opens with %q, want a beat in it", said)
		}

		browser.left.Store(true)
		leave()
		synctest.Wait()

		if !ended.Load() {
			t.Error("the stream goes on")
		}
	})
}

// told is what a stream says of each topic within 10 s.
func (s *site) told(topics ...string) map[string]string {
	s.t.Helper()
	ctx, leave := context.WithTimeout(s.t.Context(), 10*time.Second)
	defer leave()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://souschef.example.com/api/live?"+url.Values{"t": topics}.Encode(), nil)
	if err != nil {
		s.t.Fatal(err)
	}
	res, err := s.browser.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // the browser has left
	out := map[string]string{}
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		var message struct {
			Topic   string
			Payload json.RawMessage
		}
		if text, sent := strings.CutPrefix(lines.Text(), "data: "); sent && json.Unmarshal([]byte(text), &message) == nil {
			out[message.Topic] = string(message.Payload)
		}
	}
	return out
}

func TestAStreamBeatsAndSaysNothingOfWhatNoScreenKeepsCurrent(t *testing.T) {
	onMockClock(t, func(t *testing.T, s *site) {
		s.start()
		want := map[string]string{"": "null", "other": "null", "run:": "null", "run:apple": "null", "run:apple/9": "null", "run:apple/x": "null"}

		got := s.told(slices.Collect(maps.Keys(want))...)

		if got["beat"] == "" {
			t.Error("the stream sends no beat while nothing changes")
		}
		delete(got, "beat")
		same(t, "what the stream says of the topics", got, want)
	})
}

func TestAnOpenPageOfAPastRunLearnsWhatJenkinsDeletes(t *testing.T) {
	onMockClock(t, func(t *testing.T, s *site) {
		run := s.mock.Run("apple", orchard)
		run.Keep(image, []byte("image"))
		run.End("SUCCESS")
		s.start()
		time.AfterFunc(time.Second, run.DropFiles)

		got := s.told("run:apple/1")["run:apple/1"]

		var shown boundary.Run
		if err := json.Unmarshal([]byte(got), &shown); err != nil {
			t.Fatal(err)
		}
		same(t, "log and files", test.Kept(shown), "log kept, "+image+" deleted")
	})
}
