package signin

import (
	"fmt"
	"io"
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

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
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

// browser is a browser in front of a Souschef and its provider, with more settings than those of the provider. All of it
// is in memory, but for the storage.
func browser(t *testing.T, m *mock.Provider, more map[string]string) *http.Client {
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
	guarded = s.Guard(storageAt(t, test.Database(t)), http.HandlerFunc(inside))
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

func TestWhomTheProviderSignsInAndTheGroupsAllowGetsWhereTheyWereGoing(t *testing.T) {
	const in = "inside /builds?x=1"
	type account struct {
		groups string
		change func(*mock.Provider)
		want   string
	}
	// of is somebody of whom the provider says that they are in these groups.
	of := func(who string, groups ...string) func(*mock.Provider) {
		return func(m *mock.Provider) { m.Who, m.Info["groups"] = who, append([]string{}, groups...) }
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
		"the groups are in the token":               {"bench", func(m *mock.Provider) { m.Token["groups"], m.Info = []string{"bench"}, nil }, in},
		"a token for somebody else's app":           {"", func(m *mock.Provider) { m.Token["aud"] = "other" }, failed},
		"a token of another provider":               {"", func(m *mock.Provider) { m.Token["iss"] = "https://other.example" }, failed},
		"a token that has expired":                  {"", func(m *mock.Provider) { m.Token["exp"] = 1 }, failed},
		"a token of another sign-in":                {"", func(m *mock.Provider) { m.Token["nonce"] = "other" }, failed},
		"the claims of somebody else":               {"", func(m *mock.Provider) { m.Info["sub"] = "bob" }, failed},
		"a token that another key signed":           {"", func(m *mock.Provider) { m.Forged = true }, failed},
		"a secret the provider refuses":             {"", func(m *mock.Provider) { m.Secret = "other" }, failed},
		"a provider that refuses the person":        {"", func(m *mock.Provider) { m.Refuses = true }, refused},
		"a provider that is down":                   {"", func(m *mock.Provider) { m.Broken = "/.well-known/openid-configuration" }, failed},
		"a provider that gives no user info":        {"", func(m *mock.Provider) { m.Broken = "/userinfo" }, failed},
		"a provider that never answers":             {"", func(m *mock.Provider) { m.Hangs = "/.well-known/openid-configuration" }, failed},
		"a provider that answers no more":           {"", func(m *mock.Provider) { m.Hangs = "/token" }, failed},
	}
	elsewhere := map[string]any{"groups": "more"}
	for name, change := range map[string]func(*mock.Provider){
		"nothing is said of groups":         func(m *mock.Provider) { m.Info = nil },
		"the groups are null":               func(m *mock.Provider) { m.Info["groups"] = nil },
		"the groups are a text":             func(m *mock.Provider) { m.Info["groups"] = "bench" },
		"the groups are numbers":            func(m *mock.Provider) { m.Info["groups"] = []int{1} },
		"more groups are elsewhere":         func(m *mock.Provider) { m.Info["_claim_names"] = elsewhere },
		"the token says more are elsewhere": func(m *mock.Provider) { m.Token["_claim_names"] = elsewhere },
	} {
		accounts[name+", one is named"] = account{"bench", change, failed}
		accounts[name+", none is named"] = account{"", change, failed}
	}
	for name, c := range accounts {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out := test.Logged(t)
				m := mock.NewProvider(provided, "secret")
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
				if name := fmt.Sprintf("%q signed in", m.Who); strings.Contains(out.String(), name) != (c.want == in) {
					t.Errorf("the log %q has %s: want %v", out, name, c.want == in)
				}
			})
		})
	}
}

// written is a text as the page writes it.
func written(text string) string { return strings.ReplaceAll(text, "'", "&#39;") }

