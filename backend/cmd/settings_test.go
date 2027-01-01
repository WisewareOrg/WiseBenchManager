package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

// firstCopy is a copy of the settings that an operator keeps. What stands in braces is the test's own.
const firstCopy = `# Souschef
SOUSCHEF_LISTEN={listen}
SOUSCHEF_PUBLIC_URL={souschef}
SOUSCHEF_DEV_LOGIN=1
DB_URL={database}
POSTGRES_USER=cook
POSTGRES_PASSWORD=pepper
POSTGRES_DB=larder
JENKINS_URL={upstreams}/jenkins
JENKINS_USER=ann
JENKINS_PASSWORD=thyme
JENKINS_PUBLIC_URL=https://ci.example.com
OIDC_ISSUER={provider}
OIDC_CLIENT_ID=souschef-one
OIDC_CLIENT_SECRET_FILE={secret}
OIDC_ALLOWED_GROUPS=bench
BAKERY_URL={upstreams}/bakery
BAKERY_ORG=org
BAKERY_PUBLIC_URL=https://bakery.example.com
BAKERY_PROJECTS=orchard
`

// secondCopy was made later: most settings have another value, two are left out again and so are at their default, and one
// is of a version before this one.
const secondCopy = `SOUSCHEF_LISTEN={listen}
SOUSCHEF_PUBLIC_URL={souschef}
SOUSCHEF_RECORDS_DIR=/records
DB_URL={database}
POSTGRES_USER=baker
POSTGRES_PASSWORD=salt
POSTGRES_DB=cellar
JENKINS_URL={upstreams}/jenkins
JENKINS_USER=bob
JENKINS_PASSWORD=sage
OIDC_ISSUER={provider}
OIDC_CLIENT_ID=souschef-two
OIDC_CLIENT_SECRET=cumin
OIDC_ALLOWED_GROUPS=rig,kitchen
BAKERY_URL={upstreams}/bakery
BAKERY_ORG=org
BAKERY_PUBLIC_URL=https://pantry.example.com
BAKERY_PROJECTS=meadow
`

// settingsIn are the settings that a file of them has, with their values.
func settingsIn(text string) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(text) {
		if name, value, is := strings.Cut(strings.TrimSpace(line), "="); is {
			out[name] = value
		}
	}
	return out
}

// outside is what Souschef reaches by its settings, and notes as whom it is asked.
type outside struct {
	mu sync.Mutex
	// jenkins and provider are the user and password that each was asked with last.
	jenkins, provider string
	// group is the one that whoever signs in is in, and back where the provider sent them last.
	group, back, nonce string
}

// signsInOneOf makes the next one who signs in somebody in a group.
func (o *outside) signsInOneOf(group string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.group = group
}

func (o *outside) noted(of *string, r *http.Request) (user string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	user, password, _ := r.BasicAuth()
	*of = user + ":" + password
	return user
}

// upstreams passes what is asked of Jenkins and bakery on to the mock, whoever asks.
func (o *outside) upstreams(to *mock.Mock) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/jenkins/") {
			o.noted(&o.jenkins, r)
			r.SetBasicAuth("reader", "secret")
		}
		to.ServeHTTP(w, r)
	})
}

// signsIn is a provider that signs in whoever comes.
func (o *outside) signsIn(key *rsa.PrivateKey) http.Handler {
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
		o.mu.Lock()
		o.back, o.nonce = back, r.FormValue("nonce")
		o.mu.Unlock()
		http.Redirect(w, r, back+"?"+url.Values{"state": {r.FormValue("state")}, "code": {"code"}}.Encode(), http.StatusSeeOther) //nolint:gosec // a mock provider
	})
	says("/token", func(at string, r *http.Request) map[string]any {
		client := o.noted(&o.provider, r)
		o.mu.Lock()
		defer o.mu.Unlock()
		claims, err := json.Marshal(map[string]any{
			"iss": at, "aud": client, "sub": "dee", "nonce": o.nonce, "exp": time.Now().Add(time.Minute).Unix(),
		})
		if err != nil {
			panic(err)
		}
		return map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": oidctest.SignIDToken(key, "k", "RS256", string(claims))}
	})
	says("/userinfo", func(string, *http.Request) map[string]any {
		o.mu.Lock()
		defer o.mu.Unlock()
		return map[string]any{"sub": "dee", "groups": []string{o.group}}
	})
	return mux
}

// letsIn are those of some groups whose people Souschef lets in.
func (h *house) letsIn(from *outside, groups ...string) []string {
	h.t.Helper()
	var in []string
	for _, group := range groups {
		from.signsInOneOf(group)
		h.newJar()
		if status, _ := h.post("/auth/login"); status == http.StatusOK {
			in = append(in, group)
		}
	}
	return in
}

