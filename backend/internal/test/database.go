// Package test holds what the tests of several packages need.
package test

import (
	"context"
	"crypto/rand"
	"errors"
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
	Errorf(format string, args ...any)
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
	t.Cleanup(func() { onServer(t, "DROP DATABASE IF EXISTS "+quoted(name)+" WITH (FORCE)") })
	return at.String()
}

// Outdated makes every run in the database at an address one that is to be read again, as an update does that brings a figure
// the runs lack.
func Outdated(t T, address string) {
	t.Helper()
	on(t, address, "UPDATE run SET complete = false")
}

// Lacking takes one table of the database at an address away, until back puts it back.
func Lacking(t T, address, table string) (back func()) {
	t.Helper()
	on(t, address, "ALTER TABLE "+quoted(table)+" RENAME TO lacking")
	return func() {
		t.Helper()
		on(t, address, "ALTER TABLE lacking RENAME TO "+quoted(table))
	}
}

// Rows gives each row of a table of the database at an address, as PostgreSQL writes it.
func Rows(t T, address, table string) []string {
	t.Helper()
	database := connect(t, address)
	found, err := database.Query(context.Background(), "SELECT row::text FROM "+quoted(table)+" AS row")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pgx.CollectRows(found, pgx.RowTo[string])
	if err := errors.Join(err, database.Close(context.Background())); err != nil {
		t.Fatal(err)
	}
	return rows
}

// Troubles are the ways in which a storage fails at once. Each takes the database at an address into one of them; calling
// back puts it right again.
var Troubles = map[string]func(t T, address string) (back func()){"full": Full, "refused": Refused, "gone": Gone}

// Full makes the database at an address refuse every change of a run, as it does when its disk is full.
func Full(t T, address string) (back func()) {
	t.Helper()
	on(t, address, `CREATE FUNCTION full_disk() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN RAISE EXCEPTION 'could not extend file: No space left on device' USING ERRCODE = 'disk_full'; END $$`,
		"CREATE TRIGGER full_disk BEFORE INSERT OR UPDATE ON run EXECUTE FUNCTION full_disk()")
	return func() {
		t.Helper()
		on(t, address, "DROP FUNCTION full_disk CASCADE")
	}
}

// Unfit makes the database at an address refuse what is read of the runs of a job for its data, with a code of PostgreSQL.
func Unfit(t T, address, job, code string) (back func()) {
	t.Helper()
	on(t, address, `CREATE FUNCTION unfit() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN
			IF NEW.complete AND (SELECT name FROM job WHERE id = NEW.job) = '`+job+`' THEN
				RAISE EXCEPTION 'the data does not fit' USING ERRCODE = '`+code+`';
			END IF;
			RETURN NEW;
		END $$`,
		"CREATE TRIGGER unfit BEFORE INSERT OR UPDATE ON run FOR EACH ROW EXECUTE FUNCTION unfit()")
	return func() {
		t.Helper()
		on(t, address, "DROP FUNCTION unfit CASCADE")
	}
}

// Refused makes the database at an address one that can only be read, for every connection to it.
func Refused(t T, address string) (back func()) {
	t.Helper()
	name := nameIn(t, address)
	onServer(t, "ALTER DATABASE "+quoted(name)+" SET default_transaction_read_only = on", endAll(name))
	return func() {
		t.Helper()
		onServer(t, "ALTER DATABASE "+quoted(name)+" RESET default_transaction_read_only", endAll(name))
	}
}

// Locked makes the database at an address hang: every question about one of its tables waits until back is called, or
// the test ends.
func Locked(t T, address string) (back func()) {
	t.Helper()
	holder := connect(t, address)
	back = sync.OnceFunc(func() {
		if err := holder.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	t.Cleanup(back)
	run(t, holder, "BEGIN", `DO $$ BEGIN EXECUTE (
		SELECT 'LOCK TABLE ' || string_agg(format('%I', tablename), ', ') FROM pg_tables WHERE schemaname = 'public'
	); END $$`)
	return back
}

// Gone takes the database at an address away, with every connection to it. Calling back brings it back as it was; the
// end of the test does so too.
func Gone(t T, address string) (back func()) {
	t.Helper()
	name := nameIn(t, address)
	here, away := quoted(name), quoted(name+"_gone")
	// Nobody may connect between the end of the connections and the new name.
	onServer(t, "ALTER DATABASE "+here+" ALLOW_CONNECTIONS false", endAll(name), "ALTER DATABASE "+here+" RENAME TO "+away)
	back = sync.OnceFunc(func() {
		onServer(t, "ALTER DATABASE "+away+" RENAME TO "+here, "ALTER DATABASE "+here+" ALLOW_CONNECTIONS true")
	})
	t.Cleanup(back)
	return back
}

func nameIn(t T, address string) string {
	t.Helper()
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(at.Path, "/")
}

func quoted(name string) string { return pgx.Identifier{name}.Sanitize() }

// endAll ends every connection to a database.
func endAll(name string) string {
	return "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = '" + name + "'"
}

// onServer runs statements on the server that TEST_DB_URL names, each on its own.
func onServer(t T, statements ...string) {
	t.Helper()
	on(t, os.Getenv("TEST_DB_URL"), statements...)
}

// on runs statements in the database at an address, each on its own.
func on(t T, address string, statements ...string) {
	t.Helper()
	database := connect(t, address)
	run(t, database, statements...)
	if err := database.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func connect(t T, address string) *pgx.Conn {
	t.Helper()
	// The pool's settings in the address are none that a single connection knows.
	config, err := pgxpool.ParseConfig(address)
	if err != nil {
		t.Fatal(err)
	}
	database, err := pgx.ConnectConfig(context.Background(), config.ConnConfig)
	if err != nil {
		t.Fatal("the server that TEST_DB_URL names: ", err)
	}
	return database
}

func run(t T, database *pgx.Conn, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := database.Exec(context.Background(), statement); err != nil {
			t.Fatal(statement, ": ", err)
		}
	}
}
