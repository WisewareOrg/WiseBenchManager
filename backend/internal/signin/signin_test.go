package signin

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"golang.org/x/oauth2"
)

func settings(of map[string]string) func(string) string {
	return func(name string) string { return of[name] }
}

// inside is what Souschef shows to whom it lets in.
func inside(w http.ResponseWriter, r *http.Request) {
	if _, err := io.WriteString(w, "inside "+r.URL.RequestURI()); err != nil { //nolint:gosec // a mock page
		panic(err)
	}
}

// mockProvider signs in whoever comes, as the claims say.
type mockProvider struct {
	*httptest.Server
	key         *rsa.PrivateKey
	token, info map[string]any
	// broken is the path that answers with an error,.
	broken    string
	nonce     string
	challenge string
	secret    string
}

func newMockProvider(t *testing.T) *mockProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockProvider{key: key, secret: "secret", token: map[string]any{}, info: map[string]any{"sub": "ann", "groups": []string{"bench"}}}
	m.Server = httptest.NewServer(m)
	t.Cleanup(m.Close)
	return m
}

func (m *mockProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	switch r.URL.Path {
	case m.broken:
		w.WriteHeader(http.StatusInternalServerError)
		return
	case "/.well-known/openid-configuration":
		body = map[string]any{
			"issuer": m.URL, "authorization_endpoint": m.URL + "/authorize", "token_endpoint": m.URL + "/token",
			"jwks_uri": m.URL + "/keys", "userinfo_endpoint": m.URL + "/userinfo",
		}
	case "/keys":
		(&oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: m.key.Public(), KeyID: "k", Algorithm: "RS256"}}}).ServeHTTP(w, r)
		return
	case "/authorize":
		q := r.URL.Query()
		m.nonce, m.challenge = q.Get("nonce"), q.Get("code_challenge")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=code&state="+url.QueryEscape(q.Get("state")), http.StatusSeeOther) //nolint:gosec // a mock provider
		return
	case "/token":
		_, secret, _ := r.BasicAuth()
		if secret != m.secret || r.FormValue("code") != "code" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != m.challenge {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		claims := map[string]any{"iss": m.URL, "aud": "souschef", "sub": "ann", "nonce": m.nonce, "exp": time.Now().Add(time.Minute).Unix()}
		maps.Copy(claims, m.token)
		text, err := json.Marshal(claims)
		if err != nil {
			panic(err)
		}
		body = map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": oidctest.SignIDToken(m.key, "k", "RS256", string(text))}
	case "/userinfo":
		body = m.info
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		panic(err)
	}
}

// browser is a browser on a Souschef that has a provider, and that Souschef's address.
func browser(t *testing.T, m *mockProvider, groups string) (*http.Client, string) {
	t.Helper()
	var guarded http.Handler
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { guarded.ServeHTTP(w, r) }))
	t.Cleanup(app.Close)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(settings(map[string]string{
		"OIDC_ISSUER": m.URL, "OIDC_CLIENT_ID": "souschef", "OIDC_CLIENT_SECRET_FILE": secret, "OIDC_ALLOWED_GROUPS": groups,
		"SOUSCHEF_PUBLIC_URL": app.URL,
	}), http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	guarded = s.Guard(http.HandlerFunc(inside))
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}, app.URL
}

