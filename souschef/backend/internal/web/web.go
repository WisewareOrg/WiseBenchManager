// Package web answers the browser: the pages, what they ask, and one stream that keeps them current.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

const (
	// beat is how often a stream sends something: a page that hears nothing for 15 s says that it is not updating.
	beat = 4 * time.Second
	// patience is how long a page waits for the first reading of Jenkins before it shows what there is.
	patience = 20 * time.Second
	// logLines is how much of a console is shown unless all of it is asked for.
	logLines = 4000
)

// Server is what the answers come from.
type Server struct {
	Live    *live.Live
	Builds  *builds.Keeper
	Space   *builds.Scale
	Jenkins upstream.Jenkins
	// Pages is the folder of the built pages.
	Pages string
}

// Handler is the routes.
func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { write(w, "ok") })
	mux.HandleFunc("GET /api/live", s.stream)
	mux.HandleFunc("GET /api/now", s.now)
	mux.HandleFunc("GET /api/builds/{job}/{number}/{board}/record", run(func(_ context.Context, r *http.Request, job string, number int) (any, error) {
		return s.Builds.Of(job, number, r.PathValue("board")), nil
	}))
	mux.HandleFunc("GET /api/caches/missing", func(w http.ResponseWriter, _ *http.Request) { answer(w, s.Builds.Missing(), nil) })
	mux.HandleFunc("GET /api/caches/space", func(w http.ResponseWriter, r *http.Request) {
		space, err := s.Space.Weigh(r.Context())
		answer(w, space, err)
	})
	mux.HandleFunc("GET /api/runs/{job}/{number}/log", run(func(ctx context.Context, r *http.Request, job string, number int) (any, error) {
		most := logLines
		if r.FormValue("all") != "" {
			most = 0
		}
		return s.Live.Log(ctx, job, number, whole(r, "node"), most)
	}))
	mux.HandleFunc("GET /api/tests/{job}/{number}/{board}/{dir}", run(func(ctx context.Context, r *http.Request, job string, number int) (any, error) {
		return s.Live.Output(ctx, job, number, r.PathValue("board"), r.PathValue("dir"), r.FormValue("id"), whole(r, "after"))
	}))
	mux.HandleFunc("GET /download/{job}/{number}/{path...}", s.download)
	mux.Handle("GET /api/", http.NotFoundHandler())
	mux.HandleFunc("GET /", s.pages)
	return mux
}

// whole is a number in the query; zero when there is none.
func whole(r *http.Request, name string) int {
	n, err := strconv.Atoi(r.FormValue(name))
	if err != nil {
		return 0
	}
	return n
}

// run answers a question about one run.
func run(ask func(ctx context.Context, r *http.Request, job string, number int) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		number, err := strconv.Atoi(r.PathValue("number"))
		if err != nil {
			answer(w, nil, live.ErrUnknown)
			return
		}
		body, err := ask(r.Context(), r, r.PathValue("job"), number)
		answer(w, body, err)
	}
}

func answer(w http.ResponseWriter, body any, err error) {
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, live.ErrUnknown) || errors.Is(err, upstream.ErrNotFound) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	write(w, string(encode(body)))
}

// encode writes one of the program's own types, which always can be written.
func encode(body any) []byte {
	out, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return out
}

func write(w io.Writer, text string) {
	if _, err := io.WriteString(w, text); err != nil {
		log.Print("the browser left before its answer: ", err)
	}
}

// now is a topic once, for a page that opens.
func (s Server) now(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), patience)
	defer cancel()
	s.Live.First(ctx)
	answer(w, s.Live.Topic(r.FormValue("t")), nil)
}

// stream sends each topic asked for whenever it changes.
func (s Server) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(topic string, payload []byte) error {
		//nolint:gosec // both parts are JSON, in a stream that no browser shows as a page
		_, err := fmt.Fprintf(w, "data: {\"topic\":%s,\"payload\":%s}\n\n", encode(topic), payload)
		return errors.Join(err, http.NewResponseController(w).Flush())
	}
	beats := time.NewTicker(beat)
	defer beats.Stop()
	sent := map[string]string{}
	for {
		changed := s.Live.Changed()
		for _, topic := range r.URL.Query()["t"] {
			payload := encode(s.Live.Topic(topic))
			if sent[topic] == string(payload) {
				continue
			}
			sent[topic] = string(payload)
			if send(topic, payload) != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-beats.C:
			if send("beat", encode(time.Now().UnixMilli())) != nil {
				return
			}
		}
	}
}

var notInAName = regexp.MustCompile(`[^\w.-]`)

// download passes on a file a run archived, so the browser needs neither the address of Jenkins nor an account there.
func (s Server) download(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("number"))
	name, ok := s.Live.Download(r.PathValue("job"), number, r.PathValue("path"))
	if err != nil || !ok {
		answer(w, nil, live.ErrUnknown)
		return
	}
	file, size, err := s.Jenkins.Artifact(r.Context(), r.PathValue("job"), number, r.PathValue("path"))
	if err != nil {
		answer(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+notInAName.ReplaceAllString(name, "_")+`"`)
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
	root, err := os.OpenRoot(s.Pages)
	if err != nil {
		http.Error(w, "the pages are not here", http.StatusInternalServerError)
		return
	}
	defer root.Close() //nolint:errcheck // nothing was written
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if info, err := root.Stat(name); err != nil || info.IsDir() {
		name = "index.html"
	}
	if strings.HasPrefix(name, "_app/immutable/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	file, err := root.Open(name)
	if err != nil {
		http.Error(w, "the pages are not here", http.StatusInternalServerError)
		return
	}
	defer file.Close() //nolint:errcheck // it was only read
	http.ServeContent(w, r, name, time.Time{}, file)
}
