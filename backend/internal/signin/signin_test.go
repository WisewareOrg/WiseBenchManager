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

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"golang.org/x/oauth2"
)

func settings(of map[string]string) func(string) string {
	return func(name string) string { return of[name] }
}

// stays is the address of an answer that goes on until the browser leaves or the sign-in ends.
const stays = "/stays"

// inside is what Souschef shows to whom it lets in.
func inside(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == stays {
		if err := http.NewResponseController(w).Flush(); err != nil {
			panic(err)
		}
		<-r.Context().Done()
		return
	}
	if _, err := io.WriteString(w, "inside "+r.URL.RequestURI()); err != nil { //nolint:gosec // a mock page
		panic(err)
	}
}

const (
	// here is where the browser finds Souschef, and provided where it finds the provider.
	here     = "https://souschef.example.com"
	provided = "https://id.example.com"
)

// mockProvider signs in whoever comes, as the claims say.
type mockProvider struct {
	// shown is the key that the provider publishes, and key the one that it signs with.
	shown, key *rsa.PrivateKey
	// who is the account that signs in; the claims of the token and of the user info can say otherwise.
	who         string
	token, info map[string]any
	// broken is the path that answers with an error, and hangs the one that never answers.
	broken, hangs string
	// refuses says that the provider sends the person back without signing them in.
	refuses   bool
	nonce     string
	challenge string
	secret    string
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newMockProvider(t *testing.T) *mockProvider {
	t.Helper()
	key := newKey(t)
	return &mockProvider{shown: key, key: key, who: "ann", secret: "secret", token: map[string]any{}, info: map[string]any{"groups": []string{"bench"}}}
}

func (m *mockProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	switch r.URL.Path {
	case m.broken:
		w.WriteHeader(http.StatusInternalServerError)
		return
	case m.hangs:
		// Only once all of a request is read does its server see that whoever asked has gone.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			panic(err)
		}
		<-r.Context().Done()
		return
	case "/.well-known/openid-configuration":
		body = map[string]any{
			"issuer": provided, "authorization_endpoint": provided + "/authorize", "token_endpoint": provided + "/token",
			"jwks_uri": provided + "/keys", "userinfo_endpoint": provided + "/userinfo",
		}
	case "/keys":
		(&oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: m.shown.Public(), KeyID: "k", Algorithm: "RS256"}}}).ServeHTTP(w, r)
		return
	case "/authorize":
		q := r.URL.Query()
		m.nonce, m.challenge = q.Get("nonce"), q.Get("code_challenge")
		back := url.Values{"state": {q.Get("state")}, "code": {"code"}}
		if m.refuses {
			back = url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusSeeOther) //nolint:gosec // a mock provider
		return
	case "/token":
		_, secret, _ := r.BasicAuth()
		if secret != m.secret || r.FormValue("code") != "code" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != m.challenge {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		claims := map[string]any{"iss": provided, "aud": "souschef", "sub": m.who, "nonce": m.nonce, "exp": time.Now().Add(time.Minute).Unix()}
		maps.Copy(claims, m.token)
		text, err := json.Marshal(claims)
		if err != nil {
			panic(err)
		}
		body = map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": oidctest.SignIDToken(m.key, "k", "RS256", string(text))}
	case "/userinfo":
		body["sub"] = m.who
		maps.Copy(body, m.info)
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		panic(err)
	}
}

// storage is a storage of the test's own.
func storage(t *testing.T) *store.Store {
	t.Helper()
	return storageAt(t, test.Database(t))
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

// browser is a browser in front of a Souschef and its provider, with more settings than those of the provider. All of it
// is in memory, but for the storage.
func browser(t *testing.T, m *mockProvider, more map[string]string) *http.Client {
	t.Helper()
	var guarded http.Handler
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if "https://"+r.Host == provided {
			m.ServeHTTP(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	}))
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"OIDC_ISSUER": provided, "OIDC_CLIENT_ID": "souschef", "OIDC_CLIENT_SECRET_FILE": secret, "SOUSCHEF_PUBLIC_URL": here,
	}
	maps.Copy(env, more)
	client := server.Client()
	s, err := New(settings(env), client.Transport)
	if err != nil {
		t.Fatal(err)
	}
	guarded = s.Guard(storage(t), http.HandlerFunc(inside))
	if client.Jar, err = cookiejar.New(nil); err != nil {
		t.Fatal(err)
	}
	return client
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

