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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	// beat is how often a stream sends something. It has to stay well below SILENT_MS in frontend/src/lib/live.svelte.ts.
	beat = 4 * time.Second
	// patience is how long a page waits for the first reading of Jenkins before it shows what there is.
	patience = 20 * time.Second
)

// Server is what the answers come from.
type Server struct {
	Live    *live.Live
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
	mux.HandleFunc("GET /api/runs/{job}/{run}", ask(func(r *http.Request) (any, error) { return s.named(r) }))
	mux.HandleFunc("GET /api/runs/{job}/{run}/log", s.log)
	mux.HandleFunc("GET /api/runs/{job}/{run}/tests/{part}/output", ask(s.output))
	mux.HandleFunc("GET /api/builds/{job}/{run}/{part}", ask(s.build))
	mux.HandleFunc("GET /api/builds/{job}/{run}/{part}/dependencies", ask(s.dependencies))
	mux.HandleFunc("GET /api/projects", ask(func(r *http.Request) (any, error) { return past(s.Past.Projects(r.Context())) }))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/builds/{before}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Builds(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("before")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/tests/{before}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Tests(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("before")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/images/{before}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Images(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("before")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/images/of/{name}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Image(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("name")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/products/{product}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Product(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("product")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/rebuilt", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Rebuilt(r.Context(), r.PathValue("project"), r.PathValue("machine")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/latest", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Latest(r.Context(), r.PathValue("project"), r.PathValue("machine")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/insights", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Insights(r.Context(), r.PathValue("project"), r.PathValue("machine")))
	}))
	mux.HandleFunc("GET /api/projects/{project}/machines/{machine}/tests/of/{test}", ask(func(r *http.Request) (any, error) {
		return past(s.Past.Test(r.Context(), r.PathValue("project"), r.PathValue("machine"), r.PathValue("test")))
	}))
	mux.HandleFunc("GET /download/{job}/{run}/{path...}", s.download)
	mux.Handle("GET /api/", http.NotFoundHandler())
	mux.HandleFunc("GET /", s.pages)
	return mux
}

// named is the run that an address names.
func (s Server) named(r *http.Request) (*boundary.Run, error) {
	s.ready(r)
	return past(s.run(r.Context(), r.PathValue("job"), r.PathValue("run")))
}

// run is a run, whether it goes on or has ended.
func (s Server) run(ctx context.Context, job, run string) (*boundary.Run, error) {
	if on := s.Live.OnNow(job, run); on != nil {
		return on, nil
	}
	ended, err := s.Past.Run(ctx, job, run)
	// Jenkins deletes a run with its log.
	if err == nil && ended.Log == boundary.LogStateKept {
		ended.Jenkins = new(s.Jenkins.Page(ended.Job, ended.Number))
	}
	return ended, err
}

// build is what a build did that has ended, also while its run goes on.
func (s Server) build(r *http.Request) (any, error) {
	s.ready(r)
	job, run, part := r.PathValue("job"), r.PathValue("run"), r.PathValue("part")
	detail, _, held := s.Live.Build(job, run, part)
	if !held {
		return past(s.Past.Build(r.Context(), job, run, part))
	}
	return known(detail)
}

// dependencies are what the software of a build that has ended needs, also while its run goes on.
func (s Server) dependencies(r *http.Request) (any, error) {
	s.ready(r)
	job, run, part := r.PathValue("job"), r.PathValue("run"), r.PathValue("part")
	_, needs, held := s.Live.Build(job, run, part)
	if !held {
		return past(s.Past.Graph(r.Context(), job, run, part))
	}
	return known(needs)
}

// output is what the test that is on has printed in a test run that goes on.
func (s Server) output(r *http.Request) (any, error) {
	s.ready(r)
	return known(s.Live.Output(r.PathValue("job"), r.PathValue("run"), r.PathValue("part")))
}

func known[T any](body *T) (any, error) {
	if body == nil {
		return nil, store.ErrUnknown
	}
	return body, nil
}

// topic gives what a stream says of a topic whenever it is asked; nil when the topic is unknown. `run:<job>/<run>` is a
// run, also once it has ended.
func (s Server) topic(name string) func(context.Context) (any, error) {
	at, found := strings.CutPrefix(name, "run:")
	if !found {
		return func(context.Context) (any, error) { return s.Live.Topic(name), nil }
	}
	job, run := path.Split(at)
	job = strings.TrimSuffix(job, "/")
	// ended is what the storage gave last, when as much had been stored as read says.
	var ended *boundary.Run
	read := -1
	return func(ctx context.Context) (any, error) {
		if on := s.Live.OnNow(job, run); on != nil {
			return on, nil
		}
		if stores := s.Live.Stores(); stores != read {
			of, err := s.run(ctx, job, run)
			if err != nil && !errors.Is(err, store.ErrUnknown) {
				return nil, err
			}
			ended, read = of, stores
		}
		return ended, nil
	}
}

// ready waits until Jenkins has been read once, so that a page which opens as the program starts is not empty.
func (s Server) ready(r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), patience)
	defer cancel()
	s.Live.First(ctx)
}

var (
	// errStorage is all that a browser is told of a storage that fails; the log has the rest.
	errStorage = errors.New("the storage cannot be read")
	errDeleted = errors.New("it was deleted in Jenkins")
)

func past[T any](body T, err error) (T, error) {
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
		if errors.Is(err, store.ErrUnknown) {
			status = http.StatusNotFound
		}
		if errors.Is(err, errStorage) {
			status = http.StatusServiceUnavailable
		}
		if errors.Is(err, errDeleted) {
			status = http.StatusGone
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

// stream sends each topic asked for whenever it changes. None waits for another, so that a storage that hangs holds up
// only what is read from it.
func (s Server) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	ctx, end := context.WithCancel(r.Context())
	defer end()
	var writing sync.Mutex
	send := func(message string) error {
		writing.Lock()
		defer writing.Unlock()
		_, err := fmt.Fprintf(w, "data: %s\n\n", message)
		return errors.Join(err, http.NewResponseController(w).Flush())
	}
	var topics sync.WaitGroup
	for _, topic := range r.URL.Query()["t"] {
		topics.Go(func() { s.tell(ctx, topic, send) })
	}
	beats := time.NewTicker(beat)
	defer beats.Stop()
	var broken error
	for broken == nil && ctx.Err() == nil {
		broken = send(fmt.Sprintf(`{"topic":"beat","payload":%d}`, time.Now().UnixMilli()))
		select {
		case <-beats.C:
		case <-ctx.Done():
		}
	}
	end()
	topics.Wait()
}

// tell sends a topic whenever it changes, until the context ends. While the storage cannot be read, the page keeps what
// it was sent.
func (s Server) tell(ctx context.Context, topic string, send func(string) error) {
	if topic == "now" {
		defer s.Live.Watch()()
	}
	now, sent := s.topic(topic), ""
	var broken error
	for broken == nil && ctx.Err() == nil {
		changed := s.Live.Changed()
		payload, unread := now(ctx)
		text, err := json.Marshal(map[string]any{"topic": topic, "payload": payload})
		if errors.Join(unread, err) == nil && string(text) != sent {
			sent = string(text)
			broken = send(sent)
		}
		select {
		case <-changed:
		case <-time.After(beat):
		case <-ctx.Done():
		}
	}
}

var notInAName = regexp.MustCompile(`[^\w.-]`)

// log passes on all that a run has printed.
func (s Server) log(w http.ResponseWriter, r *http.Request) {
	run, err := s.named(r)
	if err != nil {
		answer(w, nil, err)
		return
	}
	as := map[string]string{"Content-Type": "text/plain; charset=utf-8", "X-Content-Type-Options": "nosniff"}
	pass(w, run.Log == boundary.LogStateDeleted, as, func() (io.ReadCloser, int64, error) {
		return s.Jenkins.Log(r.Context(), run.Job, run.Number)
	})
}

// download passes on a file a run archived, so the browser needs neither the address of Jenkins nor an account there.
func (s Server) download(w http.ResponseWriter, r *http.Request) {
	run, err := s.named(r)
	if err != nil {
		answer(w, nil, err)
		return
	}
	i := slices.IndexFunc(run.Files, func(f boundary.File) bool { return f.Path == r.PathValue("path") })
	if i < 0 {
		answer(w, nil, store.ErrUnknown)
		return
	}
	at := run.Files[i].Path
	as := map[string]string{
		"Content-Type":        "application/octet-stream",
		"Content-Disposition": `attachment; filename="` + notInAName.ReplaceAllString(path.Base(at), "_") + `"`,
	}
	pass(w, run.Files[i].Deleted, as, func() (io.ReadCloser, int64, error) {
		return s.Jenkins.Artifact(r.Context(), run.Job, run.Number, at)
	})
}

// pass sends on what Jenkins has under the headers given, unless it is known to be deleted. An answer that breaks off is
// aborted, so that the browser does not take a part for the whole.
func pass(w http.ResponseWriter, deleted bool, as map[string]string, open func() (io.ReadCloser, int64, error)) {
	if deleted {
		answer(w, nil, errDeleted)
		return
	}
	from, size, err := open()
	if errors.Is(err, upstream.ErrNotFound) {
		err = errDeleted
	}
	if err != nil {
		answer(w, nil, err)
		return
	}
	for name, value := range as {
		w.Header().Set(name, value)
	}
	w.Header().Set("Cache-Control", "no-store")
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	_, err = io.Copy(w, from)
	if err := errors.Join(err, from.Close()); err != nil {
		log.Print("a download broke off: ", err)
		panic(http.ErrAbortHandler)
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
