package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const orchard = "https://git.example/group/orchard.git"

// shelf is a Store on a database of its own, which is at an address.
type shelf struct {
	t  *testing.T
	at string
	*Store
}

func newShelf(t *testing.T) *shelf {
	t.Helper()
	at := test.Database(t)
	s, err := Open(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &shelf{t, at, s}
}

func (s *shelf) hold(runs ...Run) {
	s.t.Helper()
	for _, r := range runs {
		if err := s.Save(s.t.Context(), r); err != nil {
			s.t.Fatal(err)
		}
	}
}

// answers is what a Store says of the past.
func answers(t *testing.T, s *Store) string {
	t.Helper()
	projects, err := s.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	builds, err := s.Builds(t.Context(), orchard, "-", "0")
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal([]any{projects, builds})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// holding is a shelf with two past runs, and its answers.
func holding(t *testing.T) (s *shelf, before string) {
	t.Helper()
	s = newShelf(t)
	started := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for n, state := range []boundary.PartState{boundary.PartStatePassed, boundary.PartStateFailed} {
		at := started.Add(time.Duration(n) * time.Hour)
		s.hold(Run{Key: Key{"apple", n + 1, at}, Project: orchard, Ended: new(at.Add(time.Minute)), State: state, Complete: true})
	}
	return s, answers(t, s.Store)
}

// newer are the migrations of a newer Souschef, which has one more, and the number of that one.
func newer(t *testing.T, sql string) (files fs.FS, number int) {
	t.Helper()
	shipped, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil || len(shipped) == 0 {
		t.Fatalf("there are no migrations: %v", err)
	}
	number = len(shipped) + 1
	all := fstest.MapFS{fmt.Sprintf("migrations/%06d_next.up.sql", number): {Data: []byte(sql)}}
	for _, name := range shipped {
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		all[name] = &fstest.MapFile{Data: body}
	}
	return all, number
}

func TestAnUpdateKeepsTheFigures(t *testing.T) {
	s, before := holding(t)
	files, _ := newer(t, "CREATE TABLE next (id bigint);")

	updated, err := open(t.Context(), s.at, files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(updated.Close)

	if after := answers(t, updated); after != before {
		t.Errorf("after the update:\n got %s\nwant %s", after, before)
	}
	if older, err := Open(t.Context(), s.at); err == nil {
		older.Close()
		t.Error("an older Souschef starts on the database of a newer one")
	}
}

func TestAnUpdateThatFailsHalfwayCostsNoFigure(t *testing.T) {
	s, before := holding(t)
	files, number := newer(t, "CREATE TABLE next (id bigint); SELECT 1 / 0;")

	_, failed := open(t.Context(), s.at, files)
	_, refused := Open(t.Context(), s.at)
	repair(t, s.at, number-1)
	repaired, err := Open(t.Context(), s.at)
	if err != nil {
		t.Fatalf("after the repair: %v", err)
	}
	t.Cleanup(repaired.Close)

	if failed == nil || !strings.Contains(failed.Error(), "division by zero") {
		t.Errorf("the update gives %v, want the migration's own error", failed)
	}
	if refused == nil || !regexp.MustCompile(fmt.Sprintf(`\b%d\b`, number)).MatchString(refused.Error()) {
		t.Errorf("the next start gives %v, want a refusal that names migration %d", refused, number)
	}
	if after := answers(t, repaired); after != before {
		t.Errorf("after the repair:\n got %s\nwant %s", after, before)
	}
}

// repair does what the README says after a migration that was cut off or failed: it sets the number of the last one that
// is whole.
func repair(t *testing.T, at string, whole int) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(t.Context(), "UPDATE schema_migrations SET version = $1, dirty = false", whole); err != nil {
		t.Fatal(err)
	}
}

var errMock = errors.New("the mock connection fails")

// mockConnection fails when it is asked, when a row is read, or at the end of the rows.
type mockConnection struct{ asked, read bool }

func (c mockConnection) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errMock
}

func (c mockConnection) Query(context.Context, string, ...any) (pgx.Rows, error) {
	if c.asked {
		return nil, errMock
	}
	return mockRows{read: c.read}, nil
}

func (c mockConnection) QueryRow(context.Context, string, ...any) pgx.Row { return mockRows{} }

// mockRows has a row that cannot be read, or none and an error at the end.
type mockRows struct {
	pgx.Rows
	read bool
}

func (r mockRows) Next() bool        { return r.read }
func (r mockRows) Scan(...any) error { return errMock }
func (r mockRows) Err() error {
	if r.read {
		return nil
	}
	return errMock
}
func (r mockRows) Close() {}

func TestEveryQueryGivesItsErrorBack(t *testing.T) {
	for name, fails := range map[string]mockConnection{
		"when it is asked":       {asked: true},
		"when a row is read":     {read: true},
		"at the end of the rows": {},
	} {
		t.Run(name, func(t *testing.T) {
			queries := reflect.ValueOf(repository.New(fails))
			called := 0
			for method, of := range queries.Methods() {
				kind := of.Type()
				if kind.NumOut() == 0 || kind.Out(kind.NumOut()-1) != reflect.TypeFor[error]() {
					continue // WithTx, which asks nothing
				}
				in := []reflect.Value{reflect.ValueOf(t.Context())}
				for i := 1; i < kind.NumIn(); i++ {
					in = append(in, reflect.Zero(kind.In(i)))
				}

				out := of.Call(in)

				called++
				if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, errMock) {
					t.Errorf("%s gives %v, want the error of the connection", method.Name, err)
				}
			}
			if called == 0 {
				t.Error("there is no query")
			}
		})
	}
}