// logged is what is logged from now to the end of the test.
func logged(t *testing.T) *strings.Builder {
	t.Helper()
	var out strings.Builder
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &out
}

func TestWhomTheProviderSignsInAndTheGroupsAllowGetsWhereTheyWereGoing(t *testing.T) {
	const in = "inside /builds?x=1"
	type account struct {
		groups string
		change func(*mockProvider)
		want   string
	}
	// of is somebody of whom the provider says that they are in these groups.
	of := func(who string, groups ...string) func(*mockProvider) {
		return func(m *mockProvider) { m.who, m.info["groups"] = who, append([]string{}, groups...) }
	}
	accounts := map[string]account{
		"no group is named, in one":                 {"", of("bob", "bench"), in},
		"no group is named, in several":             {"", of("cem", "bench", "rig"), in},
		"no group is named, in none":                {"", of("dee"), in},
		"several are named, in one of them":         {"rig, bench", of("bob", "bench", "kitchen"), in},
		"several are named, in all of them":         {"rig, bench", of("cem", "bench", "rig"), in},
		"several are named, in another":             {"rig, bench", of("bob", "kitchen"), notInAGroup},
		"several are named, in one that is longer":  {"rig, bench", of("bob", "benchmark"), notInAGroup},
		"several are named, in one that is shorter": {"rig, bench", of("bob", "ben"), notInAGroup},
		"several are named, in none":                {"rig, bench", of("dee"), notInAGroup},
		"a group in other capitals":                 {"Bench", of("bob", "bench"), notInAGroup},
		"the groups are in the token":               {"bench", func(m *mockProvider) { m.token["groups"], m.info = []string{"bench"}, nil }, in},
		"a token for somebody else's app":           {"", func(m *mockProvider) { m.token["aud"] = "other" }, failed},
		"a token of another provider":               {"", func(m *mockProvider) { m.token["iss"] = "https://other.example" }, failed},
		"a token that has expired":                  {"", func(m *mockProvider) { m.token["exp"] = 1 }, failed},
		"a token of another sign-in":                {"", func(m *mockProvider) { m.token["nonce"] = "other" }, failed},
		"the claims of somebody else":               {"", func(m *mockProvider) { m.info["sub"] = "bob" }, failed},
		"a token that another key signed":           {"", func(m *mockProvider) { m.key = newKey(t) }, failed},
		"a secret the provider refuses":             {"", func(m *mockProvider) { m.secret = "other" }, failed},
		"a provider that refuses the person":        {"", func(m *mockProvider) { m.refuses = true }, refused},
		"a provider that is down":                   {"", func(m *mockProvider) { m.broken = "/.well-known/openid-configuration" }, failed},
		"a provider that gives no user info":        {"", func(m *mockProvider) { m.broken = "/userinfo" }, failed},
		"a provider that never answers":             {"", func(m *mockProvider) { m.hangs = "/.well-known/openid-configuration" }, failed},
		"a provider that answers no more":           {"", func(m *mockProvider) { m.hangs = "/token" }, failed},
	}
	elsewhere := map[string]any{"groups": "more"}
	for name, change := range map[string]func(*mockProvider){
		"nothing is said of groups":         func(m *mockProvider) { m.info = nil },
		"the groups are null":               func(m *mockProvider) { m.info["groups"] = nil },
		"the groups are a text":             func(m *mockProvider) { m.info["groups"] = "bench" },
		"the groups are numbers":            func(m *mockProvider) { m.info["groups"] = []int{1} },
		"more groups are elsewhere":         func(m *mockProvider) { m.info["_claim_names"] = elsewhere },
		"the token says more are elsewhere": func(m *mockProvider) { m.token["_claim_names"] = elsewhere },
	} {
		accounts[name+", one is named"] = account{"bench", change, failed}
		accounts[name+", none is named"] = account{"", change, failed}
	}
	for name, c := range accounts {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out := logged(t)
				m := newMockProvider(t)
				c.change(m)
				client := browser(t, m, map[string]string{"OIDC_ALLOWED_GROUPS": c.groups})

				res, err := client.PostForm(here+"/auth/login", url.Values{"to": {"/builds?x=1"}})

				if _, body := read(t, res, err); !strings.Contains(body, written(c.want)) {
					t.Errorf("got %s, want %q in it", body, c.want)
				}
				res, err = client.Get(here + "/api/x")
				status, body := read(t, res, err)
				if (status == http.StatusOK) != (c.want == in) {
					t.Errorf("a question for data after it: %d %s", status, body)
				}
				if name := fmt.Sprintf("%q signed in", m.who); strings.Contains(out.String(), name) != (c.want == in) {
					t.Errorf("the log %q has %s: want %v", out, name, c.want == in)
				}
			})
		})
	}
}