func TestSouschefIsSetUpFromTheKeptCopy(t *testing.T) {
	example, err := os.ReadFile("../../deploy/example.env")
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	asked, set := map[string]bool{}, map[string]bool{}
	for name, c := range map[string]struct {
		copy string
		// want is what Souschef does by each setting. Where it says nothing of Jenkins' public address, that is {upstreams}.
		want map[string]any
	}{
		"the first copy": {firstCopy, map[string]any{
			"Jenkins is asked as": "ann:thyme", "the provider is asked as": "souschef-one:paprika",
			"the way to Jenkins": "https://ci.example.com", "the way to bakery": "https://bakery.example.com",
			"build caches": []string{"orchard sstate"}, "groups let in": []string{"bench"}, "the no-password account": http.StatusOK,
		}},
		"a later copy, for a newer version": {secondCopy, map[string]any{
			"Jenkins is asked as": "bob:sage", "the provider is asked as": "souschef-two:cumin",
			"the way to Jenkins": "{upstreams}/jenkins", "the way to bakery": "https://pantry.example.com",
			"build caches": []string{"meadow sstate"}, "groups let in": []string{"rig", "kitchen"}, "the no-password account": http.StatusUnauthorized,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			o, upstreams := &outside{}, mock.Empty()
			upstreams.Cache("orchard", "sstate").Put("first", 100)
			upstreams.Cache("meadow", "sstate").Put("second", 200)
			upstreams.Past("apple", orchard, time.Now().Add(-time.Hour)).End("SUCCESS")
			up, provider := httptest.NewServer(o.upstreams(upstreams)), httptest.NewServer(o.signsIn(key))
			t.Cleanup(up.Close)
			t.Cleanup(provider.Close)
			secret, listen, database := filepath.Join(t.TempDir(), "secret"), freePort(t), test.Database(t)
			if err := os.WriteFile(secret, []byte("paprika\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			_, port, err := net.SplitHostPort(listen)
			if err != nil {
				t.Fatal(err)
			}
			h := &house{t: t, at: "http://localhost:" + port, browser: &http.Client{}}
			own := strings.NewReplacer("{listen}", listen, "{souschef}", h.at, "{database}", database, "{upstreams}", up.URL,
				"{provider}", provider.URL, "{secret}", secret)
			kept := settingsIn(own.Replace(c.copy))
			for setting := range kept {
				set[setting] = true
			}
			ctx, stop := context.WithCancel(t.Context())
			done := make(chan error)
			pages := t.TempDir()
			if err := os.WriteFile(filepath.Join(pages, "index.html"), []byte("the pages"), 0o600); err != nil {
				t.Fatal(err)
			}

			go func() {
				done <- serve(ctx, func(name string) string {
					asked[name] = true
					return kept[name]
				}, pages)
			}()
			t.Cleanup(func() {
				stop()
				if err := <-done; err != nil {
					t.Error(err)
				}
			})
			waitUntilItAnswers(t, "http://"+listen)

			got := map[string]any{}
			h.newJar()
			got["the no-password account"], _ = h.post("/auth/no-password")
			in := h.letsIn(o, "bench", "rig", "kitchen")
			got["groups let in"] = in
			if len(in) == 0 {
				t.Fatal("nobody is let in")
			}
			o.signsInOneOf(in[0])
			h.newJar()
			h.post("/auth/login")
			s := h.watch("status", "now")
			h.soon("the run is in the database that the copy names", func() bool { return len(test.Rows(t, database, "run")) == 1 })
			h.soon("the build caches are read", func() bool { return strings.Contains(s.raw("now"), `"sstate"`) })
			got["build caches"] = slices.Sorted(maps.Keys(test.Space(shown[boundary.Now](s, "now").Caches)))
			links := shown[boundary.Status](s, "status").Links
			got["the way to Jenkins"], got["the way to bakery"] = links.Jenkins, test.OrDash(links.Bakery)
			o.mu.Lock()
			got["Jenkins is asked as"], got["the provider is asked as"] = o.jenkins, o.provider
			same(t, "where the provider sends people back", o.back, h.at+"/auth/callback")
			o.mu.Unlock()

			c.want["the way to Jenkins"] = own.Replace(c.want["the way to Jenkins"].(string))
			for what, want := range c.want {
				same(t, what, got[what], want)
			}
		})
	}

	var needed []string
	for _, line := range regexp.MustCompile(`(?m)^(?:# )?([A-Z][A-Z_]*)=`).FindAllSubmatch(example, -1) {
		setting := string(line[1])
		if !set[setting] {
			t.Errorf("neither copy has %s", setting)
		}
		// Only the container of the database reads these.
		if !strings.HasPrefix(setting, "POSTGRES_") {
			needed = append(needed, setting)
		}
	}
	slices.Sort(needed)
	same(t, "the settings that Souschef asks for, by the example", slices.Sorted(maps.Keys(asked)), needed)
}
