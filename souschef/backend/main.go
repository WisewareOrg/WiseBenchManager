// Souschef's server: it reads Jenkins and bakery and serves the pages that show what the builds and board tests did.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/signin"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/web"
)

// exit is replaced by a test, so that main can end without the test.
var exit = os.Exit

func main() { exit(run(os.Args[1:])) }

// run is the program with its arguments; it gives the exit status.
func run(args []string) int {
	flags := flag.NewFlagSet("souschef", flag.ContinueOnError)
	listen := flags.String("listen", "127.0.0.1:18090", "address to listen on")
	pages := flags.String("pages", "build", "folder of the built pages")
	if flags.Parse(args) != nil {
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, os.Getenv, *listen, *pages); err != nil {
		log.Print(err)
		return 1
	}
	return 0
}

// serve reads the settings, starts reading Jenkins and bakery, and answers until the context ends.
func serve(ctx context.Context, env func(string) string, listen, pages string) error {
	needed := []string{"JENKINS_URL", "JENKINS_USER", "JENKINS_PASSWORD"}
	if env("BAKERY_URL") != "" {
		needed = append(needed, "BAKERY_ORG")
	}
	for _, name := range needed {
		if env(name) == "" {
			return errors.New(name + " is not set")
		}
	}
	guard, err := signin.New(env)
	if err != nil {
		return err
	}
	jenkins := upstream.Jenkins{URL: env("JENKINS_URL"), User: env("JENKINS_USER"), Password: env("JENKINS_PASSWORD")}
	links := live.Links{Jenkins: cmp.Or(env("JENKINS_PUBLIC_URL"), jenkins.URL)}
	var bakery *upstream.Bakery
	if at := env("BAKERY_URL"); at != "" {
		only := strings.FieldsFunc(env("BAKERY_PROJECTS"), func(r rune) bool { return r == ',' || r == ' ' })
		bakery = &upstream.Bakery{URL: at, Org: env("BAKERY_ORG"), Only: only}
		links.Bakery = cmp.Or(env("BAKERY_PUBLIC_URL"), at)
	}
	all := live.New(jenkins, bakery, links)
	keeper := builds.New(all.Finished, jenkins, env("SOUSCHEF_RECORDS_DIR"))
	answers := web.Server{Live: all, Builds: keeper, Space: &builds.Scale{Objects: bakery.Objects}, Jenkins: jenkins, Pages: pages}
	server := &http.Server{
		Handler:           guard.Guard(answers.Handler()),
		ReadHeaderTimeout: 10 * time.Second,
		// The streams end with the program.
		BaseContext: func(net.Listener) context.Context { return ctx },
		Addr:        listen,
	}
	go all.Run(ctx)
	go func() {
		all.First(ctx)
		live.Every(ctx, builds.Period, keeper.Refresh)
	}()
	log.Print("listening on ", listen)
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		return server.Close()
	}
}
