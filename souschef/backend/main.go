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
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/steps"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/web"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18090", "address to listen on")
	pages := flag.String("pages", "build", "folder of the built pages")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, os.Getenv, *listen, *pages); err != nil {
		log.Fatal(err)
	}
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
	jenkins := upstream.Jenkins{URL: env("JENKINS_URL"), User: env("JENKINS_USER"), Password: env("JENKINS_PASSWORD")}
	links := live.Links{Jenkins: cmp.Or(env("JENKINS_PUBLIC_URL"), jenkins.URL)}
	space := &builds.Scale{Objects: func(context.Context) ([]upstream.Object, error) { return nil, live.ErrUnknown }}
	var bakery *upstream.Bakery
	if at := env("BAKERY_URL"); at != "" {
		only := strings.FieldsFunc(env("BAKERY_PROJECTS"), func(r rune) bool { return r == ',' || r == ' ' })
		bakery = &upstream.Bakery{URL: at, Org: env("BAKERY_ORG"), Only: only}
		links.Bakery = cmp.Or(env("BAKERY_PUBLIC_URL"), at)
		space.Objects = bakery.Objects
	}
	all := live.New(jenkins, bakery, links)
	keeper := builds.New(finished(all), jenkins, env("SOUSCHEF_RECORDS_DIR"))
	server := &http.Server{
		Handler:           web.Server{Live: all, Builds: keeper, Space: space, Jenkins: jenkins, Pages: pages}.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// The streams end with the program.
		BaseContext: func(net.Listener) context.Context { return ctx },
		Addr:        listen,
	}
	go all.Run(ctx)
	go keeper.Run(ctx)
	context.AfterFunc(ctx, func() {
		if err := server.Close(); err != nil {
			log.Print(err)
		}
	})
	log.Print("listening on ", listen)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// finished lists the builds that are over, once Jenkins has been read.
func finished(all *live.Live) func(context.Context) []builds.Build {
	return func(ctx context.Context) []builds.Build {
		all.First(ctx)
		var out []builds.Build
		for _, b := range all.Topic("core").(live.Snapshot).Builds {
			if b.State != steps.StateRunning {
				out = append(out, builds.Build{
					Job: b.Job, Number: b.Number, Board: cmp.Or(*cmp.Or(b.Board, new("")), live.NoBoard), Steps: b.Steps,
					Commit: b.Commit, Running: b.RunRunning,
				})
			}
		}
		return out
	}
}
