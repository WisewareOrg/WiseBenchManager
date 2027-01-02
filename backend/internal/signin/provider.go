package signin

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	// timeout is how long the provider may take for one answer, and startedLife how long a person may take there.
	timeout     = 8 * time.Second
	startedLife = 10 * time.Minute
)

// An error here says what failed in Souschef's own words. What the provider wrote is left out, as it can repeat a request with
// the client secret in it.
var (
	errNotInAGroup = errors.New("in none of the groups that may use Souschef")
	errNotFound    = errors.New("the provider cannot be read at OIDC_ISSUER, or calls itself something else")
	errNoTrade     = errors.New("the provider did not answer the trade of the code with a token")
	errBadToken    = errors.New("the provider's token is not valid for Souschef now, or its keys cannot be read")
	errNoInfo      = errors.New("the provider does not tell about the person")
	errBadGroups   = errors.New("the provider's groups are not a list of names")
)

// codes are the errors that a provider can answer with (RFC 6749, 4.1.2.1 and 5.2; OpenID Connect Core 1.0, 3.1.2.6).
var codes = []string{
	"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type", "invalid_scope",
	"access_denied", "unsupported_response_type", "server_error", "temporarily_unavailable",
	"interaction_required", "login_required", "account_selection_required", "consent_required", "invalid_request_uri",
	"invalid_request_object", "request_not_supported", "request_uri_not_supported", "registration_not_supported",
}

// errorCode is the error that a provider named, if it is one of the standards' and so no text of its own.
func errorCode(named string) string {
	if slices.Contains(codes, named) {
		return named
	}
	return "no error code of OAuth"
}

// watched carries requests to the provider, and logs why it cannot be reached or the HTTP status with which it refuses. Of the
// errors only those of the connection are told: others can quote the provider's answer.
type watched struct{ http.RoundTripper }

func (w watched) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := w.RoundTripper.RoundTrip(r)
	_, cut := errors.AsType[net.Error](err)
	_, distrusted := errors.AsType[*tls.CertificateVerificationError](err)
	due, _ := r.Context().Deadline()
	switch {
	case err == nil && res.StatusCode >= http.StatusBadRequest:
		log.Printf("the sign-in provider answered HTTP %d", res.StatusCode)
	case err != nil && !time.Now().Before(due): // what the error says then is left to chance
		log.Print("the sign-in provider did not answer in time")
	case cut || distrusted:
		log.Printf("the sign-in provider cannot be reached: %q", err.Error())
	}
	return res, err
}

// provider is the OpenID Connect provider that says who somebody is.
type provider struct {
	issuer string
	// groups are the ones let in; none for everybody the provider knows.
	groups []string
	client *http.Client

	mu     sync.Mutex
	config oauth2.Config
	// found is what the provider says of itself, read at the first sign-in: Souschef starts without the provider.
	found *oidc.Provider
}

func newProvider(issuer, id, secret, back string, groups []string, over http.RoundTripper) *provider {
	return &provider{
		issuer: issuer, groups: groups, client: &http.Client{Timeout: timeout, Transport: watched{over}},
		config: oauth2.Config{
			ClientID: id, ClientSecret: secret, RedirectURL: back, Scopes: []string{oidc.ScopeOpenID, "profile", "groups"},
		},
	}
}

func (p *provider) find() (*oidc.Provider, *oauth2.Config, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.found == nil {
		found, err := oidc.NewProvider(oidc.ClientContext(context.Background(), p.client), p.issuer)
		if err != nil {
			return nil, nil, errNotFound
		}
		p.found, p.config.Endpoint = found, found.Endpoint()
	}
	return p.found, &p.config, nil
}

// login sends the browser to the provider. What the answer is checked against waits in a cookie.
func (s *SignIn) login(w http.ResponseWriter, r *http.Request) {
	to := r.FormValue("to")
	_, config, err := s.provider.find()
	if err != nil {
		s.deny(w, failed, to, err)
		return
	}
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	started := url.Values{"state": {state}, "nonce": {nonce}, "verifier": {verifier}, "to": {to}}
	s.setCookie(w, "started", started.Encode(), startedLife)
	http.Redirect(w, r, config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusSeeOther)
}

// callback is where the provider sends the browser back to.
func (s *SignIn) callback(w http.ResponseWriter, r *http.Request) {
	started, err := url.ParseQuery(s.cookie(r, "started"))
	to := started.Get("to")
	if state := started.Get("state"); err != nil || state == "" || state != r.FormValue("state") {
		s.deny(w, tooLate, to, errors.New("it was not started in this browser, or too long ago"))
		return
	}
	s.setCookie(w, "started", "", -time.Second)
	if why := r.FormValue("error"); why != "" {
		s.deny(w, refused, to, fmt.Errorf("the provider answered with %s", errorCode(why)))
		return
	}
	who, err := s.provider.identify(r.Context(), r.FormValue("code"), started)
	if errors.Is(err, errNotInAGroup) {
		s.deny(w, notInAGroup, to, fmt.Errorf("%q is %w", who, err))
		return
	}
	if err != nil {
		s.deny(w, failed, to, err)
		return
	}
	s.admit(w, r, who, to)
}

func (s *SignIn) deny(w http.ResponseWriter, message, to string, why error) {
	log.Printf("a sign-in was refused: %q", why.Error()) // #nosec G706 -- quoted, so it stays one line
	s.show(w, http.StatusForbidden, message, to)
}

// claims are what the provider says of a person's groups. They are nil where it says nothing of them, or null.
type claims struct {
	Groups []string `json:"groups"`
	// Sources has the name of each claim that is to be had elsewhere, in whole or in part (OpenID Connect Core 1.0, 5.6.2).
	Sources map[string]any `json:"_claim_names"`
}

func (c claims) elsewhere() bool {
	_, there := c.Sources["groups"]
	return there
}

// identify turns the code that the browser brought into who it is, if that person may come in.
func (p *provider) identify(ctx context.Context, code string, started url.Values) (string, error) {
	found, config, err := p.find()
	if err != nil {
		return "", err
	}
	ctx = oidc.ClientContext(ctx, p.client)
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(started.Get("verifier")))
	if refusal, is := errors.AsType[*oauth2.RetrieveError](err); is {
		return "", fmt.Errorf("the provider refused to trade the code with %s", errorCode(refusal.ErrorCode))
	}
	if err != nil {
		return "", errNoTrade
	}
	signed, _ := token.Extra("id_token").(string)
	id, err := found.VerifierContext(ctx, &oidc.Config{ClientID: config.ClientID}).Verify(ctx, signed)
	if err != nil {
		return "", errBadToken
	}
	// Some providers name the groups only here and not in the token.
	info, err := found.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		return "", errNoInfo
	}
	if id.Nonce != started.Get("nonce") || info.Subject != id.Subject {
		return "", errors.New("the provider's answers do not belong to this sign-in")
	}
	var inToken, inInfo claims
	if err := errors.Join(id.Claims(&inToken), info.Claims(&inInfo)); err != nil {
		return "", errBadGroups
	}
	groups := inInfo.Groups
	if groups == nil {
		groups = inToken.Groups
	}
	if groups == nil || inToken.elsewhere() || inInfo.elsewhere() {
		return "", errors.New("the provider does not say which groups the person is in")
	}
	if len(p.groups) > 0 && !slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(p.groups, g) }) {
		return id.Subject, errNotInAGroup
	}
	return id.Subject, nil
}
