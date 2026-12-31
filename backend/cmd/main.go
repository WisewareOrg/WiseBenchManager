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
	"sync"
	"syscall"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/builds"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/signin"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/web"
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

// serve answers on an address until the context ends.
func serve(ctx context.Context, env func(string) string, listen, pages string) error {
	handler, stop, err := assemble(ctx, env, pages, http.DefaultTransport)
	if err != nil {
		return err
	}
	defer stop()
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// The streams end with the program.
		BaseContext: func(net.Listener) context.Context { return ctx },
		Addr:        listen,
	}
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

// assemble puts the whole server together from its settings, with the folder of the built pages, and starts reading
// Jenkins and bakery. All that it asks goes over the transport. What it gives beside the server closes it.
func assemble(ctx context.Context, env func(string) string, pages string, over http.RoundTripper) (http.Handler, func(), error) {
	needed := []string{"JENKINS_URL", "JENKINS_USER", "JENKINS_PASSWORD", "DB_URL"}
	if env("BAKERY_URL") != "" {
		needed = append(needed, "BAKERY_ORG")
	}
	for _, name := range needed {
		if env(name) == "" {
			return nil, nil, errors.New(name + " is not set")
		}
	}
	guard, err := signin.New(env, over)
	if err != nil {
		return nil, nil, err
	}
	past, err := store.Open(ctx, env("DB_URL"))
	if err != nil {
		return nil, nil, err
	}
	jenkins := upstream.Jenkins{URL: env("JENKINS_URL"), User: env("JENKINS_USER"), Password: env("JENKINS_PASSWORD"), Transport: over}
	links := live.Links{Jenkins: cmp.Or(env("JENKINS_PUBLIC_URL"), jenkins.URL)}
	var bakery *upstream.Bakery
	if at := env("BAKERY_URL"); at != "" {
		only := strings.FieldsFunc(env("BAKERY_PROJECTS"), func(r rune) bool { return r == ',' || r == ' ' })
		bakery = &upstream.Bakery{URL: at, Org: env("BAKERY_ORG"), Only: only, Transport: over}
		links.Bakery = cmp.Or(env("BAKERY_PUBLIC_URL"), at)
	}
	all := live.New(jenkins, bakery, links)
	keeper := builds.New(all.Finished, jenkins, env("SOUSCHEF_RECORDS_DIR"))
	answers := web.Server{Live: all, Builds: keeper, Space: &builds.Scale{Objects: bakery.Objects}, Jenkins: jenkins, Past: past, Pages: pages}
	ctx, cancel := context.WithCancel(ctx)
	var loops sync.WaitGroup
	loops.Go(func() { all.Run(ctx) })
	loops.Go(func() { live.NewIntake(jenkins, past).Run(ctx) })
	loops.Go(func() {
		all.First(ctx)
		live.Every(ctx, builds.Period, keeper.Refresh)
	})
	return guard.Guard(answers.Handler()), func() {
		cancel()
		loops.Wait()
		past.Close()
	}, nil
}
