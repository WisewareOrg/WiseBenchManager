package signin

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// entrance is where people sign in without a password, over a database that outlives it.
type entrance struct {
	t        *testing.T
	database string
	memory   *SignIn
	http.Handler
}

func newEntrance(t *testing.T) *entrance {
	t.Helper()
	e := &entrance{t: t, database: test.Database(t)}
	e.startsAgain()
	return e
}

// startsAgain makes the entrance one that has seen nobody yet. The one before it goes on, as one that is cut off writes
// nothing at its end either.
func (e *entrance) startsAgain() {
	e.t.Helper()
	s, err := New(settings(map[string]string{"SOUSCHEF_DEV_LOGIN": "1"}), http.DefaultTransport)
	if err != nil {
		e.t.Fatal(err)
	}
	e.memory, e.Handler = s, s.Guard(storageAt(e.t, e.database), http.HandlerFunc(inside))
}

func storageAt(t *testing.T, address string) *store.Store {
	t.Helper()
	past, err := store.Open(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(past.Close)
	return past
}

// visit asks in the same goroutine, so that a mock clock can run.
func (e *entrance) visit(method, at, token string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, at, nil)
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "souschef-session", Value: token}) //nolint:gosec // the browser's side of it
	}
	for _, h := range header {
		name, value, _ := strings.Cut(h, ": ")
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	return w
}

// enter signs in, from a browser that had a sign-in or none, and gives the new one.
func (e *entrance) enter(token string) string {
	return e.visit(http.MethodPost, "/auth/no-password", token).Result().Cookies()[0].Value
}

// opens opens a screen that stays open until the test ends, and that nobody touches.
func (e *entrance) opens(token string) {
	e.t.Helper()
	ctx, leave := context.WithCancel(context.Background())
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, stays, nil)
	r.AddCookie(&http.Cookie{Name: "souschef-session", Value: token}) //nolint:gosec // the browser's side of it
	left := make(chan struct{})
	go func() {
		defer close(left)
		e.ServeHTTP(httptest.NewRecorder(), r)
	}()
	e.t.Cleanup(func() {
		leave()
		<-left
	})
}

// asks is the status that a request with a sign-in gets.
func (e *entrance) asks(token string) int { return e.visit(http.MethodGet, "/a", token).Code }

// leaves signs out, and gives what the browser then has of the sign-in.
func (e *entrance) leaves(token string) string {
	return e.visit(http.MethodPost, "/auth/logout", token).Result().Cookies()[0].Value
}

// stored are the sign-ins in the database.
func (e *entrance) stored() []string {
	e.t.Helper()
	return test.Rows(e.t, e.database, "sessions")
}

func (e *entrance) assertNobodyCanSignIn() {
	e.t.Helper()
	if w := e.visit(http.MethodPost, "/auth/no-password", ""); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), written(noStorage)) {
		e.t.Errorf("a new sign-in gives %d %s, want %d and %q", w.Code, w.Body, http.StatusServiceUnavailable, noStorage)
	}
}

func (e *entrance) assertGets(who, token string, want int) {
	e.t.Helper()
	if got := e.asks(token); got != want {
		e.t.Errorf("%s gets %d, want %d", who, got, want)
	}
}

func TestASignInOutlivesARestartAndNothingStoredIsOne(t *testing.T) {
	e := newEntrance(t)
	token := e.enter("")
	rows := e.stored()
	if len(rows) != 1 {
		t.Fatalf("the storage has the sign-ins %q, want one", rows)
	}
	for _, secret := range []string{token, hex.EncodeToString([]byte(token))} {
		if strings.Contains(rows[0], secret) {
			t.Errorf("the storage holds the cookie %s: %s", secret, rows[0])
		}
	}

	e.startsAgain()

	e.assertGets("who signed in before the restart", token, http.StatusOK)
}

func TestAnOpenScreenCountsAsUseWhenSouschefIsCutOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEntrance(t)
		token := e.enter("")
		e.opens(token)
		time.Sleep(3 * time.Hour)
		synctest.Wait()

		e.startsAgain()

		e.assertGets("whose screen was open for three hours", token, http.StatusOK)
	})
}

// An update can start the next Souschef before the last one has ended.
func TestTwoOverOneStorageKnowOfEachOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEntrance(t)
		token := e.enter("")
		last := *e
		e.startsAgain()
		e.assertGets("who signed in at the last one", token, http.StatusOK)

		time.Sleep(time.Hour)
		last.assertGets("who goes on there", token, http.StatusOK)
		time.Sleep(time.Hour)
		e.assertGets("who was there an hour ago", token, http.StatusOK)

		last.leaves(token)
		e.assertGets("who has signed out there", token, http.StatusUnauthorized)
	})
}