func TestAnAnswerCountsOnlyInTheBrowserThatAsked(t *testing.T) {
	m := mock.NewProvider(provided, "secret")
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
	res, err = (&http.Client{Transport: client.Transport}).Get(here + "/auth/callback?code=code")
	if _, body := read(t, res, err); !strings.Contains(body, written(tooLate)) {
		t.Errorf("another browser, and no state: %s", body)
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

func TestNobodyIsLetInWhoComesBackWhileTheProviderIsDown(t *testing.T) {
	m := mock.NewProvider(provided, "secret")
	m.Broken = "/.well-known/openid-configuration"
	over := httptest.NewTestServer(t, m).Client().Transport
	if who, err := newProvider(provided, "souschef", "secret", "", nil, over).identify(t.Context(), "code", url.Values{}); err == nil {
		t.Errorf("let in %q", who)
	}
}

// goneBrowser is a browser that left before its answer.
type goneBrowser struct{ http.ResponseWriter }

func (goneBrowser) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestABrowserThatLeavesIsLogged(t *testing.T) {
	out := test.Logged(t)
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.Header.Set("Accept", "text/html")
	newEntrance(t).ServeHTTP(goneBrowser{httptest.NewRecorder()}, r)
	if !strings.Contains(out.String(), "the sign-in page broke off: io: read/write on closed pipe") {
		t.Error(out.String())
	}
}

func TestAProviderThatIsBackIsAskedAgain(t *testing.T) {
	m := mock.NewProvider(provided, "secret")
	client := browser(t, m, nil)
	m.Broken = "/.well-known/openid-configuration"
	res, err := client.PostForm(here+"/auth/login", url.Values{})
	read(t, res, err)
	m.Broken = ""
	res, err = client.PostForm(here+"/auth/login", url.Values{})
	if _, body := read(t, res, err); body != "inside /" {
		t.Error(body)
	}
}

func TestWithoutASessionOnlyTheHealthCheckAnswers(t *testing.T) {
	e := newEntrance(t)
	if w := e.visit("GET", "/healthz", ""); w.Body.String() != "inside /healthz" {
		t.Errorf("health: %s", w.Body)
	}
	page := e.visit("GET", "/builds?x=1&y=2", "", "Accept: text/html,*/*")
	if page.Code != http.StatusUnauthorized || !strings.Contains(page.Body.String(), `value="/builds?x=1&amp;y=2"`) ||
		strings.Contains(page.Body.String(), "/auth/login") {
		t.Errorf("the page: %d %s", page.Code, page.Body)
	}
}

func TestTheNoPasswordAccountIsThereOnlyWhenTheSettingsSaySo(t *testing.T) {
	for name, setting := range map[string]string{"nothing is said of it": "", "it is refused": "0"} {
		t.Run(name, func(t *testing.T) {
			client := browser(t, mock.NewProvider(provided, "secret"), map[string]string{"SOUSCHEF_DEV_LOGIN": setting})

			res, err := client.PostForm(here+"/auth/no-password", url.Values{})

			status, body := read(t, res, err)
			res, err = client.PostForm(here+"/no-such-address", url.Values{})
			if s, b := read(t, res, err); s != status || b != body || s != http.StatusUnauthorized {
				t.Errorf("%d %s, another address %d %s", status, body, s, b)
			}
		})
	}
	e := newEntrance(t)
	if w := e.visit("GET", "/a", e.enter("")); w.Body.String() != "inside /a" {
		t.Errorf("signed in: %s", w.Body)
	}
}

func TestANewSignInEndsTheOneBefore(t *testing.T) {
	e := newEntrance(t)
	before := e.enter("")

	after := e.enter(before)

	test.Same(t, "what the sign-in before and the new one get", []int{e.asks(before), e.asks(after)}, []int{http.StatusUnauthorized, http.StatusOK})
}

// ways are the two ways to sign in, by the address of each.
var ways = map[string]string{"through a provider": "/auth/login", "without a password": "/auth/no-password"} // #nosec G101 -- addresses

// A cookie like this goes to Souschef alone, over HTTPS, out of reach of a script and of what another website posts.
func TestTheCookieOfASignInOverHTTPS(t *testing.T) {
	client := browser(t, mock.NewProvider(provided, "secret"), map[string]string{"SOUSCHEF_DEV_LOGIN": "1"})
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	res, err := client.PostForm(here+"/auth/no-password", url.Values{})

	read(t, res, err)
	given := res.Cookies()
	if len(given) != 1 || given[0].Value == "" {
		t.Fatalf("the sign-in gives the cookies %v, want one", given)
	}
	c := given[0]
	test.Same(t, "its name, path, domain and age", []any{c.Name, c.Path, c.Domain, c.MaxAge}, []any{"__Host-souschef-session", "/", "", 12 * 60 * 60})
	test.Same(t, "that only HTTPS carries it, no script reads it, and who sends it", []any{c.Secure, c.HttpOnly, c.SameSite}, []any{true, true, http.SameSiteLaxMode})
}

// person is somebody who has signed in, with a browser of their own.
type person struct {
	t      *testing.T
	client *http.Client
	token  *http.Cookie
}

func signedIn(t *testing.T, way string) *person {
	t.Helper()
	p := &person{t: t, client: browser(t, mock.NewProvider(provided, "secret"), map[string]string{"SOUSCHEF_DEV_LOGIN": "1"})}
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
	e := newEntrance(t)
	token := e.enter("")

	out := e.visit("POST", "/auth/logout", "made-up")

	if out.Code != http.StatusSeeOther {
		t.Errorf("signing out gives %d, want %d", out.Code, http.StatusSeeOther)
	}
	e.assertGets("somebody else", token, http.StatusOK)
	test.Same(t, "how many sign-ins are remembered", len(e.memory.sessions), 1)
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
		e := newEntrance(t)
		// lasts is how long a screen stays open.
		lasts := func(token string) time.Duration {
			began := time.Now()
			e.visit("GET", stays, token)
			return time.Since(began)
		}

		if open := lasts(e.enter("")); open != life {
			t.Errorf("a screen stays open for %s, want the %s that a sign-in lasts", open, life)
		}

		token := e.enter("")
		time.AfterFunc(5*time.Hour, func() { e.leaves(token) })
		if open := lasts(token); open != 5*time.Hour {
			t.Errorf("a screen stays open for %s, want the 5 h until its person signs out", open)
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
}
