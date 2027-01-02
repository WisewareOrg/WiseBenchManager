package signin

import (
	"net/http"
	"testing"
)

// websites are what a browser says of a request that another website makes: one under Souschef's host name, and one under
// another.
var websites = map[string][]string{
	"under the same host name": {"Origin: http://example.com:8080", "Sec-Fetch-Site: same-site"},
	"under another host name":  {"Origin: https://elsewhere.example", "Sec-Fetch-Site: cross-site"},
	"in an older browser":      {"Origin: https://elsewhere.example"},
}

func TestAnotherWebsiteCannotEndASignIn(t *testing.T) {
	for name, says := range websites {
		t.Run(name, func(t *testing.T) {
			h := noPassword(t, inside)
			token := enter(h, "")

			out := visit(h, "POST", "/auth/logout", token, says...)

			if out.Code != http.StatusForbidden || len(out.Result().Cookies()) != 0 {
				t.Errorf("the sign-out gives %d and the cookies %v, want %d and none", out.Code, out.Result().Cookies(), http.StatusForbidden)
			}
			if w := visit(h, "GET", "/a", token); w.Code != http.StatusOK {
				t.Errorf("the person then gets %d, want %d", w.Code, http.StatusOK)
			}
		})
	}
}

func TestWhatSomeoneSignedInGetsForbidsBeingShownInsideAnother(t *testing.T) {
	h := noPassword(t, inside)

	w := visit(h, "GET", "/a", enter(h, ""))

	if got := w.Header().Get("Content-Security-Policy"); w.Code != http.StatusOK || got != "frame-ancestors 'none'" {
		t.Errorf("a page is sent with the status %d and the policy %q", w.Code, got)
	}
}

func TestTheSignInPageForbidsBeingShownInsideAnother(t *testing.T) {
	w := visit(noPassword(t, inside), "GET", "/", "", "Accept: text/html")

	if got := w.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Errorf("the sign-in page is sent with the policy %q", got)
	}
}