func read(t *testing.T, res *http.Response, err error) (int, string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func TestWhomTheProviderSignsInAndTheGroupsAllowGetsWhereTheyWereGoing(t *testing.T) {
	for name, c := range map[string]struct {
		groups string
		change func(*mockProvider)
		want   string
	}{
		"in a group that is named":        {"rig, bench", func(*mockProvider) {}, "inside /builds?x=1"},
		"no group is named":               {"", func(m *mockProvider) { m.info = map[string]any{"sub": "ann"} }, "inside /builds?x=1"},
		"the groups are in the token":     {"bench", func(m *mockProvider) { m.token["groups"], m.info = []string{"bench"}, map[string]any{"sub": "ann"} }, "inside /builds?x=1"},
		"in another group":                {"rig", func(*mockProvider) {}, notInAGroup},
		"a group in other capitals":       {"Bench", func(*mockProvider) {}, notInAGroup},
		"in no group, as null":            {"bench", func(m *mockProvider) { m.info["groups"] = nil }, notInAGroup},
		"groups that are not a list":      {"bench", func(m *mockProvider) { m.info["groups"] = "bench" }, failed},
		"a token for somebody else's app": {"", func(m *mockProvider) { m.token["aud"] = "other" }, failed},
		"a token of another provider":     {"", func(m *mockProvider) { m.token["iss"] = "http://other" }, failed},
		"a token that has expired":        {"", func(m *mockProvider) { m.token["exp"] = 1 }, failed},
		"a token of another sign-in":      {"", func(m *mockProvider) { m.token["nonce"] = "other" }, failed},
		"the claims of somebody else":     {"", func(m *mockProvider) { m.info["sub"] = "bob" }, failed},
		"a secret the provider refuses":   {"", func(m *mockProvider) { m.secret = "other" }, failed},
		"a token that another key signed": {"", func(m *mockProvider) {
			key, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			shown := m.key
			m.key = key
			m.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/keys" {
					(&oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: shown.Public(), KeyID: "k", Algorithm: "RS256"}}}).ServeHTTP(w, r)
					return
				}
				m.ServeHTTP(w, r)
			})
		}, failed},
		"a provider that is down":            {"", func(m *mockProvider) { m.broken = "/.well-known/openid-configuration" }, failed},
		"a provider that gives no user info": {"", func(m *mockProvider) { m.broken = "/userinfo" }, failed},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMockProvider(t)
			c.change(m)
			client, at := browser(t, m, c.groups)
			res, err := client.PostForm(at+"/auth/login", url.Values{"to": {"/builds?x=1"}})
			if _, body := read(t, res, err); !strings.Contains(body, written(c.want)) {
				t.Errorf("got %s", body)
			}
			res, err = client.Get(at + "/api/x")
			if status, body := read(t, res, err); (status == http.StatusOK) != strings.HasPrefix(c.want, "inside") {
				t.Errorf("after it: %d %s", status, body)
			}
		})
	}
}

// written is a text as the page writes it.
func written(text string) string { return strings.ReplaceAll(text, "'", "&#39;") }

func TestAnAnswerCountsOnlyInTheBrowserThatAsked(t *testing.T) {
	m := newMockProvider(t)
	client, at := browser(t, m, "")
	client.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if r.URL.Path == "/auth/callback" {
			return http.ErrUseLastResponse
		}
		return nil
	}
	res, err := client.PostForm(at+"/auth/login", url.Values{})
	read(t, res, err)
	back := res.Header.Get("Location")
	res, err = http.Get(back) //nolint:gosec // the address is the test's own server
	if status, body := read(t, res, err); status != http.StatusForbidden || !strings.Contains(body, written(tooLate)) {
		t.Errorf("another browser: %d %s", status, body)
	}
	res, err = client.Get(at + "/auth/callback?code=code&state=other")
	if _, body := read(t, res, err); !strings.Contains(body, written(tooLate)) {
		t.Errorf("another state: %s", body)
	}
	res, err = client.Get(back + "&error=access_denied")
	if _, body := read(t, res, err); !strings.Contains(body, written(refused)) {
		t.Errorf("cancelled: %s", body)
	}
	res, err = client.Get(back)
	if _, body := read(t, res, err); !strings.Contains(body, written(tooLate)) {
		t.Errorf("a second time: %s", body)
	}
}

func TestARestartWhileThePersonIsAtAProviderThatThenGoesDown(t *testing.T) {
	m := newMockProvider(t)
	m.broken = "/.well-known/openid-configuration"
	if who, err := newProvider(m.URL, "souschef", "secret", "", nil, http.DefaultTransport).identify(t.Context(), "code", url.Values{}); err == nil {
		t.Errorf("let in %q", who)
	}
}

// goneBrowser is a browser that left before its answer.
type goneBrowser struct{ http.ResponseWriter }

func (goneBrowser) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestABrowserThatLeavesIsLogged(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.Header.Set("Accept", "text/html")
	noPassword(t, inside).ServeHTTP(goneBrowser{httptest.NewRecorder()}, r)
	if !strings.Contains(out.String(), "the sign-in page broke off: io: read/write on closed pipe") {
		t.Error(out.String())
	}
}

