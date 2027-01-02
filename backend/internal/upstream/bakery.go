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
	// Public is where people reach it.
	Public string
	Only   []string
	// Transport carries the requests; nil is the default one.
	Transport http.RoundTripper

	mu      sync.Mutex
	session *http.Cookie
}

// object is one file bakery holds.
type object struct {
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

// Space is how much the files of a cache take up.
type Space struct {
	Bytes int64
	// Limit is the most that the cache may hold; nil for no limit.
	Limit *int64
	// Software is the space of each piece of software; nil when the cache holds files and none of them names one.
	Software map[string]int64
}

// Space adds up the files of a cache.
func (b *Bakery) Space(ctx context.Context, of Cache) (Space, error) {
	var settings struct {
		Quota *int64 `json:"quota_bytes"`
	}
	if err := b.get(ctx, b.address(of), &settings); err != nil {
		return Space{}, err
	}
	objects, err := b.objects(ctx, of)
	out := Space{Limit: settings.Quota, Software: map[string]int64{}}
	for _, o := range objects {
		out.Bytes += o.Size
		if software := o.software(); software != "" {
			out.Software[software] += o.Size
		}
	}
	if of.Kind != sstate || len(objects) > 0 && len(out.Software) == 0 {
		out.Software = nil
	}
	return out, err
}

// software is the piece of software that a file holds an output of, by its name, `…/sstate:<software>:…`; empty when that
// names none.
func (o object) software() string {
	_, name, _ := strings.Cut("/"+o.Key, "/sstate:")
	software, _, _ := strings.Cut(name, ":")
	return software
}

func (b *Bakery) address(of Cache) string {
	return "/orgs/" + url.PathEscape(b.Org) + "/projects/" + url.PathEscape(of.Project) + "/backends/" + of.Kind
}

// objects lists every file of a cache.
func (b *Bakery) objects(ctx context.Context, of Cache) ([]object, error) {
	var out []object
	for after := ""; ; {
		var page struct {
			list[object]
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
