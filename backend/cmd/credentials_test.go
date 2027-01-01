package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

// text is what several goroutines write and a test then reads.
type text struct {
	mu  sync.Mutex
	all strings.Builder
}

func (x *text) Write(more []byte) (int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.all.Write(more)
}

func (x *text) String() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.all.String()
}

// how is a way in which a server of the outside fails.
type how string

const (
	silent  how = "gives no answer"
	refuses how = "refuses"
	repeats how = "answers with an error that repeats the request"
)

// signsIn is a provider that signs in whoever comes.
func signsIn(key *rsa.PrivateKey) http.Handler {
	var mu sync.Mutex
	var nonce string
	mux := http.NewServeMux()
	says := func(path string, body func(at string, r *http.Request) map[string]any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(body("http://"+r.Host, r)); err != nil {
				panic(err)
			}
		})
	}
	says("/.well-known/openid-configuration", func(at string, _ *http.Request) map[string]any {
		return map[string]any{
			"issuer": at, "authorization_endpoint": at + "/authorize", "token_endpoint": at + "/token", "jwks_uri": at + "/keys",
			"userinfo_endpoint": at + "/userinfo",
		}
	})
	mux.Handle("/keys", &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k", Algorithm: "RS256"}}})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		back := r.FormValue("redirect_uri")
		mu.Lock()
		nonce = r.FormValue("nonce")
		mu.Unlock()
		http.Redirect(w, r, back+"?"+url.Values{"state": {r.FormValue("state")}, "code": {"code"}}.Encode(), http.StatusSeeOther) //nolint:gosec // a mock provider
	})
	says("/token", func(at string, r *http.Request) map[string]any {
		client, _, _ := r.BasicAuth()
		mu.Lock()
		defer mu.Unlock()
		claims, err := json.Marshal(map[string]any{
			"iss": at, "aud": client, "sub": "dee", "nonce": nonce, "exp": time.Now().Add(time.Minute).Unix(),
		})
		if err != nil {
			panic(err)
		}
		return map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": oidctest.SignIDToken(key, "k", "RS256", string(claims))}
	})
	says("/userinfo", func(string, *http.Request) map[string]any {
		return map[string]any{"sub": "dee", "groups": []string{"bench"}}
	})
	return mux
}

// guarded is a house whose servers each ask for a credential of its own, and that keeps all that Souschef says.
type guarded struct {
	*house
	// upstreams and souschef carry a request to the servers of the outside, and to Souschef.
	upstreams, souschef http.RoundTripper
	// credentials are those that the servers take, by the server.
	credentials map[string]string
	// failing is the path on a server of the outside below which everything fails, and failed how often it has.
	mu      sync.Mutex
	failing string
	how     how
	failed  int
	// answers are all that the browser was sent, each with its headers, and log all that was logged.
	answers []*text
	log     *text
	// signIns are the sign-ins that were given.
	signIns []string
}

// Only on the machine itself may the provider and Souschef be reached without HTTPS.
const (
	provider = "localhost"
	front    = "localhost:18090"
)

// carried is a RoundTripper that is a function.
type carried func(r *http.Request) (*http.Response, error)

func (c carried) RoundTrip(r *http.Request) (*http.Response, error) { return c(r) }

// to sends a request to a host of the network in the memory, which knows none but those under example.com. Whoever answers
// sees the host that was asked.
func to(r *http.Request, host string) *http.Request {
	r = r.Clone(r.Context())
	r.Host, r.URL.Host = r.URL.Host, host
	return r
}

