// Command serve runs the mock Jenkins and bakery on an address of this machine, for the system tests. Besides the
// written project it holds a run with a build for apple, which goes on until somebody posts to /end, and run 1 of the
// job market, whose log and files hold scripts.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// files are of the kinds in which a browser runs a script; each script says which file it is of.
var files = map[string]string{
	"report.html":  `<!doctype html><script>alert("report.html")</script>`,
	"report.xhtml": `<html xmlns="http://www.w3.org/1999/xhtml"><script>alert("report.xhtml")</script></html>`,
	"report.xml":   `<r><script xmlns="http://www.w3.org/1999/xhtml">alert("report.xml")</script></r>`,
	"picture.svg":  `<svg xmlns="http://www.w3.org/2000/svg"><script>alert("picture.svg")</script></svg>`,
	"notes.txt":    `<!doctype html><script>alert("notes.txt")</script>`,
	"no-ending":    `<!doctype html><script>alert("no-ending")</script>`,
}

func main() {
	upstreams := mock.New(time.Now())
	goesOn := upstreams.Run("group/orchard", "https://git.example/group/orchard.git")
	goesOn.Console.Step(goesOn.Console.Stage(0, "compile (apple)", "bigbox"), mock.Bitbake(true)...)
	scripts := upstreams.Past("market", "https://git.example/group/market.git", time.Now().Add(-5*time.Hour))
	scripts.Console.Step(scripts.Console.Stage(0, "compile", "bigbox"), "<!doctype html><script>alert('the log')</script>")
	for path, body := range files {
		scripts.Keep(path, []byte(body))
	}
	scripts.End("SUCCESS")
	mux := http.NewServeMux()
	mux.Handle("/", upstreams)
	mux.HandleFunc("POST /end", func(http.ResponseWriter, *http.Request) { goesOn.End("SUCCESS") })
	server := &http.Server{Addr: os.Args[1], Handler: mux, ReadHeaderTimeout: time.Second}
	log.Fatal(server.ListenAndServe())
}
