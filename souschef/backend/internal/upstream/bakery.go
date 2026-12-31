package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Bakery is a bakery and the projects to read in it; no projects means all of the organisation's. It signs in with the
// no-password account bakery offers when its settings allow one.
type Bakery struct {
	URL, Org string
	Only     []string

	mu      sync.Mutex
	session *http.Cookie
}

// Project is a project of the organisation, with what each of its caches holds and how it is set up.
type Project struct {
	Slug string `json:"slug"`
	// Usage and Backends are null when the account may not read them.
	Usage    []Usage   `json:"usage"`
	Backends []Backend `json:"backends"`
}

// Usage is what one cache holds.
type Usage struct {
	Kind      string  `json:"kind"`
	Objects   *int64  `json:"objects_count"`
	Bytes     *int64  `json:"logical_bytes"`
	Measured  *string `json:"measured_at"`
	Quota     *int64  `json:"quota_bytes"`
	Retention *string `json:"retention_window"`
}

// Backend is one cache of a project.
type Backend struct {
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
}

// Instance is how the bakery is set up.
type Instance struct {
	Collects bool   `json:"gc_enabled"`
	Interval string `json:"gc_interval"`
	Grace    string `json:"gc_grace_period"`
}

// Caches is everything the caches page shows of bakery.
type Caches struct {
	Projects []Project `json:"projects"`
	// Instance is null when the account may not read it, and Collections counts the collector's runs.
	Instance    *Instance `json:"instance"`
	Collections int       `json:"collections"`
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
func (b *Bakery) Caches(ctx context.Context) (*Caches, error) {
	projects, err := b.projects(ctx)
	if err != nil {
		return nil, err
	}
	out := &Caches{Projects: []Project{}}
	for _, slug := range projects {
		var usage list[Usage]
		var backends list[Backend]
		err := errors.Join(b.get(ctx, b.project(slug)+"/usage", &usage), b.get(ctx, b.project(slug)+"/backends", &backends))
		if err != nil {
			return nil, err
		}
		out.Projects = append(out.Projects, Project{slug, usage.Items, backends.Items})
	}
	var collections list[struct{}]
	err = errors.Join(b.get(ctx, "/orgs/"+url.PathEscape(b.Org)+"/gc/activity?limit=20", &collections),
		b.get(ctx, "/instance", &out.Instance))
	out.Collections = len(collections.Items)
	return out, err
}

// Objects lists every file of the projects' shared state caches.
func (b *Bakery) Objects(ctx context.Context) ([]Object, error) {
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

// get reads a path of bakery's API. What this account may not see, or bakery does not hold, leaves into as it was.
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
		res, err := send(ctx, "Bakery", http.MethodGet, root+path, func(r *http.Request) { r.AddCookie(b.session) })
		refused, _ := errors.AsType[refusal](err)
		switch {
		case refused.status == http.StatusUnauthorized && attempt == 0:
			b.session = nil
			continue
		case refused.status == http.StatusForbidden || errors.Is(err, ErrNotFound):
			return nil
		case err != nil:
			return err
		}
		body, err := read("Bakery", res)
		if err != nil {
			return err
		}
		return decode("Bakery", body, into)
	}
}

func (b *Bakery) signIn(ctx context.Context, root string) error {
	res, err := send(ctx, "Bakery", http.MethodPost, root+"/auth/dev-login", func(*http.Request) {})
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
