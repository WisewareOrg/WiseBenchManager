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

// Cache names a build cache: what bakery keeps of one kind for a project.
type Cache struct{ Project, Kind string }

// sstate is the kind of cache that holds what builds made, and downloads the one of the sources they fetched. Bakery has
// other kinds, which no build of BitBake fills or which hold no outputs.
const (
	sstate    = "sstate"
	downloads = "downloads"
)

type list[T any] struct {
	Items []T `json:"items"`
}

// Caches lists the build caches of the projects to read; no bakery has none.
func (b *Bakery) Caches(ctx context.Context) ([]Cache, error) {
	if b == nil {
		return nil, nil
	}
	var all list[struct {
		Slug  string   `json:"slug"`
		Kinds []string `json:"backends"`
	}]
	if err := b.get(ctx, "/orgs/"+url.PathEscape(b.Org)+"/projects", &all); err != nil {
		if errors.Is(err, ErrNotFound) {
			err = errors.New("Bakery has no organisation " + b.Org)
		}
		return nil, err
	}
	var out []Cache
	for _, p := range all.Items {
		for _, kind := range p.Kinds {
			if (kind == sstate || kind == downloads) && (len(b.Only) == 0 || slices.Contains(b.Only, p.Slug)) {
				out = append(out, Cache{p.Slug, kind})
			}
		}
	}
	return out, nil
}

// Space gives the bytes that the files of a cache take up together, and the most that it may hold; nil for no limit.
func (b *Bakery) Space(ctx context.Context, of Cache) (bytes int64, limit *int64, err error) {
	var settings struct {
		Quota *int64 `json:"quota_bytes"`
	}
	if err := b.get(ctx, b.address(of), &settings); err != nil {
		return 0, nil, err
	}
	objects, err := b.objects(ctx, of)
	for _, o := range objects {
		bytes += o.Size
	}
	return bytes, settings.Quota, err
}

// Objects lists every file of the projects' shared state caches; no bakery holds none.
func (b *Bakery) Objects(ctx context.Context) ([]Object, error) {
	if b == nil {
		return nil, ErrNotFound
	}
	caches, err := b.Caches(ctx)
	if err != nil {
		return nil, err
	}
	var out []Object
	for _, c := range caches {
		if c.Kind != sstate {
			continue
		}
		objects, err := b.objects(ctx, c)
		if err != nil {
			return nil, err
		}
		out = append(out, objects...)
	}
	return out, nil
}

func (b *Bakery) address(of Cache) string {
	return "/orgs/" + url.PathEscape(b.Org) + "/projects/" + url.PathEscape(of.Project) + "/backends/" + of.Kind
}

// objects lists every file of a cache.
func (b *Bakery) objects(ctx context.Context, of Cache) ([]Object, error) {
	var out []Object
	for after := ""; ; {
		var page struct {
			list[Object]
			Next string `json:"next_cursor"`
		}
		if err := b.get(ctx, b.address(of)+"/objects?limit=200&after_key="+url.QueryEscape(after), &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.Next == "" || page.Next == after {
			return out, nil
		}
		after = page.Next
	}
}

// get reads a path of bakery's API, signing in first when there is no session or bakery no longer takes it.
func (b *Bakery) get(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	root := strings.TrimRight(b.URL, "/") + "/api/v1"
	var before *http.Cookie
	for {
		session, err := b.signIn(ctx, root, before)
		if err != nil {
			return err
		}
		err = fetch(ctx, b.Transport, "Bakery", root+path, func(r *http.Request) { r.AddCookie(session) }, into)
		refused, _ := errors.AsType[refusal](err)
		if refused.status != http.StatusUnauthorized || before != nil {
			return err
		}
		before = session
	}
}

// signIn gives the session there is, or a new one in the place of none or of the one that bakery refused.
func (b *Bakery) signIn(ctx context.Context, root string, refused *http.Cookie) (*http.Cookie, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session != refused {
		return b.session, nil
	}
	res, err := send(ctx, b.Transport, "Bakery", http.MethodPost, root+"/auth/dev-login", func(*http.Request) {})
	if err != nil {
		return nil, err
	}
	for _, c := range res.Cookies() {
		if c.Name == "bakery_session" {
			b.session = c
			return c, res.Body.Close()
		}
	}
	return nil, errors.Join(errors.New("Bakery refused the sign-in"), res.Body.Close())
}
