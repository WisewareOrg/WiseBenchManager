// Package mock is a mock Jenkins and bakery, for the tests of the whole server and for the check that opens every page.
// A test starts from an Empty one and changes it while Souschef reads it; New holds a written project.
package mock

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

type object = map[string]any

// Mock is the two upstreams.
type Mock struct {
	mu       sync.Mutex
	jobs     []*job
	machines []object
	queue    []object
	// projects are bakery's.
	projects []object
	troubles map[string]trouble
	asked    map[string]int
}

// Empty is a Jenkins and a bakery that hold nothing.
func Empty() *Mock {
	return &Mock{machines: []object{}, queue: []object{}, projects: []object{}, troubles: map[string]trouble{}, asked: map[string]int{}}
}

// How is what an address does when it fails.
type How int

const (
	// Refuses answers HTTP 500.
	Refuses How = iota
	// Hangs answers nothing until it is mended or whoever asked gives up.
	Hangs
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

func within(path, root string) bool { return path == root || strings.HasPrefix(path, root+"/") }

// arrive counts a request and gives the trouble it runs into, if there is one.
func (m *Mock) arrive(path string) (trouble, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	if t, fails := m.arrive(path); fails {
		if t.how == Refuses {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-t.mended:
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if api, ok := strings.CutPrefix(path, "/bakery/api/v1"); ok {
		bakery(w, r, api, m.projects)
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
	r := m.begin(name, source, time.Now())
	r.Console.now = time.Now
	return r
}
