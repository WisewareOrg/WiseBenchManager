// Package signin lets in whom the settings allow, and keeps everything else closed.
package signin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed" // the page
	"errors"
	"html/template"
	"log"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
)

const (
	// life is the longest a session lasts, and idle how long it lasts unused; an open page uses it.
	life = 12 * time.Hour
	idle = 2 * time.Hour
	// noting is how often an open page is noted as a use, so that a stop of Souschef costs no more of it than that.
	noting = time.Minute
)

// What the sign-in page says when somebody was not let in.
const (
	tooLate     = "That sign-in took too long or was started in another tab. Try again."
	refused     = "The sign-in was cancelled, or the provider refused it."
	failed      = "The sign-in provider did not answer as expected. Try again, or look in Souschef's log."
	notInAGroup = "You signed in, but you are not in a group that may use Souschef."
	noStorage   = "Souschef cannot reach its storage, so nobody can sign in now. Try again later, or look in Souschef's log."
)

//go:embed page.html
var source string

var page = template.Must(template.New("").Parse(source))

// vault keeps the sign-ins, each under the hash of its token.
type vault interface {
	// KeepSession also drops the sign-ins that are over now, and those last used before a time but for some.
	KeepSession(ctx context.Context, token []byte, until, now, unused time.Time, but [][]byte) error
	// Session gives store.ErrUnknown for a sign-in that is not stored.
	Session(ctx context.Context, token []byte) (until, used time.Time, err error)
	UseSession(ctx context.Context, token []byte, used time.Time) error
	EndSessions(ctx context.Context, tokens [][]byte) error
}

// token is the hash of what the browser holds of a session. Nobody can sign in with it.
type token [sha256.Size]byte

// session is what this process has seen of a sign-in.
type session struct {
	until, used time.Time
	// open are the requests being answered, each with what ends it; nil for a session that was only seen to end.
	open map[*http.Request]context.CancelFunc
	// ended says that the person has signed out, and stored that the storage may still have it all the same.
	ended, stored bool
}

// SignIn holds who is signed in. The storage keeps it over a restart, and the memory while the storage cannot be read.
type SignIn struct {
	provider   *provider // nil when there is none
	noPassword bool
	secure     bool
	past       vault

	mu       sync.Mutex
	sessions map[token]*session
	// unnoted says that the last use could not be stored the last time.
	unnoted bool
}

// Guard answers for next: without a session only its health check can be reached. The sessions are kept in past. No answer
// can be shown inside another website.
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
		ctx, leave, err := s.enter(r)
		if leave != nil {
			defer leave()
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		status, message, text := http.StatusUnauthorized, "", "Sign in"
		if err != nil {
			status, message, text = http.StatusServiceUnavailable, noStorage, noStorage
		}
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			s.show(w, status, message, r.URL.RequestURI())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, text, status)
	})
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		protected.ServeHTTP(w, r)
	})
}

// enter gives a request the context of its session, which ends with the session; leave is nil when there is none. It gives an
// error when nobody can tell whether there is one.
func (s *SignIn) enter(r *http.Request) (ctx context.Context, leave func(), err error) {
	of, sent := s.token(r)
	if !sent {
		return nil, nil, nil
	}
	until, used, err := s.past.Session(r.Context(), of[:])
	unknown := errors.Is(err, store.ErrUnknown)
	if err == nil || unknown {
		s.forget(r.Context())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.sessions[of]
	switch {
	case unknown && h != nil:
		h.ended = true
		h.cut()
	case err == nil && h == nil:
		h = &session{until: until, used: used, open: map[*http.Request]context.CancelFunc{}}
		s.sessions[of] = h
	case err == nil && used.After(h.used):
		h.used = used
	}
	if h == nil && !unknown {
		log.Print("a sign-in cannot be looked up: ", err)
		return nil, nil, err
	}
	if h == nil || h.ended || h.over() {
		return nil, nil, nil
	}
	ctx, cancel := context.WithDeadline(r.Context(), h.until)
	h.open[r] = cancel
	noted := make(chan struct{})
	go func() {
		defer close(noted)
		s.note(ctx, of)
	}()
	return ctx, func() {
		cancel()
		<-noted
		s.mu.Lock()
		delete(h.open, r)
		h.used = time.Now()
		s.mu.Unlock()
		s.use(ctx, of)
	}, nil
}

// note stores again and again that a session is in use, until the context ends.
func (s *SignIn) note(ctx context.Context, of token) {
	again := time.NewTicker(noting)
	defer again.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-again.C:
			s.use(ctx, of)
		}
	}
}

