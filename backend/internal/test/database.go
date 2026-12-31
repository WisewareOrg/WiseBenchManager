// Package test holds what the tests of several packages need.
package test

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// T is what the helpers use of a testing.T, which only a test file may import.
type T interface {
	Helper()
	Fatal(args ...any)
	Cleanup(do func())
}

const noServer = `TEST_DB_URL is not set. These tests need a PostgreSQL server:

  docker run -d --name souschef-test-db -p 127.0.0.1:5433:5432 -e POSTGRES_HOST_AUTH_METHOD=trust postgres:18-alpine
  export TEST_DB_URL='postgres://postgres@127.0.0.1:5433/postgres?sslmode=disable&pool_max_conns=4'`

// Database makes an empty database on the server that TEST_DB_URL names and gives its address. It is dropped when the
// test ends.
func Database(t T) string {
	t.Helper()
	server := os.Getenv("TEST_DB_URL")
	if server == "" {
		t.Fatal(noServer)
	}
	at, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	name := "souschef_" + strings.ToLower(rand.Text())
	at.Path = "/" + name
	onServer(t, "CREATE DATABASE "+quoted(name))
	t.Cleanup(func() { onServer(t, "DROP DATABASE "+quoted(name)+" WITH (FORCE)") })
	return at.String()
}

// Gone takes the database at an address away, with every connection to it. Calling back brings it back as it was; the
// end of the test does so too.
func Gone(t T, address string) (back func()) {
	t.Helper()
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(at.Path, "/")
	here, away := quoted(name), quoted(name+"_gone")
	// Nobody may connect between the end of the connections and the new name.
	onServer(t, "ALTER DATABASE "+here+" ALLOW_CONNECTIONS false",
		"SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = '"+name+"'",
		"ALTER DATABASE "+here+" RENAME TO "+away)
	back = sync.OnceFunc(func() {
		onServer(t, "ALTER DATABASE "+away+" RENAME TO "+here, "ALTER DATABASE "+here+" ALLOW_CONNECTIONS true")
	})
	t.Cleanup(back)
	return back
}

func quoted(name string) string { return pgx.Identifier{name}.Sanitize() }

// onServer runs statements on the server that TEST_DB_URL names, each on its own.
func onServer(t T, statements ...string) {
	t.Helper()
	// The pool's settings in the address are none that a single connection knows.
	config, err := pgxpool.ParseConfig(os.Getenv("TEST_DB_URL"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	server, err := pgx.ConnectConfig(ctx, config.ConnConfig)
	if err != nil {
		t.Fatal("the server that TEST_DB_URL names: ", err)
	}
	for _, statement := range statements {
		if _, err := server.Exec(ctx, statement); err != nil {
			t.Fatal(statement, ": ", err)
		}
	}
	if err := server.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
