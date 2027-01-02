package signin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// websites are what a browser says of a request that another website makes: one under Souschef's host name, and one under
// another.
var websites = map[string][]string{
	"under the same host name": {"Origin: http://example.com:8080", "Sec-Fetch-Site: same-site"},
	"under another host name":  {"Origin: https://elsewhere.example", "Sec-Fetch-Site: cross-site"},
	"in an older browser":      {"Origin: https://elsewhere.example"},
}

func TestAnotherWebsiteCanSignNobodyInOrOut(t *testing.T) {
	for name, says := range websites {
		t.Run(name, func(t *testing.T) {
			e := newEntrance(t)
			token := e.enter("")

			out := e.visit("POST", "/auth/logout", token, says...)
			in := e.visit("POST", "/auth/no-password", "", says...)

			for what, w := range map[string]*httptest.ResponseRecorder{"sign-out": out, "sign-in": in} {
				if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
					t.Errorf("the %s gives %d and the cookies %v, want %d and none", what, w.Code, w.Result().Cookies(), http.StatusForbidden)
				}
			}
			if w := e.visit("GET", "/a", token); w.Code != http.StatusOK {
				t.Errorf("the person then gets %d, want %d", w.Code, http.StatusOK)
			}
		})
	}
}

func TestNoOtherWebsiteCanShowAPageInsideItsOwn(t *testing.T) {
	e := newEntrance(t)
	for what, c := range map[string]struct {
		token string
		want  int
	}{
		"a page":           {e.enter(""), http.StatusOK},
		"the sign-in page": {"", http.StatusUnauthorized},
	} {
		w := e.visit("GET", "/a", c.token, "Accept: text/html")

		if got := w.Header().Get("Content-Security-Policy"); w.Code != c.want || got != "frame-ancestors 'none'" {
			t.Errorf("%s is sent with the status %d and the policy %q, want %d and that no other may show it", what, w.Code, got, c.want)
		}
	}
}
