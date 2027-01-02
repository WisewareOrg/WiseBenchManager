package mock

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

const (
	// pageSize is how many objects bakery gives at most at once, and when nobody says how many.
	pageSize, smallPage = 200, 50
	sstate              = "sstate"
)

// project is a project of bakery's, with its caches in the order they were added.
type project struct {
	slug   string
	caches []*Cache
}

// Cache is a build cache in bakery.
type Cache struct {
	mock  *Mock
	kind  string
	quota *int64
	// held is the size of each object by its key.
	held map[string]int64
}

// Project adds a project to bakery, which has no cache yet; one that is there stays as it is.
func (m *Mock) Project(slug string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.project(slug)
}

func (m *Mock) project(slug string) *project {
	i := slices.IndexFunc(m.projects, func(p *project) bool { return p.slug == slug })
	if i < 0 {
		i = len(m.projects)
		m.projects = append(m.projects, &project{slug: slug})
	}
	return m.projects[i]
}

// Cache adds an empty cache without a quota to a project, of a kind in bakery's words: sstate, downloads or hashserv.
func (m *Mock) Cache(slug, kind string) *Cache {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := &Cache{mock: m, kind: kind, held: map[string]int64{}}
	p := m.project(slug)
	p.caches = append(p.caches, c)
	return c
}

// DropCache takes a cache out of bakery.
func (m *Mock) DropCache(slug, kind string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.project(slug)
	p.caches = slices.DeleteFunc(p.caches, func(c *Cache) bool { return c.kind == kind })
}

// Put makes the cache hold an object of a size.
func (c *Cache) Put(key string, size int64) {
	c.mock.mu.Lock()
	defer c.mock.mu.Unlock()
	c.held[key] = size
}

// Remove takes an object out of the cache.
func (c *Cache) Remove(key string) {
	c.mock.mu.Lock()
	defer c.mock.mu.Unlock()
	delete(c.held, key)
}

// Quota sets how much the cache may hold.
func (c *Cache) Quota(bytes int64) {
	c.mock.mu.Lock()
	defer c.mock.mu.Unlock()
	c.quota = &bytes
}

// bakery answers for a path of bakery's API. Whoever asks has to have signed in.
func (m *Mock) bakery(w http.ResponseWriter, r *http.Request, path string) {
	if path == "/auth/dev-login" && r.Method == http.MethodPost {
		http.SetCookie(w, &http.Cookie{Name: "bakery_session", Value: "mock", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		return
	}
	if c, err := r.Cookie("bakery_session"); err != nil || c.Value != "mock" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	const all = "/orgs/org/projects"
	if path == all {
		items := []object{}
		for _, p := range m.projects {
			kinds := []string{}
			for _, c := range p.caches {
				kinds = append(kinds, c.kind)
			}
			items = append(items, object{"slug": p.slug, "backends": kinds})
		}
		answer(w, r, object{"items": items})
		return
	}
	rest, _ := strings.CutPrefix(path, all+"/")
	slug, rest, _ := strings.Cut(rest, "/")
	i := slices.IndexFunc(m.projects, func(p *project) bool { return p.slug == slug })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	for _, c := range m.projects[i].caches {
		switch rest {
		case "backends/" + c.kind:
			answer(w, r, object{"kind": c.kind, "enabled": true, "quota_bytes": c.quota})
			return
		case "backends/" + c.kind + "/objects":
			answer(w, r, c.page(r))
			return
		}
	}
	kind, asked := strings.CutPrefix(rest, "backends/")
	if asked && !slices.Contains([]string{sstate, "downloads", "hashserv"}, strings.TrimSuffix(kind, "/objects")) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	http.NotFound(w, r)
}

// page lists the objects whose keys come after the one asked for. A full page names its last key as the next cursor.
func (c *Cache) page(r *http.Request) object {
	after, size := r.FormValue("after_key"), smallPage
	if most := r.FormValue("limit"); most != "" {
		must(json.Unmarshal([]byte(most), &size))
	}
	size = min(size, pageSize)
	items := []object{}
	for key, bytes := range c.held {
		if key > after {
			items = append(items, object{"namespace": "", "key": key, "size_bytes": bytes})
		}
	}
	slices.SortFunc(items, func(a, b object) int { return cmp.Compare(a["key"].(string), b["key"].(string)) })
	out := object{"items": items, "next_cursor": nil}
	if len(items) >= size {
		out["items"], out["next_cursor"] = items[:size], items[size-1]["key"]
	}
	return out
}
