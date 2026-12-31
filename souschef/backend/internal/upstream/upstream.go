// Package upstream reads Jenkins and bakery. It never writes to either.
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound means the upstream answered that it holds no such thing.
var ErrNotFound = errors.New("not found")

var client = &http.Client{Timeout: time.Minute}

// get returns the body of a successful answer. Its errors name the upstream and never its address or credentials.
func get(ctx context.Context, name, address string, prepare func(*http.Request)) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("the address of %s cannot be used", name)
	}
	prepare(req)
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s is unreachable", name)
	}
	if res.StatusCode == http.StatusOK {
		return res.Body, nil
	}
	err = fmt.Errorf("%s answered HTTP %d", name, res.StatusCode)
	if res.StatusCode == http.StatusNotFound {
		err = ErrNotFound
	}
	return nil, errors.Join(err, res.Body.Close())
}

// Jenkins is a Jenkins and who reads it.
type Jenkins struct{ URL, User, Password string }

// StepLog is the console output of one pipeline step.
func (j Jenkins) StepLog(ctx context.Context, job string, number, step int) (string, error) {
	body, err := j.open(ctx, job, number, fmt.Sprintf("execution/node/%d/log/logText/progressiveText?start=0", step))
	if err != nil {
		return "", err
	}
	defer body.Close() //nolint:errcheck // it was read
	text, err := io.ReadAll(body)
	if err != nil {
		return "", errors.New("the answer of Jenkins broke off")
	}
	return string(text), nil
}

// Artifact opens a file a run archived.
func (j Jenkins) Artifact(ctx context.Context, job string, number int, path string) (io.ReadCloser, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return j.open(ctx, job, number, "artifact/"+strings.Join(parts, "/"))
}

func (j Jenkins) open(ctx context.Context, job string, number int, rest string) (io.ReadCloser, error) {
	at := strings.TrimRight(j.URL, "/")
	for part := range strings.SplitSeq(job, "/") {
		at += "/job/" + url.PathEscape(part)
	}
	return get(ctx, "Jenkins", at+"/"+strconv.Itoa(number)+"/"+rest, func(r *http.Request) {
		r.SetBasicAuth(j.User, j.Password)
	})
}

// Bakery is a bakery and the projects to read in it; no projects means all of the organisation's.
type Bakery struct {
	URL, Org string
	Projects []string
}

// Object is one file bakery holds.
type Object struct {
	Key  string `json:"key"`
	Size int64  `json:"size_bytes"`
}

// Objects lists every file of the projects' shared state caches.
func (b Bakery) Objects(ctx context.Context) ([]Object, error) {
	session, err := b.signIn(ctx)
	if err != nil {
		return nil, err
	}
	read := func(path string, into any) error {
		body, err := get(ctx, "Bakery", strings.TrimRight(b.URL, "/")+"/api/v1/orgs/"+url.PathEscape(b.Org)+path,
			func(r *http.Request) { r.AddCookie(session) })
		if err != nil {
			return err
		}
		return errors.Join(json.NewDecoder(body).Decode(into), body.Close())
	}
	projects := b.Projects
	if len(projects) == 0 {
		var all struct {
			Items []struct {
				Slug string `json:"slug"`
			} `json:"items"`
		}
		if err := read("/projects", &all); err != nil {
			return nil, err
		}
		for _, p := range all.Items {
			projects = append(projects, p.Slug)
		}
	}
	var out []Object
	for _, project := range projects {
		after := ""
		for {
			var page struct {
				Items []Object `json:"items"`
				Next  string   `json:"next_cursor"`
			}
			err := read("/projects/"+url.PathEscape(project)+"/backends/sstate/objects?limit=200&after_key="+
				url.QueryEscape(after), &page)
			if errors.Is(err, ErrNotFound) {
				break
			}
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

// signIn uses the no-password account bakery offers when its settings allow one.
func (b Bakery) signIn(ctx context.Context) (*http.Cookie, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(b.URL, "/")+"/api/v1/auth/dev-login", nil)
	if err != nil {
		return nil, errors.New("the address of Bakery cannot be used")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Bakery is unreachable")
	}
	for _, c := range res.Cookies() {
		if c.Name == "bakery_session" {
			return c, res.Body.Close()
		}
	}
	return nil, errors.Join(errors.New("Bakery refused the sign-in"), res.Body.Close())
}
