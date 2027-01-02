package main

import (
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"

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
	inHouse(t, func(t *testing.T, h *house) {
		addresses := h.stocked(h.start)
		ended := h.cookies()
		h.signOut()
		h.signIn()
		signedIn := h.cookies()

		forged := []*http.Cookie{{Name: signedIn[0].Name, Value: strings.Repeat("A", len(signedIn[0].Value))}} // #nosec G124 -- the browser's side of it
		for who, cookies := range map[string][]*http.Cookie{"who never signed in": nil, "with a forged sign-in": forged, "whose sign-in has ended": ended} {
			h.as(cookies)
			// A page asks this to learn that its sign-in has ended.
			res, err := h.browser.Head(h.at + "/api/projects")
			status, _ := test.Arrived(t, res, err)
			same(t, "the head of /api/projects for somebody "+who, status, http.StatusUnauthorized)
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

// pages is an address of each page that there is.
func pages(t *testing.T) []string {
	t.Helper()
	var out []string
	err := fs.WalkDir(os.DirFS("../../frontend/src/routes"), ".", func(name string, _ fs.DirEntry, err error) error {
		if path.Base(name) == "+page.svelte" {
			out = append(out, path.Join("/", regexp.MustCompile(`\[+(\w+)\]+`).ReplaceAllString(path.Dir(name), "$1")))
		}
		return err
	})
	if err != nil || len(out) == 0 {
		t.Fatalf("the pages %v are found, with the error %v", out, err)
	}
	return out
}

func TestEachPageIsSentForNoOtherWebsiteToShow(t *testing.T) {
	inHouse(t, func(t *testing.T, h *house) {
		h.start()
		look := func(address string) []any {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.at+address, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Accept", "text/html")
			res, err := h.browser.Do(req)
			status, body := test.Arrived(t, res, err)
			return []any{status, body == "the pages", res.Header.Get("Content-Security-Policy")}
		}

		for _, address := range pages(t) {
			same(t, address+" for somebody who is signed in", look(address), []any{http.StatusOK, true, "frame-ancestors 'none'"})
		}
		h.signOut()
		same(t, "the page to sign in", look("/"), []any{http.StatusUnauthorized, false, "frame-ancestors 'none'"})
	})
}