// written is a text as the page writes it.
func written(text string) string { return strings.ReplaceAll(text, "'", "&#39;") }

func TestAnAnswerCountsOnlyInTheBrowserThatAsked(t *testing.T) {
	m := newMockProvider(t)
	client := browser(t, m, nil)
	client.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if r.URL.Path == "/auth/callback" {
			return http.ErrUseLastResponse
		}
		return nil
	}
	res, err := client.PostForm(here+"/auth/login", url.Values{})
	read(t, res, err)
	back := res.Header.Get("Location")
	res, err = (&http.Client{Transport: client.Transport}).Get(back)
	if status, body := read(t, res, err); status != http.StatusForbidden || !strings.Contains(body, written(tooLate)) {
		t.Errorf("another browser: %d %s", status, body)
	}
	res, err = client.Get(here + "/auth/callback?code=code&state=other")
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
	over := httptest.NewTestServer(t, m).Client().Transport
	if who, err := newProvider(provided, "souschef", "secret", "", nil, over).identify(t.Context(), "code", url.Values{}); err == nil {
		t.Errorf("let in %q", who)
	}
}

// goneBrowser is a browser that left before its answer.
type goneBrowser struct{ http.ResponseWriter }

func (goneBrowser) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestABrowserThatLeavesIsLogged(t *testing.T) {
	out := logged(t)
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.Header.Set("Accept", "text/html")
	noPassword(t, inside).ServeHTTP(goneBrowser{httptest.NewRecorder()}, r)
	if !strings.Contains(out.String(), "the sign-in page broke off: io: read/write on closed pipe") {
		t.Error(out.String())
	}
}

func TestAProviderThatIsBackIsAskedAgain(t *testing.T) {
	m := newMockProvider(t)
	client := browser(t, m, nil)
	m.broken = "/.well-known/openid-configuration"
	res, err := client.PostForm(here+"/auth/login", url.Values{})
	read(t, res, err)
	m.broken = ""
	res, err = client.PostForm(here+"/auth/login", url.Values{})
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
	return noPasswordOn(t, storage(t), next)
}

