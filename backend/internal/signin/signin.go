// Package signin lets in whom the settings allow, and keeps everything else closed.
package signin

import (
	"context"
	"crypto/rand"
	_ "embed" // the page
	"html/template"
	"log"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// life is the longest a session lasts, and idle how long it lasts unused; an open page uses it.
	life = 12 * time.Hour
	idle = 2 * time.Hour
)

// What the sign-in page says when somebody was not let in.
const (
	tooLate     = "That sign-in took too long or was started in another tab. Try again."
	refused     = "The sign-in was cancelled, or the provider refused it."
	failed      = "The sign-in provider did not answer as expected. Try again, or look in Souschef's log."
	notInAGroup = "You signed in, but you are not in a group that may use Souschef."
)

//go:embed page.html
var source string

var page = template.Must(template.New("").Parse(source))

// vault keeps the sign-ins, each under the hash of its token.
type vault interface {
	KeepSession(ctx context.Context, token []byte, until, used time.Time) error
	// Session gives store.ErrUnknown for a sign-in that is not stored.
	Session(ctx context.Context, token []byte) (until, used time.Time, err error)
	UseSession(ctx context.Context, token []byte, used time.Time) error
	EndSessions(ctx context.Context, tokens [][]byte) error
	EndOldSessions(ctx context.Context, until, used time.Time, but [][]byte) error
}

type session struct {
	until, used time.Time
	// open are the requests being answered, each with what ends it.
	open map[*http.Request]context.CancelFunc
}

// SignIn holds who is signed in. A restart signs everyone out.
type SignIn struct {
	provider   *provider // nil when there is none
	noPassword bool
	secure     bool
	past       vault

	mu       sync.Mutex
	sessions map[string]*session
}

// Guard answers for next: without a session only its health check can be reached. The sessions are kept in past.
func (s *SignIn) Guard(past vault, next http.Handler) http.Handler {
	s.past = past
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", next)
	mux.HandleFunc("POST /auth/logout", s.logout)
	if s.noPassword {
		mux.HandleFunc("POST /auth/no-password", func(w http.ResponseWriter, r *http.Request) {
			s.admit(w, r, "the no-password account", r.FormValue("to"))
		})
	}
	if s.provider != nil {
		mux.HandleFunc("POST /auth/login", s.login)
		mux.HandleFunc("GET /auth/callback", s.callback)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if ctx, leave := s.enter(r); leave != nil {
			defer leave()
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			s.show(w, http.StatusUnauthorized, "", r.URL.RequestURI())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Sign in", http.StatusUnauthorized)
	})
	return http.NewCrossOriginProtection().Handler(mux)
}

// enter gives a request the context of its session, which ends with the session; leave is nil when there is none.
func (s *SignIn) enter(r *http.Request) (ctx context.Context, leave func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.sessions[s.cookie(r, "session")]
	if h == nil || h.over() {
		return nil, nil
	}
	ctx, cancel := context.WithDeadline(r.Context(), h.until)
	h.open[r] = cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(h.open, r)
		h.used = time.Now()
	}
}

func (h *session) over() bool {
	return time.Since(h.until) >= 0 || len(h.open) == 0 && time.Since(h.used) >= idle
}

// admit starts a session, in the place of the one the browser had.
func (s *SignIn) admit(w http.ResponseWriter, r *http.Request, who, to string) {
	s.end(r)
	token, now := rand.Text(), time.Now()
	s.mu.Lock()
	maps.DeleteFunc(s.sessions, func(_ string, h *session) bool { return h.over() })
	s.sessions[token] = &session{until: now.Add(life), used: now, open: map[*http.Request]context.CancelFunc{}}
	s.mu.Unlock()
	log.Printf("%q signed in", who) // #nosec G706 -- quoted, so it stays one line
	s.setCookie(w, "session", token, life)
	http.Redirect(w, r, local(to), http.StatusSeeOther) // #nosec G710 -- local takes the host out
}

func (s *SignIn) logout(w http.ResponseWriter, r *http.Request) {
	s.end(r)
	s.setCookie(w, "session", "", -time.Second)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// end ends the session of a request, with everything that it has open.
func (s *SignIn) end(r *http.Request) {
	token := s.cookie(r, "session")
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.sessions[token]; h != nil {
		for _, cancel := range h.open {
			cancel()
		}
		delete(s.sessions, token)
	}
}

// show gives the sign-in page, from which one gets to the address in to.
func (s *SignIn) show(w http.ResponseWriter, status int, message, to string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.WriteHeader(status)
	err := page.Execute(w, map[string]any{
		"Message": message, "To": to, "Provider": s.provider != nil, "NoPassword": s.noPassword,
	})
	if err != nil {
		log.Print("the sign-in page broke off: ", err)
	}
}

// name is a cookie's name. Browsers take one that begins with __Host- only from this very host, over HTTPS.
func (s *SignIn) name(of string) string {
	if s.secure {
		return "__Host-souschef-" + of
	}
	return "souschef-" + of
}

func (s *SignIn) cookie(r *http.Request, of string) string {
	c, err := r.Cookie(s.name(of))
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *SignIn) setCookie(w http.ResponseWriter, of, value string, age time.Duration) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- not Secure only where Souschef is not reached over HTTPS
		Name: s.name(of), Value: value, Path: "/", MaxAge: int(age.Seconds()), HttpOnly: true, Secure: s.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// local is an address without its host, so that signing in leads nowhere else.
func local(to string) string {
	u, err := url.Parse(to)
	if err != nil {
		return "/"
	}
	here := url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	return "/" + strings.TrimLeft(here.RequestURI(), "/")
}
