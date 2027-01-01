// Package mock is a mock Jenkins and bakery, for the tests of the whole server and for the check that opens every page.
// A test starts from an Empty one and changes it while Souschef reads it; New holds a written project.
package mock

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type object = map[string]any

// Mock is the two upstreams.
type Mock struct {
	mu       sync.Mutex
	jobs     []*job
	machines []*Machine
	queue    []*queued
	// projects are bakery's.
	projects []*project
	troubles map[string]trouble
	asked    map[string]int
	// changing are the requests that were no GET.
	changing []string
}

// Empty is a Jenkins and a bakery that hold nothing.
func Empty() *Mock {
	return &Mock{troubles: map[string]trouble{}, asked: map[string]int{}}
}

// How is what an address does when it fails.
type How int

const (
	// Refuses answers HTTP 500.
	Refuses How = iota
	// Hangs answers nothing until it is mended or whoever asked gives up.
	Hangs
	// Lacks answers HTTP 404.
	Lacks
	// BreaksOff sends the first half of the answer and then ends the connection.
	BreaksOff
	// Nonsense answers HTTP 200 with a page that is no answer.
	Nonsense
)

type trouble struct {
	how    How
	mended chan struct{}
}

// Fail makes the address at path, and every one below it, fail until it is mended.
func (m *Mock) Fail(path string, how How) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.troubles[path] = trouble{how, make(chan struct{})}
}

// Mend undoes Fail; what hangs there is answered.
func (m *Mock) Mend(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	close(m.troubles[path].mended)
	delete(m.troubles, path)
}

// Asked is how often the address at path, or one below it, was asked for.
func (m *Mock) Asked(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for at, times := range m.asked {
		if within(at, path) {
			n += times
		}
	}
	return n
}

// Changed are the requests that could change something, as "<method> <path>" in the order they came.
func (m *Mock) Changed() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.changing)
}

func within(path, root string) bool { return path == root || strings.HasPrefix(path, root+"/") }

// arrive notes a request and gives the trouble it runs into, if there is one.
func (m *Mock) arrive(method, path string) (trouble, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if method != http.MethodGet {
		m.changing = append(m.changing, method+" "+path)
	}
	m.asked[path]++
	for root, t := range m.troubles {
		if within(path, root) {
			return t, true
		}
	}
	return trouble{}, false
}

// ServeHTTP answers for Jenkins under /jenkins and for bakery under /bakery.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if t, fails := m.arrive(r.Method, path); fails {
		switch t.how {
		case Refuses:
			w.WriteHeader(http.StatusInternalServerError)
			return
		case Lacks:
			http.NotFound(w, r)
			return
		case Nonsense:
			write(w, []byte("<html>Please wait</html>"))
			return
		case BreaksOff:
			half := &firstHalf{ResponseWriter: w}
			m.answer(half, r)
			half.breakOff()
		case Hangs:
			select {
			case <-r.Context().Done():
				return
			case <-t.mended:
			}
		}
	}
	m.answer(w, r)
}

// firstHalf keeps an answer back, to send only half of it.
type firstHalf struct {
	http.ResponseWriter
	body []byte
}

func (f *firstHalf) Write(body []byte) (int, error) {
	f.body = append(f.body, body...)
	return len(body), nil
}

func (f *firstHalf) breakOff() {
	write(f.ResponseWriter, f.body[:len(f.body)/2])
	must(http.NewResponseController(f.ResponseWriter).Flush())
	panic(http.ErrAbortHandler)
}

func (m *Mock) answer(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	m.mu.Lock()
	defer m.mu.Unlock()
	if api, ok := strings.CutPrefix(path, "/bakery/api/v1"); ok {
		m.bakery(w, r, api)
		return
	}
	if user, password, ok := r.BasicAuth(); !ok || user != "reader" || password != "secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	m.jenkins(w, r, strings.TrimPrefix(path, "/jenkins"))
}

func write(w http.ResponseWriter, body []byte) {
	w.Write(body) //nolint:errcheck,gosec // whoever asked may have gone
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// Run starts a run of a job now; a job is made with its first run, and the folders in its name with it. The source is
// the address the run fetched, or empty for a run that fetched none.
func (m *Mock) Run(name, source string) *Run {
	r := m.Past(name, source, time.Now())
	r.Console.now = time.Now
	return r
}