func noPasswordOn(t *testing.T, past *store.Store, next http.HandlerFunc) http.Handler {
	t.Helper()
	s, err := New(settings(map[string]string{"SOUSCHEF_DEV_LOGIN": "1"}), http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	return s.Guard(past, next)
}

func enter(h http.Handler, token string) string {
	return visit(h, "POST", "/auth/no-password", token).Result().Cookies()[0].Value
}

func TestWithoutASessionOnlyTheHealthCheckAnswers(t *testing.T) {
	h := noPassword(t, inside)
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
	for name, setting := range map[string]string{"nothing is said of it": "", "it is refused": "0"} {
		t.Run(name, func(t *testing.T) {
			client := browser(t, newMockProvider(t), map[string]string{"SOUSCHEF_DEV_LOGIN": setting})

			res, err := client.PostForm(here+"/auth/no-password", url.Values{})

			status, body := read(t, res, err)
			res, err = client.PostForm(here+"/no-such-address", url.Values{})
			if s, b := read(t, res, err); s != status || b != body || s != http.StatusUnauthorized {
				t.Errorf("%d %s, another address %d %s", status, body, s, b)
			}
		})
	}
	h := noPassword(t, inside)
	if w := visit(h, "POST", "/auth/no-password", "", "Origin: http://elsewhere"); w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 {
		t.Errorf("from another site: %d", w.Code)
	}
	token := enter(h, "")
	if w := visit(h, "GET", "/a", token); w.Body.String() != "inside /a" {
		t.Errorf("signed in: %s", w.Body)
	}
	enter(h, token)
	if w := visit(h, "GET", "/a", token); w.Code != http.StatusUnauthorized {
		t.Errorf("the session before: %d", w.Code)
	}
}

// ways are the two ways to sign in, by the address of each.
var ways = map[string]string{"through a provider": "/auth/login", "without a password": "/auth/no-password"} // #nosec G101 -- addresses

// person is somebody who has signed in, with a browser of their own.
type person struct {
	t      *testing.T
	client *http.Client
	token  *http.Cookie
}

func signedIn(t *testing.T, way string) *person {
	t.Helper()
	p := &person{t: t, client: browser(t, newMockProvider(t), map[string]string{"SOUSCHEF_DEV_LOGIN": "1"})}
	res, err := p.client.PostForm(here+way, url.Values{})
	if _, body := read(t, res, err); body != "inside /" {
		t.Fatalf("the sign-in gives %s", body)
	}
	at, err := url.Parse(here)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range p.client.Jar.Cookies(at) {
		if strings.HasSuffix(c.Name, "-session") {
			p.token = c
		}
	}
	if p.token == nil {
		t.Fatal("the browser has no session")
	}
	return p
}

// asks asks for data with the sign-in that the person had, whatever the browser has made of it since.
func (p *person) asks() int {
	p.t.Helper()
	r, err := http.NewRequestWithContext(p.t.Context(), http.MethodGet, here+"/api/x", nil)
	if err != nil {
		p.t.Fatal(err)
	}
	r.AddCookie(p.token)
	res, err := (&http.Client{Transport: p.client.Transport}).Do(r)
	status, _ := read(p.t, res, err)
	return status
}

// opens opens a screen that stays open until the test ends, and that nobody touches.
func (p *person) opens() {
	p.t.Helper()
	r, err := http.NewRequestWithContext(p.t.Context(), http.MethodGet, here+stays, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	res, err := p.client.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { res.Body.Close() }) //nolint:errcheck,gosec // the test is over
}

func TestAfterSigningOutTheOldSignInIsWorthNothing(t *testing.T) {
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			p := signedIn(t, way)
			if status := p.asks(); status != http.StatusOK {
				t.Fatalf("before signing out a question for data gives %d", status)
			}

			res, err := p.client.PostForm(here+"/auth/logout", url.Values{})
			read(t, res, err)

			if status := p.asks(); status != http.StatusUnauthorized {
				t.Errorf("a question for data with the old sign-in gives %d, want %d", status, http.StatusUnauthorized)
			}
			res, err = p.client.Get(here + "/api/x")
			if status, _ := read(t, res, err); status != http.StatusUnauthorized {
				t.Errorf("a question for data from the same browser gives %d, want %d", status, http.StatusUnauthorized)
			}
		})
	}
}

func TestSigningOutWithAMadeUpSignInEndsNobodyElses(t *testing.T) {
	h := noPassword(t, inside)
	token := enter(h, "")

	out := visit(h, "POST", "/auth/logout", "made-up")

	if out.Code != http.StatusSeeOther {
		t.Errorf("signing out gives %d, want %d", out.Code, http.StatusSeeOther)
	}
	if w := visit(h, "GET", "/a", token); w.Code != http.StatusOK {
		t.Errorf("a question for data from somebody else gives %d, want %d", w.Code, http.StatusOK)
	}
}

func TestHowLongASignInLasts(t *testing.T) {
	for name, way := range ways {
		for what, c := range map[string]struct {
			// open says that a screen is open all the time, and used is when the person asked for something.
			open bool
			used []time.Duration
			age  time.Duration
			want int
		}{
			"12 h less a second, with a screen open": {true, nil, 12*time.Hour - time.Second, http.StatusOK},
			"12 h, with a screen open":               {true, nil, 12 * time.Hour, http.StatusUnauthorized},
			"2 h less a second, unused":              {false, nil, 2*time.Hour - time.Second, http.StatusOK},
			"2 h, unused":                            {false, nil, 2 * time.Hour, http.StatusUnauthorized},
			"3 h, with a screen open and untouched":  {true, nil, 3 * time.Hour, http.StatusOK},
			"3 h, used less than 2 h ago":            {false, []time.Duration{time.Hour + time.Second}, 3 * time.Hour, http.StatusOK},
			"3 h, used 2 h ago":                      {false, []time.Duration{time.Hour}, 3 * time.Hour, http.StatusUnauthorized},
		} {
			t.Run(name+", "+what, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p := signedIn(t, way)
					began := time.Now()
					if c.open {
						p.opens()
					}
					for _, at := range c.used {
						time.Sleep(time.Until(began.Add(at)))
						p.asks()
					}
					time.Sleep(time.Until(began.Add(c.age)))

					if status := p.asks(); status != c.want {
						t.Errorf("a question for data gives %d, want %d", status, c.want)
					}
				})
			})
		}
	}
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
