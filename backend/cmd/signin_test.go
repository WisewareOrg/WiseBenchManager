package main

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// as makes the browser one that has these cookies and no other.
func (h *house) as(cookies []*http.Cookie) {
	h.t.Helper()
	at, err := url.Parse(h.at)
	if err != nil {
		h.t.Fatal(err)
	}
	h.newJar()
	h.browser.Jar.SetCookies(at, cookies)
}

func TestWhoGetsData(t *testing.T) {
	inHouse(t, func(h *house) {
		h.mock.Cache("orchard", "sstate").Put("first", 100)
		h.mock.Whole("apple", orchard)
		h.mock.Keeps("apple", orchard, mock.ImagesPlan, map[string]int{"out/apple.img": 500}).End("SUCCESS")
		h.mock.Bakes("pear", orchard).TestsOn("rig1")
		h.start()
		h.wait()
		addresses := h.everything(runAt("pear", "1"))
		ended := h.cookies()
		h.signOut()
		h.signIn()
		signedIn := h.cookies()

		forged := []*http.Cookie{{Name: signedIn[0].Name, Value: strings.Repeat("A", len(signedIn[0].Value))}} // #nosec G124 -- the browser's side of it
		for who, cookies := range map[string][]*http.Cookie{"who never signed in": nil, "with a forged sign-in": forged, "whose sign-in has ended": ended} {
			h.as(cookies)
			for _, address := range append([]string{"/api/live?t=status&t=now&t=run:pear/1"}, addresses...) {
				status, body := h.get(address)
				same(t, address+" for somebody "+who, []any{status, body}, []any{http.StatusUnauthorized, "Sign in\n"})
			}
		}
		h.as(signedIn)
		for _, address := range addresses {
			same(t, address+" for somebody who is signed in", h.status(address), http.StatusOK)
		}
	})
}

func TestAScreenWhoseSignInEndsGetsNothingMore(t *testing.T) {
	for name, end := range map[string]func(h *house){
		"the person signs out":            (*house).signOut,
		"the sign-in is as old as it can": func(*house) { time.Sleep(12 * time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				pear := h.mock.Bakes("pear", orchard)
				h.start()
				topics := []string{"status", "now", "run:pear/1"}
				s := h.watch(topics...)
				h.wait()
				end(h)
				h.still()
				before := map[string]string{}
				for _, topic := range topics {
					if before[topic] = s.raw(topic); before[topic] == "" {
						t.Fatalf("the screen was sent nothing of %s while its sign-in was good", topic)
					}
				}

				pear.End("SUCCESS")
				h.wait()

				for _, topic := range topics {
					same(t, "what the screen has of "+topic, s.raw(topic), before[topic])
				}
				h.signIn()
				same(t, "the run, for somebody who is signed in", h.runs(orchard), []string{"pear 1 passed"})
			})
		})
	}
}

func TestASignInOutlivesARestartAndNothingStoredIsOne(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		cookies := h.cookies()
		rows := test.Rows(t, h.database, "sessions")
		if len(rows) != 1 || len(cookies) != 1 {
			t.Fatalf("rows %q and cookies %v, want one of each", rows, cookies)
		}
		for _, secret := range []string{cookies[0].Value, hex.EncodeToString([]byte(cookies[0].Value))} {
			if strings.Contains(rows[0], secret) {
				t.Errorf("the storage holds the cookie %s: %s", secret, rows[0])
			}
		}

		h.stop()
		h.open()
		h.as(cookies)

		same(t, "a question for data after the restart", h.status("/api/projects"), http.StatusOK)
	})
}

func TestAnOpenScreenCountsAsUseWhenSouschefIsCutOff(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		h.watch("status")
		time.Sleep(3 * time.Hour)
		h.still()

		// The first one goes on, as one that is cut off writes nothing at its end either.
		next := newHouse(h.t, h.mock)
		next.still, next.env["DB_URL"] = h.still, h.database
		next.open()
		next.as(h.cookies())

		same(t, "a question for data to the Souschef that comes after it", next.status("/api/projects"), http.StatusOK)
	})
}

func TestASignInThatHasEndedIsNotKept(t *testing.T) {
	for name, age := range map[string]time.Duration{"it was unused for too long": 2 * time.Hour, "it was as old as it can": 12 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				h.start()
				if age > 2*time.Hour {
					h.watch("status")
				}
				old := test.Rows(t, h.database, "sessions")
				time.Sleep(age)

				h.signIn()

				rows := test.Rows(t, h.database, "sessions")
				if len(old) != 1 || len(rows) != 1 || rows[0] == old[0] {
					t.Errorf("the storage has the sign-ins %q after %q, want the new one alone", rows, old)
				}
			})
		})
	}
}

