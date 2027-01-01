// Command serve runs the mock Jenkins and bakery on an address of this machine, for the system tests. Besides the
// written project it holds a run with a build for apple, which goes on until somebody posts to /end.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

func main() {
	upstreams := mock.New(time.Now())
	goesOn := upstreams.Run("group/orchard", "https://git.example/group/orchard.git")
	goesOn.Console.Step(goesOn.Console.Stage(0, "compile (apple)", "bigbox"), mock.Bitbake(true)...)
	mux := http.NewServeMux()
	mux.Handle("/", upstreams)
	mux.HandleFunc("POST /end", func(http.ResponseWriter, *http.Request) { goesOn.End("SUCCESS") })
	server := &http.Server{Addr: os.Args[1], Handler: mux, ReadHeaderTimeout: time.Second}
	log.Fatal(server.ListenAndServe())
}