func TestAProviderThatIsBackIsAskedAgain(t *testing.T) {
	m := newMockProvider(t)
	client, at := browser(t, m, "")
	m.broken = "/.well-known/openid-configuration"
	res, err := client.PostForm(at+"/auth/login", url.Values{})
	read(t, res, err)
	m.broken = ""
	res, err = client.PostForm(at+"/auth/login", url.Values{})
	if _, body := read(t, res, err); body != "inside /" {
		t.Error(body)
	}
}

// visit asks a handler in the same goroutine, so that a mock clock can run.
func visit(h http.Handler, method, at, token string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, at, strings.NewReader(""))
	if token != "" {
		r.AddCookie(&http.Cookie{Name: "souschef-session", Value: token}) //nolint:gosec // the browser's side of it
	}
	for _, h := range header {
		name, value, _ := strings.Cut(h, ": ")
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func noPassword(t *testing.T, next http.HandlerFunc) http.Handler {
	t.Helper()
	s, err := New(settings(map[string]string{"SOUSCHEF_DEV_LOGIN": "1"}), http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	return s.Guard(next)
}

func enter(h http.Handler, token string) string {
	return visit(h, "POST", "/auth/no-password", token).Result().Cookies()[0].Value
}

func TestWithoutASessionOnlyTheHealthCheckAnswers(t *testing.T) {
	h := noPassword(t, inside)
	for _, at := range []string{"/", "/builds/x", "/api/overview", "/api/live?t=core", "/download/j/1/a.img", "/_app/x.js", "/none"} {
		for _, token := range []string{"", "made-up"} {
			if w := visit(h, "GET", at, token); w.Code != http.StatusUnauthorized || w.Body.String() != "Sign in\n" {
				t.Errorf("%s: %d %s", at, w.Code, w.Body)
			}
		}
	}
	if w := visit(h, "GET", "/healthz", ""); w.Body.String() != "inside /healthz" {
		t.Errorf("health: %s", w.Body)
	}
	page := visit(h, "GET", "/builds?x=1&y=2", "", "Accept: text/html,*/*")
	if page.Code != http.StatusUnauthorized || !strings.Contains(page.Body.String(), `value="/builds?x=1&amp;y=2"`) ||
		strings.Contains(page.Body.String(), "/auth/login") {
		t.Errorf("the page: %d %s", page.Code, page.Body)
	}
}

func TestTheNoPasswordAccountIsThereOnlyWhenTheSettingsSaySo(t *testing.T) {
	m := newMockProvider(t)
	client, at := browser(t, m, "")
	res, err := client.PostForm(at+"/auth/no-password", url.Values{})
	status, body := read(t, res, err)
	res, err = client.PostForm(at+"/no-such-address", url.Values{})
	if s, b := read(t, res, err); s != status || b != body || s != http.StatusUnauthorized {
		t.Errorf("%d %s, another address %d %s", status, body, s, b)
	}

	h := noPassword(t, inside)
	if w := visit(h, "POST", "/auth/no-password", "", "Origin: http://elsewhere"); w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
		t.Errorf("from another site: %d", w.Code)
	}
	token := enter(h, "")
	if w := visit(h, "GET", "/a", token); w.Body.String() != "inside /a" {
		t.Errorf("signed in: %s", w.Body)
	}
	second := enter(h, token)
	if w := visit(h, "GET", "/a", token); w.Code != http.StatusUnauthorized {
		t.Errorf("the session before: %d", w.Code)
	}
	if w := visit(h, "POST", "/auth/logout", second); w.Code != http.StatusSeeOther || w.Result().Cookies()[0].MaxAge >= 0 {
		t.Errorf("sign-out: %d", w.Code)
	}
	if w := visit(h, "GET", "/a", second); w.Code != http.StatusUnauthorized {
		t.Errorf("after the sign-out: %d", w.Code)
	}
}

func TestASessionLasts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := noPassword(t, inside)
		used, unused := enter(h, ""), enter(h, "")
		status := func(token string) int { return visit(h, "GET", "/", token).Code }
		time.Sleep(idle - time.Second)
		if status(used) != http.StatusOK {
			t.Error("it ended before it was unused for long enough")
		}
		time.Sleep(time.Second)
		if status(unused) != http.StatusUnauthorized {
			t.Error("the unused one goes on")
		}
		for range 9 {
			time.Sleep(time.Hour)
			status(used)
		}
		time.Sleep(time.Hour - time.Second)
		if status(used) != http.StatusOK {
			t.Error("it ended too early")
		}
		time.Sleep(time.Second)
		if status(used) != http.StatusUnauthorized {
			t.Error("it goes on for longer than it may")
		}
	})
}

func TestWhatIsOpenEndsWithItsSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var ended time.Duration
		h := noPassword(t, func(_ http.ResponseWriter, r *http.Request) {
			start := time.Now()
			<-r.Context().Done()
			ended = time.Since(start)
		})
		token := enter(h, "")
		visit(h, "GET", "/api/live", token)
		if ended != life {
			t.Errorf("an open page kept its session for %s", ended)
		}
		token = enter(h, "")
		go visit(h, "GET", "/api/live", token)
		time.Sleep(5 * time.Hour)
		visit(h, "POST", "/auth/logout", token)
		synctest.Wait()
		if ended != 5*time.Hour {
			t.Errorf("a stream went on for %s", ended)
		}
	})
}

func TestSigningInLeadsNowhereElse(t *testing.T) {
	for to, want := range map[string]string{
		"/builds/a%2Fb/1?x=1": "/builds/a%2Fb/1?x=1", "": "/", "//evil.example": "/", "https://evil.example/x": "/x",
		"/\t/evil.example": "/", `/\evil.example`: "/%5Cevil.example", "////evil.example": "/evil.example", "javascript:alert(1)": "/",
	} {
		if got := local(to); got != want {
			t.Errorf("%q leads to %q", to, got)
		}
	}
}

func TestSettingsThatCannotWorkStopTheProgram(t *testing.T) {
	good := map[string]string{
		"OIDC_ISSUER": "https://id.example", "OIDC_CLIENT_ID": "souschef", "OIDC_CLIENT_SECRET": "secret", "SOUSCHEF_PUBLIC_URL": "HTTPS://souschef.example/",
	}
	for want, change := range map[string]map[string]string{
		"SOUSCHEF_DEV_LOGIN is neither 0 nor 1":                          {"SOUSCHEF_DEV_LOGIN": "yes"},
		"SOUSCHEF_PUBLIC_URL is not an address":                          {"SOUSCHEF_PUBLIC_URL": "souschef"},
		"SOUSCHEF_PUBLIC_URL must begin with https://":                   {"SOUSCHEF_PUBLIC_URL": "http://souschef.example"},
		"SOUSCHEF_PUBLIC_URL is not set":                                 {"SOUSCHEF_PUBLIC_URL": ""},
		"OIDC_ISSUER is not set":                                         {"OIDC_ISSUER": ""},
		"OIDC_ISSUER must begin with https://":                           {"OIDC_ISSUER": "http://id.example"},
		"OIDC_CLIENT_ID is not set":                                      {"OIDC_CLIENT_ID": ""},
		"OIDC_CLIENT_SECRET is not set":                                  {"OIDC_CLIENT_SECRET": ""},
		"OIDC_CLIENT_SECRET_FILE: open /none: no such file or directory": {"OIDC_CLIENT_SECRET": "", "OIDC_CLIENT_SECRET_FILE": "/none"},
		"OIDC_CLIENT_SECRET and OIDC_CLIENT_SECRET_FILE are both set":    {"OIDC_CLIENT_SECRET_FILE": "/none"},
		"SOUSCHEF_PUBLIC_URL must end after the name of the host":        {"SOUSCHEF_PUBLIC_URL": "https://souschef.example/sub?x=1"},
		"OIDC_ALLOWED_GROUPS names no group":                             {"OIDC_ALLOWED_GROUPS": " ,"},
	} {
		env := maps.Clone(good)
		maps.Copy(env, change)
		if _, err := New(settings(env), http.DefaultTransport); fmt.Sprint(err) != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
	if _, err := New(settings(nil), http.DefaultTransport); err == nil || !strings.HasPrefix(err.Error(), "there is no way to sign in") {
		t.Errorf("nothing set: %v", err)
	}
	s, err := New(settings(good), http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.setCookie(w, "session", "x", life)
	if c := w.Result().Cookies()[0]; c.Name != "__Host-souschef-session" || !c.Secure || !c.HttpOnly || c.MaxAge != 43200 {
		t.Errorf("the cookie over HTTPS: %+v", c)
	}
}