func newGuarded(t *testing.T, upstreams *mock.Mock) *guarded {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &guarded{house: newHouse(t, upstreams), log: &text{}, credentials: map[string]string{}}
	for _, server := range []string{"jenkins", "address-of-jenkins", "bakery", "provider", "database"} {
		g.credentials[server] = server + "-" + rand.Text()
	}
	log.SetOutput(g.log)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	signIn := signsIn(key)
	up := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.fails(w, r) {
			return
		}
		_, password, _ := r.BasicAuth()
		switch {
		case r.Host == provider && r.URL.Path == "/token" && password != g.credentials["provider"],
			strings.HasPrefix(r.URL.Path, "/jenkins/") && password != g.credentials["jenkins"],
			strings.HasPrefix(r.URL.Path, "/bakery/") && password != g.credentials["bakery"]:
			w.WriteHeader(http.StatusUnauthorized)
		case r.Host == provider:
			signIn.ServeHTTP(w, r)
		default:
			// The mock knows one user and password of Jenkins.
			r.SetBasicAuth("reader", "secret")
			upstreams.ServeHTTP(w, r)
		}
	}))
	// Souschef stops before the servers that it asks.
	t.Cleanup(func() { g.stop() })
	g.upstreams = up.Client().Transport
	g.over = carried(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == provider {
			r = to(r, "id.example.com")
		}
		return g.upstreams.RoundTrip(r)
	})
	database, err := url.Parse(g.database)
	if err != nil {
		t.Fatal(err)
	}
	database.User = url.UserPassword(database.User.Username(), g.credentials["database"])
	in := func(server string) string {
		return "http://" + url.UserPassword("reader", g.credentials[server]).String() + "@upstream.example.com"
	}
	for setting, value := range map[string]string{
		"JENKINS_URL": in("address-of-jenkins") + "/jenkins", "JENKINS_PASSWORD": g.credentials["jenkins"],
		"BAKERY_URL": in("bakery") + "/bakery", "DB_URL": database.String(), "SOUSCHEF_PUBLIC_URL": "http://" + front,
		"OIDC_ISSUER": "http://" + provider, "OIDC_CLIENT_ID": "souschef", "OIDC_CLIENT_SECRET": g.credentials["provider"],
	} {
		g.env[setting] = value
	}
	return g
}

// fails answers a request of Souschef that is to fail. What the browser asks the provider is none of those.
func (g *guarded) fails(w http.ResponseWriter, r *http.Request) bool {
	g.mu.Lock()
	failing, as := g.failing, g.how
	if failing == "" || !strings.HasPrefix(r.Host+r.URL.Path, failing) {
		g.mu.Unlock()
		return false
	}
	g.failed++
	g.mu.Unlock()
	said, err := httputil.DumpRequest(r, true)
	if err != nil {
		panic(err)
	}
	switch as {
	case silent:
		<-r.Context().Done()
	case refuses:
		w.WriteHeader(http.StatusForbidden)
	case repeats:
		w.WriteHeader(http.StatusInternalServerError)
		w.Write(said) //nolint:errcheck,gosec // Souschef may have gone
	}
	return true
}

// RoundTrip carries what the browser asks, and keeps what Souschef answers.
func (g *guarded) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == provider {
		return g.over.RoundTrip(r)
	}
	res, err := g.souschef.RoundTrip(to(r, "souschef.example.com"))
	if err != nil {
		return nil, err
	}
	answer := &text{}
	if _, err := fmt.Fprintln(answer, r.Method, r.URL.Path, res.StatusCode, res.Header); err != nil {
		return nil, err
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.TeeReader(res.Body, answer), res.Body}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answers = append(g.answers, answer)
	for _, c := range res.Cookies() {
		if strings.HasSuffix(c.Name, "-session") && c.Value != "" {
			g.signIns = append(g.signIns, c.Value)
		}
	}
	return res, nil
}

// inGuarded runs a test in a bubble, with a guarded house that has been used once and has stopped again. It gives all the
// addresses that there are.
func inGuarded(t *testing.T, tell func(g *guarded, addresses []string)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		g := newGuarded(t, mock.Empty())
		g.still = synctest.Wait
		tell(g, g.stocks())
	})
}

func (g *guarded) stocks() []string {
	g.t.Helper()
	g.stock()
	g.enter()
	g.wait()
	return g.everything(runAt("pear", "1"))
}

// enter starts Souschef and signs the browser in.
func (g *guarded) enter() {
	g.t.Helper()
	g.open()
	g.souschef, g.at, g.browser.Transport = g.browser.Transport, "http://"+front, g
	g.signIn()
}