// use stores that a session is used now, also when its request has just ended. Where that fails the memory has it, and it is
// logged once.
func (s *SignIn) use(ctx context.Context, of token) {
	err := s.past.UseSession(context.WithoutCancel(ctx), of[:], time.Now())
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && !s.unnoted {
		log.Print("the last use of a sign-in is not stored: ", err)
	}
	s.unnoted = err != nil
}

// forget deletes the sessions from the storage that have ended and could not be deleted then.
func (s *SignIn) forget(ctx context.Context) {
	var ended [][]byte
	s.mu.Lock()
	for of, h := range s.sessions {
		if h.ended && h.stored {
			ended = append(ended, of[:])
		}
	}
	s.mu.Unlock()
	if len(ended) == 0 {
		return
	}
	if err := s.past.EndSessions(ctx, ended); err != nil {
		log.Print("a sign-in that has ended is still stored: ", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, of := range ended {
		if h := s.sessions[token(of)]; h != nil {
			h.stored = false
		}
	}
}

// cut ends everything that a session has open.
func (h *session) cut() {
	for _, cancel := range h.open {
		cancel()
	}
}

// over says whether a session has lasted too long, or has gone unused for too long.
func (h *session) over() bool {
	return time.Since(h.until) >= 0 || !h.ended && len(h.open) == 0 && time.Since(h.used) >= idle
}

// admit starts a session, in the place of the one the browser had.
func (s *SignIn) admit(w http.ResponseWriter, r *http.Request, who, to string) {
	text, now := rand.Text(), time.Now()
	of := token(sha256.Sum256([]byte(text)))
	if err := s.past.KeepSession(r.Context(), of[:], now.Add(life), now, now.Add(-idle), s.lasting()); err != nil {
		log.Print("a sign-in is not stored: ", err)
		s.show(w, http.StatusServiceUnavailable, noStorage, to)
		return
	}
	s.end(r)
	s.mu.Lock()
	s.sessions[of] = &session{until: now.Add(life), used: now, open: map[*http.Request]context.CancelFunc{}}
	s.mu.Unlock()
	log.Printf("%q signed in", who) // #nosec G706 -- quoted, so it stays one line
	s.setCookie(w, "session", text, life)
	http.Redirect(w, r, local(to), http.StatusSeeOther) // #nosec G710 -- local takes the host out
}

// lasting are the sessions in the memory that are not over, and drops the others from it. The storage can lack their last use.
func (s *SignIn) lasting() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.sessions, func(_ token, h *session) bool { return h.over() })
	out := [][]byte{}
	for of := range s.sessions {
		out = append(out, of[:])
	}
	return out
}

func (s *SignIn) logout(w http.ResponseWriter, r *http.Request) {
	s.end(r)
	s.setCookie(w, "session", "", -time.Second)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// end ends the session of a request, with everything that it has open. It is remembered as ended, whatever becomes of it in
// the storage.
func (s *SignIn) end(r *http.Request) {
	of, sent := s.token(r)
	if !sent {
		return
	}
	s.mu.Lock()
	seen := s.sessions[of] != nil
	s.mu.Unlock()
	if !seen {
		// Anybody can make up a session, and one that is not stored needs no mark.
		if _, _, err := s.past.Session(context.WithoutCancel(r.Context()), of[:]); errors.Is(err, store.ErrUnknown) {
			return
		}
	}
	s.mu.Lock()
	h := s.sessions[of]
	if h == nil {
		h = &session{until: time.Now().Add(life)}
		s.sessions[of] = h
	}
	h.ended, h.stored = true, true
	h.cut()
	s.mu.Unlock()
	s.forget(context.WithoutCancel(r.Context()))
}

// show gives the sign-in page, from which one gets to the address in to.
func (s *SignIn) show(w http.ResponseWriter, status int, message, to string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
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

// token is the hash of the session that a request names, if it names one.
func (s *SignIn) token(r *http.Request) (of token, sent bool) {
	text := s.cookie(r, "session")
	return sha256.Sum256([]byte(text)), text != ""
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
