// Package web answers the browser: the pages, what they ask, and one stream that keeps them current.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	// beat is how often a stream sends something: a page that hears nothing for 15 s says that it is not updating.
	beat = 4 * time.Second
	// patience is how long a page waits for the first reading of Jenkins before it shows what there is.
	patience = 20 * time.Second
)

// Server is what the answers come from.
type Server struct {
	Live    *live.Live
	Builds  *builds.Keeper
	Space   *builds.Scale
	Jenkins upstream.Jenkins
	Past    *store.Store
	// Pages is the folder of the built pages.
	Pages string
}

// Handler is the routes. Those under /api, but for the stream, are the contract's.
func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", ask(func(*http.Request) (any, error) { return "ok", nil }))
	mux.HandleFunc("GET /api/live", s.stream)
	mux.HandleFunc("GET /api/overview", ask(func(r *http.Request) (any, error) {
		s.ready(r)
		return s.Live.Overview(), nil
	}))
	mux.HandleFunc("GET /api/builds/{job}/{number}/{board}", ask(func(r *http.Request) (any, error) {
		s.ready(r)
		return s.Live.Build(r.PathValue("job"), number(r), r.PathValue("board"))
	}))
	mux.HandleFunc("GET /api/builds/{job}/{number}/{board}/record", ask(func(r *http.Request) (any, error) {
		return s.Builds.Of(r.PathValue("job"), number(r), r.PathValue("board")), nil
	}))
	mux.HandleFunc("GET /api/tests/{job}/{number}/{board}/{dir}", ask(func(r *http.Request) (any, error) {
		s.ready(r)
		return s.Live.Tests(r.PathValue("job"), number(r), r.PathValue("board"), r.PathValue("dir"))
	}))
	mux.HandleFunc("GET /api/tests/{job}/{number}/{board}/{dir}/output/{test}/{after}", ask(func(r *http.Request) (any, error) {
		return s.Live.Output(r.Context(), r.PathValue("job"), number(r), r.PathValue("board"), r.PathValue("dir"),
			r.PathValue("test"), whole(r, "after"))
	}))
	mux.HandleFunc("GET /api/runs/{job}/{number}/log/{step}/{last}", ask(func(r *http.Request) (any, error) {
		return s.Live.Log(r.Context(), r.PathValue("job"), number(r), whole(r, "step"), whole(r, "last"))
	}))
	mux.HandleFunc("GET /api/caches/missing", ask(func(*http.Request) (any, error) { return s.Builds.Missing(), nil }))
	mux.HandleFunc("GET /api/caches/space", ask(func(r *http.Request) (any, error) { return s.Space.Weigh(r.Context()) }))
	mux.HandleFunc("GET /api/projects", ask(func(r *http.Request) (any, error) { return past(s.Past.Projects(r.Context())) }))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/builds/{before}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Builds(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("before")))
	}))
	mux.HandleFunc("GET /download/{job}/{number}/{path...}", s.download)
	mux.Handle("GET /api/", http.NotFoundHandler())
	mux.HandleFunc("GET /", s.pages)
	return mux
}

// whole is a number in the address of a request; zero, which names no run, when it is none.
func whole(r *http.Request, name string) int {
	n, err := strconv.Atoi(r.PathValue(name))
	if err != nil {
		return 0
	}
	return n
}

func number(r *http.Request) int { return whole(r, "number") }

// ready waits until Jenkins has been read once, so that a page which opens as the program starts is not empty.
func (s Server) ready(r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), patience)
	defer cancel()
	s.Live.First(ctx)
}

// errStorage is all that a browser is told of a storage that fails; the log has the rest.
var errStorage = errors.New("the storage cannot be read")

func past(body any, err error) (any, error) {
	if err != nil && !errors.Is(err, store.ErrUnknown) {
		log.Print("the storage is not read: ", err)
		err = errStorage
	}
	return body, err
}

func ask(question func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := question(r)
		answer(w, body, err)
	}
}

func answer(w http.ResponseWriter, body any, err error) {
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, live.ErrUnknown) || errors.Is(err, store.ErrUnknown) || errors.Is(err, upstream.ErrNotFound) {
			status = http.StatusNotFound
		}
		if errors.Is(err, errStorage) {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Print("an answer broke off: ", err)
	}
}

// stream sends each topic asked for whenever it changes.
func (s Server) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	sent := map[string]string{}
	send := func(topic string, payload any) error {
		text, err := json.Marshal(map[string]any{"topic": topic, "payload": payload})
		if err != nil || sent[topic] == string(text) {
			return err
		}
		sent[topic] = string(text)
		_, err = fmt.Fprintf(w, "data: %s\n\n", text)
		return errors.Join(err, http.NewResponseController(w).Flush())
	}
	beats := time.NewTicker(beat)
	defer beats.Stop()
	for {
		changed := s.Live.Changed()
		var err error
		for _, topic := range r.URL.Query()["t"] {
			err = errors.Join(err, send(topic, s.Live.Topic(topic)))
		}
		select {
		case <-changed:
		case <-beats.C:
			err = errors.Join(err, send("beat", time.Now().UnixMilli()))
		case <-r.Context().Done():
			err = r.Context().Err()
		}
		if err != nil {
			return
		}
	}
}

var notInAName = regexp.MustCompile(`[^\w.-]`)

// download passes on a file a run archived, so the browser needs neither the address of Jenkins nor an account there.
func (s Server) download(w http.ResponseWriter, r *http.Request) {
	job, at := r.PathValue("job"), r.PathValue("path")
	if !s.Live.Archived(job, number(r), at) {
		answer(w, nil, live.ErrUnknown)
		return
	}
	file, size, err := s.Jenkins.Artifact(r.Context(), job, number(r), at)
	if err != nil {
		answer(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+notInAName.ReplaceAllString(path.Base(at), "_")+`"`)
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	_, err = io.Copy(w, file)
	if err := errors.Join(err, file.Close()); err != nil {
		log.Print("a download broke off: ", err)
	}
}

// pages gives a file of the built pages; any other address is a page, and the browser finds out which.
func (s Server) pages(w http.ResponseWriter, r *http.Request) {
	files := os.DirFS(s.Pages)
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
		name = "index.html"
	}
	w.Header().Set("Cache-Control", "no-cache")
	if strings.HasPrefix(name, "_app/immutable/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, files, name) // #nosec G703 -- an fs.FS takes no name that leaves its folder
}
