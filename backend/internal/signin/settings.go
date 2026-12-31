package signin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
)

// New reads the settings. Without a way to sign in there is nothing to serve, so that is an error. The
// provider is reached over the transport given.
func New(env func(string) string, over http.RoundTripper) (*SignIn, error) {
	s := &SignIn{sessions: map[string]*session{}, noPassword: env("SOUSCHEF_DEV_LOGIN") == "1"}
	if set := env("SOUSCHEF_DEV_LOGIN"); set != "" && set != "0" && set != "1" {
		return nil, errors.New("SOUSCHEF_DEV_LOGIN is neither 0 nor 1")
	}
	at := env("SOUSCHEF_PUBLIC_URL")
	if at != "" {
		u, err := safe("SOUSCHEF_PUBLIC_URL", at)
		if err != nil {
			return nil, err
		}
		s.secure = u.Scheme == "https"
		if strings.TrimSuffix(u.String(), "/") != u.Scheme+"://"+u.Host {
			return nil, errors.New("SOUSCHEF_PUBLIC_URL must end after the name of the host")
		}
	}
	if slices.ContainsFunc([]string{
		"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_CLIENT_SECRET_FILE", "OIDC_ALLOWED_GROUPS",
	}, func(name string) bool { return env(name) != "" }) {
		var err error
		s.provider, err = providerOf(env, at, over)
		return s, err
	}
	if !s.noPassword {
		return nil, errors.New("there is no way to sign in: set OIDC_ISSUER, or SOUSCHEF_DEV_LOGIN=1 for the no-password account")
	}
	return s, nil
}

// providerOf is the provider that the settings name; at is Souschef's own address.
func providerOf(env func(string) string, at string, over http.RoundTripper) (*provider, error) {
	secret := env("OIDC_CLIENT_SECRET")
	if file := env("OIDC_CLIENT_SECRET_FILE"); file != "" {
		if secret != "" {
			return nil, errors.New("OIDC_CLIENT_SECRET and OIDC_CLIENT_SECRET_FILE are both set")
		}
		text, err := os.ReadFile(file) // #nosec G304 -- the server's own setting names it
		if err != nil {
			return nil, fmt.Errorf("OIDC_CLIENT_SECRET_FILE: %w", err)
		}
		secret = strings.TrimSpace(string(text))
	}
	for _, needed := range [][2]string{
		{"OIDC_ISSUER", env("OIDC_ISSUER")}, {"OIDC_CLIENT_ID", env("OIDC_CLIENT_ID")}, {"OIDC_CLIENT_SECRET", secret},
		{"SOUSCHEF_PUBLIC_URL", at},
	} {
		if needed[1] == "" {
			return nil, errors.New(needed[0] + " is not set")
		}
	}
	if _, err := safe("OIDC_ISSUER", env("OIDC_ISSUER")); err != nil {
		return nil, err
	}
	groups := []string{}
	for name := range strings.SplitSeq(env("OIDC_ALLOWED_GROUPS"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			groups = append(groups, name)
		}
	}
	if env("OIDC_ALLOWED_GROUPS") != "" && len(groups) == 0 {
		return nil, errors.New("OIDC_ALLOWED_GROUPS names no group")
	}
	return newProvider(env("OIDC_ISSUER"), env("OIDC_CLIENT_ID"), secret, strings.TrimRight(at, "/")+"/auth/callback", groups, over), nil
}

// safe refuses an address over which a session or a token would cross the network readable.
func safe(name, at string) (*url.URL, error) {
	u, err := url.Parse(at)
	if err != nil || u.Host == "" {
		return nil, errors.New(name + " is not an address")
	}
	if u.Scheme != "https" && !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname()) {
		return nil, errors.New(name + " must begin with https://")
	}
	return u, nil
}
