// Package upstream reads Jenkins and bakery. It never writes to either.
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ErrNotFound means the upstream answered that it holds no such thing.
var ErrNotFound = errors.New("not found")

const (
	// answerTime is how long an upstream may take to begin an answer, and readTime to finish one that is not a file.
	answerTime = 8 * time.Second
	readTime   = time.Minute
)

// send returns a successful answer. Its errors can be shown: they name the upstream, never its address or credentials.
// The caller ends the context once it has read the answer.
func send(ctx context.Context, over http.RoundTripper, name, method, address string, prepare func(*http.Request)) (*http.Response, error) {
	ctx, giveUp := context.WithCancelCause(ctx)
	slow := time.AfterFunc(answerTime, func() { giveUp(context.DeadlineExceeded) })
	defer slow.Stop()
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, fmt.Errorf("the address of %s cannot be used", name)
	}
	prepare(req)
	res, err := (&http.Client{Transport: over}).Do(req)
	if err != nil {
		if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%s did not answer in time", name)
		}
		return nil, fmt.Errorf("%s is unreachable", name)
	}
	if res.StatusCode < http.StatusMultipleChoices {
		return res, nil
	}
	err = refusal{name, res.StatusCode}
	if res.StatusCode == http.StatusNotFound {
		err = ErrNotFound
	}
	return nil, errors.Join(err, res.Body.Close())
}

type refusal struct {
	name   string
	status int
}

func (r refusal) Error() string { return fmt.Sprintf("%s answered HTTP %d", r.name, r.status) }

// read takes the whole of an answer.
func read(name string, res *http.Response) ([]byte, error) {
	body, err := io.ReadAll(res.Body)
	if errors.Join(err, res.Body.Close()) != nil {
		return nil, fmt.Errorf("the answer of %s broke off", name)
	}
	return body, nil
}

// fetch reads an answer in JSON.
func fetch(ctx context.Context, over http.RoundTripper, name, address string, prepare func(*http.Request), into any) error {
	res, err := send(ctx, over, name, http.MethodGet, address, prepare)
	if err != nil {
		return err
	}
	body, err := read(name, res)
	if err != nil {
		return err
	}
	if json.Unmarshal(body, into) != nil {
		return fmt.Errorf("%s sent an answer that cannot be read", name)
	}
	return nil
}
