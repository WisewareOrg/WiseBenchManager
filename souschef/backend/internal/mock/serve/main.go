// Command serve runs the mock Jenkins and bakery on an address of this machine, for the check that opens every page.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
)

func main() {
	server := &http.Server{Addr: os.Args[1], Handler: mock.New(time.Now()), ReadHeaderTimeout: time.Second}
	log.Fatal(server.ListenAndServe())
}