// asksForAll asks for everything that there is, watches a screen, and signs in in both ways. Whatever comes of it is kept.
func (g *guarded) asksForAll(addresses []string) {
	g.t.Helper()
	cookies := g.cookies()
	s := g.watch("status", "now", "run:apple/1", "run:pear/1")
	var asked sync.WaitGroup
	for _, address := range addresses {
		asked.Go(func() {
			if res, err := g.browser.Get(g.at + address); err == nil {
				io.Copy(io.Discard, res.Body) //nolint:errcheck,gosec // it may break off
				res.Body.Close()              //nolint:errcheck,gosec // it was only read
			}
		})
	}
	g.wait()
	asked.Wait()
	s.leave()
	for _, way := range []string{"/auth/login", "/auth/no-password"} {
		g.newJar()
		g.post(way)
	}
	g.as(cookies)
}

// assertNothingTold fails the test where a credential stands in an answer or in the log, other than a sign-in in the answer
// that gives it.
func (g *guarded) assertNothingTold() {
	g.t.Helper()
	logged := g.log.String()
	g.mu.Lock()
	defer g.mu.Unlock()
	for server, credential := range g.credentials {
		for _, form := range []string{credential, basic("reader", credential), basic("souschef", credential)} {
			if strings.Contains(logged, form) {
				g.t.Errorf("the log tells the credential of %s:\n%s", server, lineWith(logged, form))
			}
			for _, answer := range g.answers {
				if said := answer.String(); strings.Contains(said, form) {
					g.t.Errorf("an answer tells the credential of %s:\n%s", server, lineWith(said, form))
				}
			}
		}
	}
	for _, signIn := range g.signIns {
		if strings.Contains(logged, signIn) {
			g.t.Errorf("the log tells a sign-in:\n%s", lineWith(logged, signIn))
		}
		told := slices.DeleteFunc(slices.Clone(g.answers), func(a *text) bool { return !strings.Contains(a.String(), signIn) })
		if len(told) != 1 {
			g.t.Errorf("%d answers hold one sign-in, want the one that gives it", len(told))
		}
	}
	if len(g.signIns) == 0 {
		g.t.Error("nobody was signed in")
	}
}

// basic is how a request carries a user and a password.
func basic(user, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
}

func lineWith(all, part string) string {
	for line := range strings.Lines(all) {
		if strings.Contains(line, part) {
			return line
		}
	}
	return ""
}

func TestNoCredentialIsToldWhileAServerFails(t *testing.T) {
	for name, at := range map[string]string{
		"none": "", "Jenkins": "upstream.example.com/jenkins", "bakery": "upstream.example.com/bakery",
		"the provider when it is found":      provider + "/.well-known/",
		"the provider when a code is traded": provider + "/token",
		"the provider when it signs":         provider + "/keys",
		"the provider when it tells groups":  provider + "/userinfo",
	} {
		for _, how := range []how{silent, refuses, repeats} {
			t.Run(name+" "+string(how), func(t *testing.T) {
				inGuarded(t, func(g *guarded, addresses []string) {
					g.mu.Lock()
					g.failing, g.how = at, how
					g.mu.Unlock()

					g.asksForAll(addresses)

					if at != "" && g.failed == 0 {
						t.Fatal("nothing has failed")
					}
					g.assertNothingTold()
				})
			})
		}
	}
}

func TestNoCredentialIsToldWhileTheStorageFails(t *testing.T) {
	for name, trouble := range map[string]func(g *guarded) (back func()){
		"it is gone":                func(g *guarded) func() { return test.Gone(g.t, g.database) },
		"it refuses":                func(g *guarded) func() { return test.Refused(g.t, g.database) },
		"its errors name a run":     func(g *guarded) func() { return test.Lack(g.t, g.database, "run") },
		"its errors name a sign-in": func(g *guarded) func() { return test.Lack(g.t, g.database, "sessions") },
	} {
		t.Run(name, func(t *testing.T) {
			inGuarded(t, func(g *guarded, addresses []string) {
				back := trouble(g)
				defer back()

				g.asksForAll(addresses)

				g.assertNothingTold()
			})
		})
	}
}

