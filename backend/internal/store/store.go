// Package store keeps the past, so that it outlives what Jenkins cleans up.
package store

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// ErrUnknown means that nothing of that name is stored.
var ErrUnknown = errors.New("Souschef knows no such thing")

var errNotWritten = errors.New("the storage is not written yet")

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
	// Complete says that all that Jenkins had of the run has been read.
	Complete bool
}

// Known is a run that is stored.
type Known struct {
	Key
	Complete bool
}

// Store is the storage.
type Store struct{}

// Open connects to the database at an address and brings its tables up to date.
func Open(ctx context.Context, url string) (*Store, error) {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	return open(ctx, url, files)
}

func open(context.Context, string, fs.FS) (*Store, error) { return nil, errNotWritten }

// Close ends everything that Open started.
func (s *Store) Close() {}

// Known lists every run that is stored.
func (s *Store) Known(context.Context) ([]Known, error) { return nil, errNotWritten }

// Load gives what is stored of a run, or ErrUnknown.
func (s *Store) Load(context.Context, Key) (*Run, error) { return nil, errNotWritten }

// Save stores a run in the place of what was stored of it.
func (s *Store) Save(context.Context, Run) error { return errNotWritten }

// Projects lists the projects that have a past run.
func (s *Store) Projects(context.Context) ([]boundary.ProjectEntry, error) { return nil, errNotWritten }

// Builds is a page of a project's past builds for one kind of machine.
func (s *Store) Builds(_ context.Context, _, _, _ string) (*boundary.BuildRows, error) {
	return nil, errNotWritten
}
