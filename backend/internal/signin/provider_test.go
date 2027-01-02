package signin

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// repeated is what a request carries of the user and the password in an address.
func repeated(r *http.Request) string { return r.Header.Get("Authorization") }

// dialling is a way to a provider whose connections begin like this.
func dialling(dial func() (net.Conn, error)) *http.Transport {
	return &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return dial() }}
}

// answering is a way to a provider that answers like this. What its server logs of itself is not Souschef's log.
func answering(t *testing.T, answer http.HandlerFunc) *http.Transport {
	t.Helper()
	server := httptest.NewTestServer(t, answer)
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	over, is := server.Client().Transport.(*http.Transport)
	if !is {
		t.Fatal("the server has another kind of transport")
	}
	return over
}

func TestTheLogSaysWhyTheProviderCannotBeReached(t *testing.T) {
	const cannot = `the sign-in provider cannot be reached: "`
	as := url.UserPassword("reader", "hidden").String()
	for name, c := range map[string]struct {
		over func(t *testing.T) *http.Transport
		// says are in the one line before the refusal; without any there is no such line.
		says []string
	}{
		"its name is not found": {func(*testing.T) *http.Transport {
			return dialling(func() (net.Conn, error) {
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "id.example.com", IsNotFound: true}}
			})
		}, []string{cannot, "no such host"}},
		"it refuses the connection": {func(*testing.T) *http.Transport {
			return dialling(func() (net.Conn, error) { return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED} })
		}, []string{cannot, "connection refused"}},
		"its certificate is not trusted": {func(t *testing.T) *http.Transport {
			over := answering(t, func(http.ResponseWriter, *http.Request) {})
			over.TLSClientConfig = &tls.Config{ServerName: "id.example.com", RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS13}
			return over
		}, []string{cannot, "certificate signed by unknown authority"}},
		"it never answers": {func(t *testing.T) *http.Transport {
			return answering(t, func(_ http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
				panic(http.ErrAbortHandler) // returning would answer
			})
		}, []string{"the sign-in provider did not answer in time"}},
		"it answers with an error that repeats the request": {func(t *testing.T) *http.Transport {
			return answering(t, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, repeated(r), http.StatusInternalServerError)
			})
		}, []string{"the sign-in provider answered HTTP 500"}},
		"it repeats the request in an answer that is not HTTP": {func(t *testing.T) *http.Transport {
			return dialling(func() (net.Conn, error) {
				ours, its := net.Pipe()
				go func() {
					r, err := http.ReadRequest(bufio.NewReader(its))
					if err != nil {
						t.Error(err)
						return
					}
					if _, err := io.WriteString(its, repeated(r)+"\r\n\r\n"); err != nil {
						t.Error(err)
					}
					if err := its.Close(); err != nil {
						t.Error(err)
					}
				}()
				return ours, nil
			})
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out := test.Logged(t)
				s, err := New(settings(map[string]string{
					"OIDC_ISSUER": "https://" + as + "@id.example.com", "OIDC_CLIENT_ID": "souschef", "OIDC_CLIENT_SECRET": "secret",
					"SOUSCHEF_PUBLIC_URL": here,
				}), c.over(t))
				if err != nil {
					t.Fatal(err)
				}

				s.login(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/login", nil))

				before, refusal, _ := strings.Cut(out.String(), "a sign-in was refused: ")
				if !strings.Contains(refusal, errNotFound.Error()) {
					t.Errorf("the sign-in was not refused for the provider: %s", out)
				}
				if lines := strings.Count(before, "\n"); (lines == 1) != (c.says != nil) || lines > 1 {
					t.Errorf("%d lines say why, want one only where there is something to say: %s", lines, out)
				}
				for _, text := range c.says {
					if !strings.Contains(before, text) {
						t.Errorf("the log does not say %q: %s", text, out)
					}
				}
				for _, credential := range []string{"reader", "hidden", "cmVhZGVyOmhpZGRlbg"} {
					if strings.Contains(out.String(), credential) {
						t.Errorf("the log tells %q: %s", credential, out)
					}
				}
			})
		})
	}
}
