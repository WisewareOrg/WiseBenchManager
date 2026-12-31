// Souschef's server. It answers what the pages ask about a build's own records and the caches, and passes everything
// else to the server the pages still come from.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18095", "address to listen on")
	flag.Parse()
	handler, err := serve(context.Background(), os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}

// serve builds the routes from the settings and starts reading.
func serve(ctx context.Context, env func(string) string) (http.Handler, error) {
	for _, name := range []string{"JENKINS_URL", "JENKINS_USER", "JENKINS_PASSWORD", "SOUSCHEF_PAGES_URL"} {
		if env(name) == "" {
			return nil, errors.New(name + " is not set")
		}
	}
	pages, err := url.Parse(env("SOUSCHEF_PAGES_URL"))
	if err != nil {
		return nil, errors.New("SOUSCHEF_PAGES_URL is not an address")
	}
	jenkins := upstream.Jenkins{URL: env("JENKINS_URL"), User: env("JENKINS_USER"), Password: env("JENKINS_PASSWORD")}
	keeper := builds.New(builds.Listed(pages), jenkins, env("SOUSCHEF_RECORDS_DIR"))
	go keeper.Run(ctx)
	bakery := upstream.Bakery{
		URL: env("BAKERY_URL"), Org: env("BAKERY_ORG"),
		Projects: strings.FieldsFunc(env("BAKERY_PROJECTS"), func(r rune) bool { return r == ',' || r == ' ' }),
	}
	scale := &builds.Scale{Objects: bakery.Objects}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/builds/{job}/{number}/{board}/record", func(w http.ResponseWriter, r *http.Request) {
		number, err := strconv.Atoi(r.PathValue("number"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		answer(w, keeper.Of(r.PathValue("job"), number, r.PathValue("board")))
	})
	mux.HandleFunc("GET /api/caches/missing", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, keeper.Missing())
	})
	mux.HandleFunc("GET /api/caches/space", func(w http.ResponseWriter, r *http.Request) {
		space, err := scale.Weigh(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		answer(w, space)
	})
	mux.Handle("/", httputil.NewSingleHostReverseProxy(pages))
	return mux, nil
}

func answer(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Print(cmp.Or(errors.Unwrap(err), err))
	}
}
