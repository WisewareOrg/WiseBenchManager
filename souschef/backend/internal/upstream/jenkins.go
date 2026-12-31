package upstream

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Jenkins is a Jenkins and who reads it.
type Jenkins struct{ URL, User, Password string }

// JobPath is where a job lives under the root of Jenkins.
func JobPath(job string) string {
	path := ""
	for part := range strings.SplitSeq(job, "/") {
		path += "/job/" + url.PathEscape(part)
	}
	return path
}

// JobOf is the full name of the job, and the number of the run when there is one, that an address of Jenkins names.
func JobOf(address string) (job string, number int) {
	u, err := url.Parse(address)
	if err != nil {
		return "", 0
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	var names []string
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] != "job" {
			continue
		}
		i++
		if name, err := url.PathUnescape(parts[i]); err == nil {
			names = append(names, name)
		}
	}
	if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil && len(parts) > 1 && parts[len(parts)-2] != "job" {
		number = n
	}
	return strings.Join(names, "/"), number
}

func (j Jenkins) get(ctx context.Context, path string, headers http.Header) (*http.Response, error) {
	return send(ctx, "Jenkins", http.MethodGet, strings.TrimRight(j.URL, "/")+path, func(r *http.Request) {
		if headers != nil {
			r.Header = headers
		}
		r.SetBasicAuth(j.User, j.Password)
	})
}

// JSON reads what Jenkins answers at a path under its root.
func (j Jenkins) JSON(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	res, err := j.get(ctx, path, nil)
	if err != nil {
		return err
	}
	body, err := read("Jenkins", res)
	if err != nil {
		return err
	}
	return decode("Jenkins", body, into)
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
	headers := http.Header{}
	if after.State != "" {
		headers.Set(state, after.State)
	}
	path := fmt.Sprintf("%s/%d/logText/progressiveHtml?start=%d", JobPath(job), number, after.Next)
	res, err := j.get(ctx, path, headers)
	if err != nil {
		return Chunk{}, err
	}
	body, err := read("Jenkins", res)
	if err != nil {
		return Chunk{}, err
	}
	next := Chunk{string(body), after.Next, res.Header.Get("X-More-Data") == "true", after.State}
	if size, err := strconv.ParseInt(res.Header.Get("X-Text-Size"), 10, 64); err == nil {
		next.Next = size
	}
	if s := res.Header.Get(state); s != "" {
		next.State = s
	}
	return next, nil
}

// StepLog is the console output of one pipeline step.
func (j Jenkins) StepLog(ctx context.Context, job string, number, step int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	res, err := j.get(ctx,
		fmt.Sprintf("%s/%d/execution/node/%d/log/logText/progressiveText?start=0", JobPath(job), number, step), nil)
	if err != nil {
		return "", err
	}
	body, err := read("Jenkins", res)
	return string(body), err
}

// Artifact opens a file a run archived; the length is -1 when Jenkins does not give one.
func (j Jenkins) Artifact(ctx context.Context, job string, number int, path string) (io.ReadCloser, int64, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	res, err := j.get(ctx, fmt.Sprintf("%s/%d/artifact/%s", JobPath(job), number, strings.Join(parts, "/")), nil)
	if err != nil {
		return nil, 0, err
	}
	return res.Body, res.ContentLength, nil
}
