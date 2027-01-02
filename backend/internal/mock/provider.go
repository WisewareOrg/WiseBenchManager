package mock

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"golang.org/x/oauth2"
)

// Provider is a sign-in provider that signs in whoever comes, as the claims say.
type Provider struct {
	// At is where the browser and Souschef find it, and Secret what Souschef has to show to it.
	At, Secret string
	// Who is the account that signs in; the claims of the Token and of the user Info can say otherwise.
	Who         string
	Token, Info object
	// Broken is the path that answers with an error, and Hangs the one that never answers.
	Broken, Hangs string
	// Refuses says that the provider sends the person back without signing them in.
	Refuses bool
	// Forged says that the token is signed with a key that the provider does not publish.
	Forged bool

	nonce, challenge string
}

// The keys take long to make, so there are two for all providers.
var shownKey, otherKey = sync.OnceValue(newKey), sync.OnceValue(newKey)

func newKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(err)
	return key
}

// registered are the addresses that a browser is sent back to, as a provider sends nobody anywhere else.
var registered = map[string]string{
	"https://souschef.example.com/auth/callback": "https://souschef.example.com/auth/callback",
	"http://localhost:18090/auth/callback":       "http://localhost:18090/auth/callback",
}

// NewProvider is a provider that signs in ann, who is in the group bench.
func NewProvider(at, secret string) *Provider {
	return &Provider{At: at, Secret: secret, Who: "ann", Token: object{}, Info: object{"groups": []string{"bench"}}}
}

// ServeHTTP answers the browser and Souschef.
func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := object{}
	switch r.URL.Path {
	case p.Broken:
		w.WriteHeader(http.StatusInternalServerError)
		return
	case p.Hangs:
		// Only once all of a request is read does its server see that whoever asked has gone.
		_, err := io.Copy(io.Discard, r.Body)
		must(err)
		<-r.Context().Done()
		return
	case "/.well-known/openid-configuration":
		body = object{
			"issuer": p.At, "authorization_endpoint": p.At + "/authorize", "token_endpoint": p.At + "/token",
			"jwks_uri": p.At + "/keys", "userinfo_endpoint": p.At + "/userinfo",
		}
	case "/keys":
		(&oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: shownKey().Public(), KeyID: "k", Algorithm: "RS256"}}}).ServeHTTP(w, r)
		return
	case "/authorize":
		q := r.URL.Query()
		p.nonce, p.challenge = q.Get("nonce"), q.Get("code_challenge")
		back := url.Values{"state": {q.Get("state")}, "code": {"code"}}
		if p.Refuses {
			back = url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}
		}
		http.Redirect(w, r, registered[q.Get("redirect_uri")]+"?"+back.Encode(), http.StatusSeeOther)
		return
	case "/token":
		client, secret, _ := r.BasicAuth()
		if secret != p.Secret || r.FormValue("code") != "code" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != p.challenge {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body = object{"access_token": "a", "token_type": "Bearer", "id_token": p.signed(client)}
	case "/userinfo":
		body["sub"] = p.Who
		maps.Copy(body, p.Info)
	}
	w.Header().Set("Content-Type", "application/json")
	must(json.NewEncoder(w).Encode(body))
}

// signed is the token that says to a client who signs in.
func (p *Provider) signed(client string) string {
	claims := object{"iss": p.At, "aud": client, "sub": p.Who, "nonce": p.nonce, "exp": time.Now().Add(time.Minute).Unix()}
	maps.Copy(claims, p.Token)
	text, err := json.Marshal(claims)
	must(err)
	key := shownKey()
	if p.Forged {
		key = otherKey()
	}
	return oidctest.SignIDToken(key, "k", "RS256", string(text))
}
