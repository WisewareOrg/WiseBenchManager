package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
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