// triesToSignIn asks for a sign-in without a password, and gives the answer.
func (h *house) triesToSignIn() (status int, body string) {
	h.t.Helper()
	h.newJar()
	return h.post("/auth/no-password")
}

const noStorage = "Souschef cannot reach its storage"

func TestAScreenIsOpenWhileTheStorageOnlyReads(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		h.watch("status")
		h.wait()
		cookies := h.cookies()

		back := test.Refused(t, h.database)
		time.Sleep(3 * time.Hour)
		h.still()

		same(t, "a question for data while the storage only reads", h.status("/api/projects"), http.StatusOK)
		if status, body := h.triesToSignIn(); status != http.StatusServiceUnavailable || !strings.Contains(body, noStorage) {
			t.Errorf("a new sign-in gives %d %s, want %d and %q", status, body, http.StatusServiceUnavailable, noStorage)
		}

		back()
		h.wait()
		h.as(cookies)

		same(t, "a question for data once the storage is right again", h.status("/api/projects"), http.StatusOK)
	})
}

func TestSignInsWhileTheStorageIsGone(t *testing.T) {
	inHouse(t, func(h *house) {
		h.start()
		leaves := h.cookies()
		h.newJar()
		h.signIn()
		stays := h.cookies()
		same(t, "number of stored sign-ins", len(test.Rows(t, h.database, "sessions")), 2)
		h.status("/")

		back := test.Gone(t, h.database)
		same(t, "the page for somebody who is signed in, while the storage is gone", h.status("/"), http.StatusOK)
		h.as(leaves)
		same(t, "the page for the other one", h.status("/"), http.StatusOK)
		h.signOut()
		same(t, "number of cookies after signing out", len(h.cookies()), 0)
		h.as(leaves)
		same(t, "the page with the sign-in that was ended, while the storage is gone", h.status("/"), http.StatusUnauthorized)
		if status, body := h.triesToSignIn(); status != http.StatusServiceUnavailable || !strings.Contains(body, noStorage) {
			t.Errorf("a new sign-in gives %d %s, want %d and %q", status, body, http.StatusServiceUnavailable, noStorage)
		}

		back()
		h.wait()
		h.as(leaves)
		same(t, "the page with the sign-in that was ended, once the storage is back", h.status("/"), http.StatusUnauthorized)
		h.as(stays)
		same(t, "the page for who stayed, once the storage is back", h.status("/"), http.StatusOK)
		synctest.Wait()
		same(t, "number of stored sign-ins after the next request", len(test.Rows(t, h.database, "sessions")), 1)
	})
}

// opensAgain starts Souschef again, so that it has seen nobody yet, and gives the cookies of somebody who was signed in.
func (h *house) opensAgain() []*http.Cookie {
	h.t.Helper()
	h.start()
	cookies := h.cookies()
	h.stop()
	h.open()
	return cookies
}

func TestASignInThatCannotBeLookedUp(t *testing.T) {
	inHouse(t, func(h *house) {
		cookies := h.opensAgain()
		asks := func(accept string) (status int, kind, body string) {
			request, err := http.NewRequestWithContext(h.t.Context(), http.MethodGet, h.at+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Accept", accept)
			res, err := h.browser.Do(request)
			status, body = h.read(res, err)
			kind, _, _ = strings.Cut(res.Header.Get("Content-Type"), ";")
			return status, kind, body
		}

		back := test.Gone(t, h.database)

		for accept, want := range map[string]string{"text/html": "text/html", "application/json": "text/plain"} {
			h.as(cookies)
			if status, kind, body := asks(accept); status != http.StatusServiceUnavailable || kind != want || !strings.Contains(body, noStorage) {
				t.Errorf("who asks for %s gets %d %s %s, want %d %s and %q", accept, status, kind, body, http.StatusServiceUnavailable, want, noStorage)
			}
			h.newJar()
			status, _, _ := asks(accept)
			same(t, "who has no cookie and asks for "+accept, status, http.StatusUnauthorized)
		}

		back()
		h.wait()
		h.as(cookies)
		same(t, "a question for data once the storage is back", h.status("/api/projects"), http.StatusOK)
	})
}

func TestSigningOutIsTheFirstThingAfterARestart(t *testing.T) {
	for name, trouble := range map[string]func(h *house) (back func()){
		"the storage answers": func(*house) func() { return func() {} },
		"the storage is gone": func(h *house) func() { return test.Gone(h.t, h.database) },
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				cookies := h.opensAgain()

				back := trouble(h)
				h.as(cookies)
				h.signOut()

				h.as(cookies)
				same(t, "a question with the old sign-in", h.status("/"), http.StatusUnauthorized)
				back()
				h.wait()
				same(t, "a question with it once the storage answers", h.status("/"), http.StatusUnauthorized)
				h.still()
				same(t, "number of stored sign-ins after that question", len(test.Rows(t, h.database, "sessions")), 0)
			})
		})
	}
}
