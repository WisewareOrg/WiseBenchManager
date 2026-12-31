// Package store keeps the past, so that it outlives what Jenkins cleans up.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// unknownMachine is what the kind of machine goes by where it is not known, and first the page with the newest rows.
	unknownMachine = "-"
	first          = "0"
	// rows is how many a page has.
	rows = 100
)

// ErrUnknown means that nothing of that name is stored.
var ErrUnknown = errors.New("no such thing is known")

//go:embed migrations
var migrations embed.FS

// Key tells one run from every other; Started is in UTC. A job that was made again counts from 1 again.
type Key struct {
	Job     string
	Number  int
	Started time.Time
}

// Run is all that is stored of a run. Project is empty where no source is known, and Ended nil while it goes on.
type Run struct {
	Key
	Project string
	Ended   *time.Time
	State   boundary.PartState
	Commit  *string
	Builds  []boundary.Build
	Tests   []boundary.TestRun
	// Complete says that all that Jenkins had of the run has been read.
	Complete bool
}

// Known is a run that is stored.
type Known struct {
	Key
	Complete bool
}

// Store is the storage.
type Store struct {
	pool    *pgxpool.Pool
	queries *repository.Queries
}

// Open connects to the database at an address and brings its tables up to date. Its errors do not hold the address.
func Open(ctx context.Context, url string) (*Store, error) { return open(ctx, url, migrations) }

// open takes the migrations from the folder of that name in files.
func open(ctx context.Context, url string, files fs.FS) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, errors.New("the address of the database cannot be used")
	}
	err = pool.Ping(ctx)
	if err == nil {
		err = update(pool.Config().ConnConfig, files)
	}
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("the database: %w", err)
	}
	return &Store{pool, repository.New(pool)}, nil
}

// Close ends everything that Open started.
func (s *Store) Close() { s.pool.Close() }

// Known lists every run that is stored.
func (s *Store) Known(ctx context.Context) ([]Known, error) {
	stored, err := s.queries.KnownRuns(ctx)
	out := []Known{}
	for _, r := range stored {
		out = append(out, Known{Key{r.Name, int(r.Number), r.Started.UTC()}, r.Complete})
	}
	return out, err
}

// Load gives what is stored of a run.
func (s *Store) Load(ctx context.Context, run Key) (*Run, error) {
	r, err := s.queries.LoadRun(ctx, repository.LoadRunParams{Job: clean(run.Job), Number: int64(run.Number), Started: run.Started})
	if err != nil {
		return nil, err
	}
	return &Run{Key: run, Project: r.Source, Ended: r.Ended, State: boundary.PartState(r.State), Complete: r.Complete}, nil
}

// Save stores a run in the place of what was stored of it. A run without a project leaves its job the one it has.
func (s *Store) Save(ctx context.Context, run Run) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		job, err := q.SaveJob(ctx, repository.SaveJobParams{Name: clean(run.Job), Source: clean(run.Project), Started: run.Started})
		return errors.Join(err, q.SaveRun(ctx, repository.SaveRunParams{
			Job: job, Number: int64(run.Number), Started: run.Started, Ended: run.Ended, State: string(run.State), Complete: run.Complete,
		}))
	})
}

// Run gives a past run by what it goes by in addresses, or ErrUnknown.
func (s *Store) Run(context.Context, string, string) (*boundary.Run, error) { return nil, ErrUnknown }

// Tests is a page of a project's past test runs on one kind of machine, from the one that before names on, or
// ErrUnknown.
func (s *Store) Tests(context.Context, string, string, string) (*boundary.TestRows, error) {
	return nil, ErrUnknown
}

// Projects lists the projects that have a past run.
func (s *Store) Projects(ctx context.Context) ([]boundary.ProjectEntry, error) {
	stored, err := s.queries.Projects(ctx)
	out := []boundary.ProjectEntry{}
	for _, p := range stored {
		name := p.Project
		if p.Sourced {
			name = nameOf(name)
		}
		out = append(out, boundary.ProjectEntry{
			Project: p.Project, Name: name,
			Machines: []boundary.ProjectMachine{{Machine: unknownMachine, Products: []boundary.Product{}}},
		})
	}
	return out, err
}

// nameOf is the last part of the address of a source, without `.git`.
func nameOf(source string) string {
	source = strings.TrimSuffix(strings.TrimRight(source, "/"), ".git")
	return path.Base(source[strings.LastIndex(source, ":")+1:])
}

// Builds is a page of a project's past builds for one kind of machine, from the one that before names on, or
// ErrUnknown.
func (s *Store) Builds(ctx context.Context, project, machine, before string) (*boundary.BuildRows, error) {
	after, err := place(before)
	if err != nil || machine != unknownMachine {
		return nil, ErrUnknown
	}
	stored, err := s.queries.PastRuns(ctx, repository.PastRunsParams{
		Project: clean(project), Newest: before == first,
		Started: after.Started, Number: int64(after.Number), Job: clean(after.Job), Rows: rows + 1,
	})
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, ErrUnknown
	}
	out := &boundary.BuildRows{Rows: []boundary.BuildRow{}}
	if len(stored) > rows {
		stored = stored[:rows]
		last := stored[rows-1]
		out.Next = new(fmt.Sprintf("%d.%d.%s", last.Started.UnixMilli(), last.Number, last.Name))
	}
	for _, r := range stored {
		out.Rows = append(out.Rows, boundary.BuildRow{
			Job: r.Name, Run: strconv.FormatInt(r.Number, 10), Number: int(r.Number), State: boundary.PartState(r.State),
			StartedAt: r.Started.UnixMilli(), DurationMs: new(r.Ended.Sub(r.Started).Milliseconds()),
			Products: []boundary.Product{}, Failures: []boundary.StepFailure{},
		})
	}
	return out, nil
}

// place reads the run that a page ended with from its `next`: its start, its number and its job.
func place(next string) (Key, error) {
	if next == first {
		return Key{}, nil
	}
	started, rest, _ := strings.Cut(next, ".")
	number, job, _ := strings.Cut(rest, ".")
	at, wrong := strconv.ParseInt(started, 10, 64)
	n, wrongToo := strconv.Atoi(number)
	return Key{job, n, time.UnixMilli(at)}, errors.Join(wrong, wrongToo)
}

// clean replaces what PostgreSQL refuses in a text: a NUL character and broken UTF-8.
func clean(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", "\uFFFD"), "\uFFFD")
}
