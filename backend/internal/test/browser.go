package test

import (
	"bufio"
	"encoding/json"
	"io"
	"iter"
	"net/http"
	"strings"
)

// Arrived is the status and the text of an answer that a browser gets whole.
func Arrived(t T, res *http.Response, err error) (status int, body string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(text)
}

// Messages are what a stream says of each topic, until it ends or its browser leaves.
func Messages(t T, stream io.Reader) iter.Seq2[string, json.RawMessage] {
	return func(yield func(string, json.RawMessage) bool) {
		lines := bufio.NewReader(stream)
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				return
			}
			text, sent := strings.CutPrefix(line, "data: ")
			if !sent {
				continue
			}
			var message struct {
				Topic   string
				Payload json.RawMessage
			}
			if err := json.Unmarshal([]byte(text), &message); err != nil {
				t.Errorf("the stream sends %s: %v", text, err)
			}
			if !yield(message.Topic, message.Payload) {
				return
			}
		}
	}
}
