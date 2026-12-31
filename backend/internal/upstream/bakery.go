package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Bakery is a bakery and the projects to read in it; no projects means all of the organisation's. It signs in with the
// no-password account bakery offers when its settings allow one.
type Bakery struct {
	URL, Org string
	Only     []string
	// Transport carries the requests; nil is the default one.
	Transport http.RoundTripper

	mu      sync.Mutex
	session *http.Cookie
}

// Object is one file bakery holds.
type Object struct {
	Key  string `json:"key"`
	Size int64  `json:"size_bytes"`
}

type list[T any] struct {
	Items []T `json:"items"`
}

// Caches reads what the projects' caches hold.
func (b *Bakery) Caches(ctx context.Context) (*boundary.CacheData, error) {
	projects, err := b.projects(ctx)
	if err != nil {
		return nil, err
	}
	out := &boundary.CacheData{Projects: []boundary.Project{}}
	for _, slug := range projects {
		var usage list[boundary.Usage]
		var backends list[boundary.Backend]
		if err := errors.Join(b.allowed(ctx, b.project(slug)+"/usage", &usage),
			b.allowed(ctx, b.project(slug)+"/backends", &backends)); err != nil {
			return nil, err
		}
		p := boundary.Project{Slug: slug}
		if usage.Items != nil {
			p.Usage = &usage.Items
		}
		if backends.Items != nil {
			p.Backends = &backends.Items
		}
		out.Projects = append(out.Projects, p)
	}
	var collections list[struct{}]
	err = errors.Join(b.allowed(ctx, "/orgs/"+url.PathEscape(b.Org)+"/gc/activity?limit=20", &collections),
		b.allowed(ctx, "/instance", &out.Instance))
	out.Collections = len(collections.Items)
	return out, err
}

// Objects lists every file of the projects' shared state caches; no bakery holds none.
func (b *Bakery) Objects(ctx context.Context) ([]Object, error) {
	if b == nil {
		return nil, ErrNotFound
	}
	projects, err := b.projects(ctx)
	if err != nil {
		return nil, err
	}
	var out []Object
	for _, slug := range projects {
		for after := ""; ; {
			var page struct {
				list[Object]
				Next string `json:"next_cursor"`
			}
			err := b.get(ctx, b.project(slug)+"/backends/sstate/objects?limit=200&after_key="+url.QueryEscape(after), &page)
			if err != nil {
				return nil, err
			}
			out = append(out, page.Items...)
			if page.Next == "" || page.Next == after {
				break
			}
			after = page.Next
		}
	}
	return out, nil
}

func (b *Bakery) project(slug string) string {
	return "/orgs/" + url.PathEscape(b.Org) + "/projects/" + url.PathEscape(slug)
}

// projects are the names of the projects to read.
func (b *Bakery) projects(ctx context.Context) ([]string, error) {
	var all list[struct {
		Slug string `json:"slug"`
	}]
	if err := b.get(ctx, "/orgs/"+url.PathEscape(b.Org)+"/projects", &all); err != nil {
		if errors.Is(err, ErrNotFound) {
			err = errors.New("Bakery has no organisation " + b.Org)
		}
		return nil, err
	}
	var out []string
	for _, p := range all.Items {
		if len(b.Only) == 0 || slices.Contains(b.Only, p.Slug) {
			out = append(out, p.Slug)
		}
	}
	return out, nil
}

// allowed reads a path of bakery's API; what this account may not see, or bakery does not hold, leaves into as it was.
func (b *Bakery) allowed(ctx context.Context, path string, into any) error {
	err := b.get(ctx, path, into)
	if refused, ok := errors.AsType[refusal](err); ok && refused.status == http.StatusForbidden || errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// get reads a path of bakery's API, signing in first when there is no session or bakery no longer takes it.
func (b *Bakery) get(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	root := strings.TrimRight(b.URL, "/") + "/api/v1"
	for attempt := 0; ; attempt++ {
		if b.session == nil {
			if err := b.signIn(ctx, root); err != nil {
				return err
			}
		}
		err := fetch(ctx, b.Transport, "Bakery", root+path, func(r *http.Request) { r.AddCookie(b.session) }, into)
		refused, _ := errors.AsType[refusal](err)
		if refused.status != http.StatusUnauthorized || attempt > 0 {
			return err
		}
		b.session = nil
	}
}

func (b *Bakery) signIn(ctx context.Context, root string) error {
	res, err := send(ctx, b.Transport, "Bakery", http.MethodPost, root+"/auth/dev-login", func(*http.Request) {})
	if err != nil {
		return err
	}
	for _, c := range res.Cookies() {
		if c.Name == "bakery_session" {
			b.session = c
			return res.Body.Close()
		}
	}
	return errors.Join(errors.New("Bakery refused the sign-in"), res.Body.Close())
}
