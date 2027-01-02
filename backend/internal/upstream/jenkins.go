package upstream

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Jenkins is a Jenkins and who reads it.
type Jenkins struct {
	URL, User, Password string
	// Public is where people reach it.
	Public string
	// Transport carries the requests; nil is the default one.
	Transport http.RoundTripper
}

// JobPath is where a job lives under the root of Jenkins.
func JobPath(job string) string {
	path := ""
	for part := range strings.SplitSeq(job, "/") {
		path += "/job/" + url.PathEscape(part)
	}
	return path
}

// Page is where people find a run.
func (j Jenkins) Page(job string, number int) string {
	return fmt.Sprintf("%s%s/%d/", j.Public, JobPath(job), number)
}

func (j Jenkins) address(path string) string { return strings.TrimRight(j.URL, "/") + path }

func (j Jenkins) signed(r *http.Request) { r.SetBasicAuth(j.User, j.Password) }

// JSON reads what Jenkins answers at a path under its root.
func (j Jenkins) JSON(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	return fetch(ctx, j.Transport, "Jenkins", j.address(path), j.signed, into)
}

// Chunk is a part of a run's annotated console, and where to go on.
type Chunk struct {
	HTML string
	Next int64
	More bool
	// State is handed back with the next request, so that Jenkins goes on marking which step wrote each line.
	State string
}

// Console reads a run's annotated console from where the chunk before it stopped.
func (j Jenkins) Console(ctx context.Context, job string, number int, after Chunk) (Chunk, error) {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	const state = "X-ConsoleAnnotator"
	path := fmt.Sprintf("%s/%d/logText/progressiveHtml?start=%d", JobPath(job), number, after.Next)
	res, err := send(ctx, j.Transport, "Jenkins", http.MethodGet, j.address(path), func(r *http.Request) {
		j.signed(r)
		if after.State != "" {
			r.Header.Set(state, after.State)
		}
	})
	if err != nil {
		return Chunk{}, err
	}
	body, err := read("Jenkins", res)
	if err != nil {
		return Chunk{}, err
	}
	next := Chunk{string(body), after.Next, res.Header.Get("X-More-Data") == "true", cmp.Or(res.Header.Get(state), after.State)}
	if size, err := strconv.ParseInt(res.Header.Get("X-Text-Size"), 10, 64); err == nil {
		next.Next = size
	}
	return next, nil
}

// Log opens the whole log of a run as plain text. Jenkins gives no length, so it is -1.
func (j Jenkins) Log(ctx context.Context, job string, number int) (io.ReadCloser, int64, error) {
	return j.open(ctx, fmt.Sprintf("%s/%d/consoleText", JobPath(job), number))
}

// Artifact opens a file a run archived; the length is -1 when Jenkins does not give one.
func (j Jenkins) Artifact(ctx context.Context, job string, number int, path string) (io.ReadCloser, int64, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return j.open(ctx, fmt.Sprintf("%s/%d/artifact/%s", JobPath(job), number, strings.Join(parts, "/")))
}

func (j Jenkins) open(ctx context.Context, path string) (io.ReadCloser, int64, error) {
	res, err := send(ctx, j.Transport, "Jenkins", http.MethodGet, j.address(path), j.signed)
	if err != nil {
		return nil, 0, err
	}
	return res.Body, res.ContentLength, nil
}
