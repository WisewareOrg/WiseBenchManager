package main

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// stock gives the outside something of every kind that Souschef can be asked for.
func (h *house) stock() {
	h.t.Helper()
	h.mock.Cache("orchard", "sstate").Put("first", 100)
	h.mock.Whole("apple", orchard)
	h.mock.Bakes("pear", orchard).TestsOn("rig1")
}

// stocked starts Souschef over that, and gives every address that there is.
func (h *house) stocked() []string {
	h.t.Helper()
	h.stock()
	h.start()
	h.wait()
	return h.everything(runAt("pear", "1"))
}

// chosen are the places in an address, by the pieces between its slashes, where whoever asks chooses a name.
func chosen(t *testing.T, address string) []int {
	t.Helper()
	contract, err := os.ReadFile("../../boundary/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pieces := strings.Split(address, "/")
	if len(pieces) > 4 && pieces[1] == "download" {
		out := []int{}
		for i := range pieces[2:] {
			out = append(out, i+2)
		}
		return out
	}
	var patterns []string
	for _, path := range regexp.MustCompile(`(?m)^  (/\S+):$`).FindAllSubmatch(contract, -1) {
		patterns = append(patterns, string(path[1]))
	}
	for _, pattern := range patterns {
		of := strings.Split(pattern, "/")
		if len(of) != len(pieces) {
			continue
		}
		var out []int
		fits := true
		for i, piece := range of {
			if strings.HasPrefix(piece, "{") {
				out = append(out, i)
				continue
			}
			fits = fits && piece == pieces[i]
		}
		if fits {
			return out
		}
	}
	return nil
}

// reaching are names made to reach further than the one that they are made of, each as it stands in an address.
func reaching(name string) []string {
	out := []string{"../../../../../../jenkins/computer/api/json", "../../../../../../etc/passwd"}
	for _, encoded := range []string{
		name + "' OR '1'='1", name + "'; DROP TABLE run; --", name + `" OR "1"="1`, "%", strings.Repeat("_", len(name)), name + "\x00",
		"../../../computer/api/json", name + "/../../../computer/api/json", name + "/api/json", name + "?tree=*", name + "#", "/etc/passwd",
		name + strings.Repeat("a", 10_000),
	} {
		out = append(out, url.PathEscape(encoded))
	}
	return out
}

func TestANameMadeToReachFurtherGivesNothing(t *testing.T) {
	inHouse(t, func(h *house) {
		tried := 0
		addresses := h.stocked()
		known := map[string]string{}
		for _, address := range addresses {
			_, known[address] = h.get(address)
		}
		asked := h.mock.Asked("/jenkins") + h.mock.Asked("/bakery")

		for _, address := range addresses {
			pieces := strings.Split(address, "/")
			for _, i := range chosen(t, address) {
				name, err := url.PathUnescape(pieces[i])
				if err != nil {
					t.Fatal(err)
				}
				with := func(made string) string {
					return strings.Join(slices.Concat(pieces[:i], []string{made}, pieces[i+1:]), "/")
				}
				// Of some things that nobody knows an empty list is given.
				_, nothing := h.get(with("nobody"))
				if nothing == known[address] {
					t.Fatalf("%s gives the same for a name that nobody knows: %s", address, nothing)
				}
				for _, made := range reaching(name) {
					tried++
					if status, body := h.get(with(made)); status < http.StatusBadRequest && body != "the pages" && body != nothing {
						t.Errorf("%.200s gives %d %.200s", with(made), status, body)
					}
				}
			}
		}

		if tried < len(addresses) {
			t.Fatalf("%d names are tried at %d addresses", tried, len(addresses))
		}
		same(t, "how often Jenkins and bakery were asked for them", h.mock.Asked("/jenkins")+h.mock.Asked("/bakery"), asked)
		for _, address := range addresses {
			same(t, address+" afterwards", h.status(address), http.StatusOK)
		}
	})
}

func TestATopicMadeToReachFurtherSaysNothing(t *testing.T) {
	inHouse(t, func(h *house) {
		h.stocked()
		topics := []string{"run:apple/1"}
		for _, made := range reaching("apple") {
			name, err := url.PathUnescape(made)
			if err != nil {
				t.Fatal(err)
			}
			topics = append(topics, "run:"+name+"/1", "run:apple/1"+name, name)
		}

		s := h.watch(topics...)
		h.wait()

		if said := s.raw(topics[0]); !strings.Contains(said, `"apple"`) {
			t.Fatalf("the stream says %q of a run that is recorded", said)
		}
		for _, topic := range topics[1:] {
			same(t, topic, s.raw(topic), "null")
		}
	})
}

// A browser lets another website read an answer only where the answer allows it.
func TestNoAnswerAllowsAnotherWebsiteToReadIt(t *testing.T) {
	inHouse(t, func(h *house) {
		addresses := append(h.stocked(), "/api/live?t=status")
		for origin, site := range map[string]string{"http://souschef.example.com:8080": "same-site", "https://elsewhere.example": "cross-site"} {
			for _, address := range addresses {
				ctx, leave := context.WithCancel(h.t.Context())
				request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.at+address, nil)
				if err != nil {
					t.Fatal(err)
				}
				request.Header.Set("Origin", origin)
				request.Header.Set("Sec-Fetch-Site", site)

				res, err := h.browser.Do(request)

				if err != nil {
					t.Fatal(err)
				}
				for header := range res.Header {
					if strings.HasPrefix(header, "Access-Control-") {
						t.Errorf("%s answers %s with %s: %s", address, origin, header, res.Header.Get(header))
					}
				}
				leave()
				res.Body.Close() //nolint:errcheck,gosec // only its headers count
			}
		}
	})
}