// The mock clock stands still while the database is asked something, so this takes real time.
func TestNoCredentialIsToldWhileTheStorageHangs(t *testing.T) {
	const job = "group/orchard"
	g := newGuarded(t, mock.New(time.Now()))
	g.enter()
	g.soon("a run is in the history", func() bool { return g.status(fileAt(job, "1", image)) == http.StatusOK })
	addresses := append(slices.Collect(maps.Keys(g.past())), logAt(job, "1"), fileAt(job, "1", image))
	back := test.Locked(t, g.database)
	defer back()

	g.asksForAll(addresses)

	g.assertNothingTold()
}

func TestNoCredentialIsToldAtAStartThatCannotWork(t *testing.T) {
	wrong := "wrong-" + rand.Text()
	as := url.UserPassword("reader", wrong).String()
	// starts says whether Souschef starts all the same.
	for name, c := range map[string]struct {
		settings map[string]string
		starts   bool
	}{
		"a wrong password for Jenkins": {map[string]string{"JENKINS_PASSWORD": wrong}, true},
		"a wrong password for bakery": {map[string]string{
			"BAKERY_URL": "http://" + as + "@upstream.example.com/bakery",
		}, true},
		"a wrong secret for the provider":     {map[string]string{"OIDC_CLIENT_SECRET": wrong}, true},
		"somebody the database does not know": {map[string]string{"DB_URL": "{database as}"}, false},
		"no address of Jenkins": {map[string]string{
			"JENKINS_URL": "http://" + as + "@upstream.example.com:port/",
		}, false},
		"no address of Jenkins, but one for people": {map[string]string{
			"JENKINS_URL":        "http://" + as + "@upstream.example.com:port/",
			"JENKINS_PUBLIC_URL": "https://ci.example",
		}, true},
		"another kind of address of Jenkins": {map[string]string{
			"JENKINS_URL": "ftp://" + as + "@upstream.example.com/",
		}, false},
		"no address of bakery": {map[string]string{
			"BAKERY_URL": "http://" + as + "@upstream.example.com:port/",
		}, false},
		"no address of bakery, but one for people": {map[string]string{
			"BAKERY_URL":        "http://" + as + "@upstream.example.com:port/",
			"BAKERY_PUBLIC_URL": "https://bakery.example",
		}, true},
		"no way to Jenkins for people": {map[string]string{
			"JENKINS_PUBLIC_URL": "http://" + as + "@ci.example:port/",
		}, false},
		"no way to bakery for people": {map[string]string{
			"BAKERY_PUBLIC_URL": "http://" + as + "@bakery.example:port/",
		}, false},
		"no address of the provider": {map[string]string{
			"OIDC_ISSUER": "https://" + as + "@id.example.com:port/",
		}, false},
		"an open way to the provider": {map[string]string{"OIDC_ISSUER": "http://" + as + "@id.example.com/"}, false},
		"no address of Souschef": {map[string]string{
			"SOUSCHEF_PUBLIC_URL": "https://" + as + "@souschef.example.com:port/",
		}, false},
		"an address inside Souschef": {map[string]string{
			"SOUSCHEF_PUBLIC_URL": "https://" + as + "@souschef.example.com/inside",
		}, false},
		"no address of the database": {map[string]string{
			"DB_URL": "postgres://" + as + "@127.0.0.1:port/souschef",
		}, false},
		"no database at the address": {map[string]string{
			"DB_URL": "postgres://" + as + "@127.0.0.1:1/souschef",
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			inGuarded(t, func(g *guarded, addresses []string) {
				g.stop()
				database, err := url.Parse(g.database)
				if err != nil {
					t.Fatal(err)
				}
				database.User = url.UserPassword("nobody", wrong)
				g.credentials["the wrong start"] = wrong
				for setting, value := range c.settings {
					g.env[setting] = strings.ReplaceAll(value, "{database as}", database.String())
				}

				_, stop, err := assemble(context.Background(), func(name string) string { return g.env[name] }, t.TempDir(), g.over)

				if (err == nil) != c.starts {
					t.Fatalf("Souschef starts with %v, want that it does: %t", err, c.starts)
				}
				if err != nil {
					log.Print(err) // as the program does with it
				} else {
					stop()
					g.enter()
					g.asksForAll(addresses)
				}
				g.assertNothingTold()
			})
		})
	}
}