func TestASignInThatHasEndedIsNotKept(t *testing.T) {
	for name, c := range map[string]struct {
		open bool
		age  time.Duration
	}{
		"it was unused for too long": {false, 2 * time.Hour},
		"it was as old as it can":    {true, 12 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEntrance(t)
				token := e.enter("")
				if c.open {
					e.opens(token)
				}
				old := e.stored()
				time.Sleep(c.age)

				e.enter("")

				if rows := e.stored(); len(old) != 1 || len(rows) != 1 || rows[0] == old[0] {
					t.Errorf("the storage has the sign-ins %q after %q, want the new one alone", rows, old)
				}
			})
		})
	}
}

func TestAScreenIsOpenWhileTheStorageOnlyReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEntrance(t)
		token := e.enter("")
		e.opens(token)
		time.Sleep(10 * time.Second)

		back := test.Refused(t, e.database)
		time.Sleep(3 * time.Hour)
		synctest.Wait()

		e.assertGets("whose screen is open, while the storage only reads,", token, http.StatusOK)
		e.assertNobodyCanSignIn()

		back()
		time.Sleep(10 * time.Second)
		e.enter("") // the storage lacks the last use of the other one

		e.assertGets("the same person, once the storage is right again,", token, http.StatusOK)
	})
}

func TestSignInsWhileTheStorageIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEntrance(t)
		leaves, remains := e.enter(""), e.enter("")
		if rows := e.stored(); len(rows) != 2 {
			t.Fatalf("the storage has the sign-ins %q, want two", rows)
		}

		back := test.Gone(t, e.database)
		e.assertGets("who stays, while the storage is gone,", remains, http.StatusOK)
		e.assertGets("who is about to leave", leaves, http.StatusOK)
		if left := e.leaves(leaves); left != "" {
			t.Errorf("after signing out the browser still has %q", left)
		}
		e.assertGets("who has left, while the storage is gone,", leaves, http.StatusUnauthorized)
		e.assertNobodyCanSignIn()

		back()
		time.Sleep(10 * time.Second)
		e.assertGets("who has left, once the storage is back,", leaves, http.StatusUnauthorized)
		e.assertGets("who stayed, once the storage is back,", remains, http.StatusOK)
		if rows := e.stored(); len(rows) != 1 {
			t.Errorf("the storage has the sign-ins %q after the next request, want one", rows)
		}
	})
}

func TestASignInThatCannotBeLookedUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEntrance(t)
		token := e.enter("")
		e.startsAgain()
		back := test.Gone(t, e.database)

		for accept, c := range map[string]struct{ kind, says string }{
			"text/html": {"text/html; charset=utf-8", written(noStorage)}, "application/json": {"text/plain; charset=utf-8", noStorage},
		} {
			w := e.visit(http.MethodGet, "/", token, "Accept: "+accept)
			if kind := w.Header().Get("Content-Type"); w.Code != http.StatusServiceUnavailable || kind != c.kind || !strings.Contains(w.Body.String(), c.says) {
				t.Errorf("who asks for %s gets %d %s %s, want %d %s and %q", accept, w.Code, kind, w.Body, http.StatusServiceUnavailable, c.kind, c.says)
			}
			if w := e.visit(http.MethodGet, "/", "", "Accept: "+accept); w.Code != http.StatusUnauthorized {
				t.Errorf("who has no cookie and asks for %s gets %d, want %d", accept, w.Code, http.StatusUnauthorized)
			}
		}

		back()
		time.Sleep(10 * time.Second)

		e.assertGets("who signed in before, once the storage is back,", token, http.StatusOK)
	})
}

func TestSigningOutIsTheFirstThingAfterARestart(t *testing.T) {
	for name, trouble := range map[string]func(e *entrance) (back func()){
		"the storage answers": func(*entrance) func() { return func() {} },
		"the storage is gone": func(e *entrance) func() { return test.Gone(e.t, e.database) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEntrance(t)
				token := e.enter("")
				e.startsAgain()

				back := trouble(e)
				e.leaves(token)

				e.assertGets("who has signed out", token, http.StatusUnauthorized)
				back()
				time.Sleep(10 * time.Second)
				e.assertGets("who has signed out, once the storage answers,", token, http.StatusUnauthorized)
				if rows := e.stored(); len(rows) != 0 {
					t.Errorf("the storage has the sign-ins %q, want none", rows)
				}
			})
		})
	}
}
