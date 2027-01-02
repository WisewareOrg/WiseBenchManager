// Package store keeps the past, so that it outlives what Jenkins cleans up.
package store

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// keepTime is how long it may take to save a run, or to load one before that, and wholeTime how long to save one that
	// is complete: only such a run brings signatures, which are large.
	keepTime  = 2 * time.Second
	wholeTime = 8 * time.Second
	// askTime is how long a question about the past may take.
	askTime = 10 * time.Second
	// diskFull is PostgreSQL's code for a disk without room.
	diskFull = "53100"
)

// ErrUnknown means that nothing of that name is stored.
var ErrUnknown = errors.New("no such thing is known")

// RefusedError means that the storage refuses a run for its data, as it would every time.
type RefusedError struct {
	Key
	reason error
}

// Error names the run, and says what the database said.
func (e *RefusedError) Error() string { return fmt.Sprintf("%s: %s", e.says(), e.reason) }

func (e *RefusedError) says() string {
	return fmt.Sprintf("the storage refuses the figures of %s #%d", e.Job, e.Number)
}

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
	Commit  *boundary.Commit
	Builds  []boundary.Build
	Tests   []boundary.TestRun
	// Details are what the builds did, by their part; one that has no entry left nothing to tell.
	Details map[string]boundary.BuildDetail
	// Layers is each layer with its revision that a build was made from, by the part; one that did not record them has no entry.
	Layers map[string]map[string]string
	// Graphs and Signatures are those of the builds, by their part. Save leaves those it is not given as they are, and
	// Load does not give them.
	Graphs     map[string]boundary.Graph
	Signatures map[string]records.Signatures
	// Files are the files the run kept, and FilesGoneEarly says that it had some which were deleted before they were
	// seen; both are nil until its list of files has been read once.
	Files          []boundary.File
	FilesGoneEarly *bool
	// LogGone says that Jenkins no longer has the log. Mark keeps it; Save leaves it as it is.
	LogGone bool
	// Complete says that all that Jenkins had of the run has been read.
	Complete bool
}

// Known is a run that is stored, with its files and the mark it has.
type Known struct {
	Key
	Complete bool
	Files    []boundary.File
	Gone     Gone
}

// Gone is the mark of a run: whether Jenkins no longer has its log, and the paths of the files that it no longer has.
type Gone struct {
	Key
	Log   bool
	Files []string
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

// Trouble says why figures could not be kept. Unlike the error itself, it does not tell where the database is.
func Trouble(err error) string {
	if refused, ok := errors.AsType[*RefusedError](err); ok {
		return refused.says()
	}
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok && refused.Code == diskFull {
		return "the storage is full"
	}
	return "the storage cannot be written"
}

// Known lists every run that is stored.
func (s *Store) Known(ctx context.Context) ([]Known, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	stored, err := s.queries.KnownRuns(ctx)
	out := []Known{}
	for _, r := range stored {
		run := Key{r.Name, int(r.Number), r.Started.UTC()}
		var files []boundary.File
		err = errors.Join(err, json.Unmarshal(r.Files, &files))
		out = append(out, Known{run, r.Complete, files, Gone{run, r.LogGone, r.Gone}})
	}
	return out, err
}

// Load gives what is stored of a run, or ErrUnknown.
func (s *Store) Load(ctx context.Context, run Key) (*Run, error) {
	ctx, cancel := context.WithTimeout(ctx, keepTime)
	defer cancel()
	out, err := s.load(ctx, run)
	if err != nil {
		return nil, err
	}
	details, err := s.queries.DetailsOf(ctx, repository.DetailsOfParams{Job: clean(run.Job), Number: int64(run.Number), Started: run.Started})
	out.Details = map[string]boundary.BuildDetail{}
	for _, d := range details {
		var detail boundary.BuildDetail
		err = errors.Join(err, json.Unmarshal(d.Body, &detail))
		out.Details[d.Key] = detail
	}
	images, unread := s.queries.ImagesOf(ctx, repository.ImagesOfParams{Job: clean(run.Job), Number: int64(run.Number), Started: run.Started})
	for _, i := range images {
		detail := out.Details[i.Key]
		software, damaged := softwareOf(i.Software)
		detail.Images = append(detail.Images, boundary.BuildImage{Name: i.Name, Bytes: i.Bytes, Software: software})
		out.Details[i.Key] = detail
		err = errors.Join(err, damaged)
	}
	return out, errors.Join(err, unread)
}

// load gives all but what the builds did.
func (s *Store) load(ctx context.Context, run Key) (*Run, error) {
	r, err := s.queries.LoadRun(ctx, repository.LoadRunParams{Job: clean(run.Job), Number: int64(run.Number), Started: run.Started})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnknown
	}
	if err != nil {
		return nil, err
	}
	out := &Run{
		Key: run, Project: r.Source, Ended: r.Ended, State: boundary.PartState(r.State), Commit: commitOf(r.CommitID, r.Message),
		FilesGoneEarly: r.FilesGoneEarly, LogGone: r.LogGone, Complete: r.Complete,
		Layers: map[string]map[string]string{},
	}
	parts, err := s.queries.PartsOf(ctx, r.ID)
	ids := []int64{}
	for _, p := range parts {
		ids = append(ids, p.Part.ID)
	}
	results, unread := s.results(ctx, ids)
	values, unvalued := s.values(ctx, ids)
	err = errors.Join(err, unread, unvalued)
	for _, p := range parts {
		err = errors.Join(err, out.add(p, results[p.Part.ID], values))
	}
	files, unread := s.queries.FilesOf(ctx, r.ID)
	if r.FilesGoneEarly != nil {
		out.Files = []boundary.File{}
	}
	for _, f := range files {
		out.Files = append(out.Files, boundary.File{Path: f.Path, Size: f.Size, Image: f.Image, Deleted: f.Gone})
	}
	err = errors.Join(err, unread)
	return out, err
}

// Save stores a run in the place of what was stored of it, or gives a RefusedError. A run without a project leaves its job the
// one it has.
func (s *Store) Save(ctx context.Context, run Run) error {
	within := keepTime
	if run.Complete {
		within = wholeTime
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		wrong := q.AddJob(ctx, clean(run.Job))
		id, err := q.SaveRun(ctx, repository.SaveRunParams{
			Job: clean(run.Job), Number: int64(run.Number), Started: run.Started, Ended: run.Ended, State: string(run.State), CommitID: idOf(run.Commit),
			FilesGoneEarly: run.FilesGoneEarly, Complete: run.Complete,
		})
		// After a first failure the database refuses the rest.
		err = errors.Join(wrong, err, q.DropParts(ctx, id), keep(ctx, q, id, run), keepCauses(ctx, q, id, run), q.DropFiles(ctx, id))
		for i, f := range run.Files {
			err = errors.Join(err, q.AddFile(ctx, repository.AddFileParams{
				Run: id, Ord: int64(i), Path: clean(f.Path), Size: f.Size, Image: f.Image, Gone: f.Deleted,
			}))
		}
		// What two runs can both hold up comes last, so that neither waits long for the other.
		source := q.SetSource(ctx, repository.SetSourceParams{Job: clean(run.Job), Source: clean(run.Project), Started: run.Started})
		return errors.Join(err, source, q.DropSignatures(ctx), keepMessages(ctx, q, run))
	})
	if answer, ok := errors.AsType[*pgconn.PgError](err); ok && unfit(answer.Code) {
		return &RefusedError{run.Key, err}
	}
	return err
}

// unfit says whether a code of PostgreSQL is of a class that finds fault with the data: a data exception, a constraint that
// does not hold, or a limit that is exceeded.
func unfit(code string) bool {
	return strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23") || strings.HasPrefix(code, "54")
}

// Mark stores what Jenkins no longer has of some runs, or has again.
func (s *Store) Mark(ctx context.Context, gone []Gone) error {
	ctx, cancel := context.WithTimeout(ctx, keepTime)
	defer cancel()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var errs []error
		for _, g := range gone {
			id, err := q.MarkRun(ctx, repository.MarkRunParams{Gone: g.Log, Job: clean(g.Job), Number: int64(g.Number), Started: g.Started})
			errs = append(errs, err, q.MarkFiles(ctx, repository.MarkFilesParams{Paths: g.Files, Run: id}))
		}
		return errors.Join(errs...)
	})
}

// Run gives a past run by what it goes by in addresses, or ErrUnknown.
func (s *Store) Run(ctx context.Context, job, run string) (*boundary.Run, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	key, err := s.find(ctx, job, run)
	var stored *Run
	if err == nil {
		stored, err = s.load(ctx, key)
	}
	if err != nil {
		return nil, err
	}
	kept := boundary.LogStateKept
	if stored.LogGone {
		kept = boundary.LogStateDeleted
	}
	return &boundary.Run{
		Job: job, Run: run, Number: key.Number, Project: cmp.Or(stored.Project, job), State: stored.State, StartedAt: key.Started.UnixMilli(),
		EndedAt: moment(stored.Ended), Commit: stored.Commit, Builds: listed(stored.Builds), Tests: listed(stored.Tests), Log: kept,
		Files: stored.Files, FilesGoneEarly: stored.FilesGoneEarly != nil && *stored.FilesGoneEarly,
	}, nil
}

// Build gives what a build of a past run did, or ErrUnknown.
func (s *Store) Build(ctx context.Context, job, run, part string) (*boundary.BuildDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	of, err := s.find(ctx, job, run)
	var stored repository.DetailOfBuildRow
	if err == nil {
		stored, err = s.queries.DetailOfBuild(ctx, repository.DetailOfBuildParams{
			Job: clean(job), Number: int64(of.Number), Started: of.Started, Part: clean(part),
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnknown
	}
	if err != nil {
		return nil, err
	}
	out := &boundary.BuildDetail{}
	err = json.Unmarshal(stored.Body, out)
	images, unread := s.images(ctx, stored.Project, stored.Machine, stored.ID)
	layers, unlayered := s.layers(ctx, stored)
	out.Images, out.Layers = images, layers
	return out, errors.Join(err, unread, unlayered)
}

// find is the past run that goes by a name in its job, or ErrUnknown.
func (s *Store) find(ctx context.Context, job, run string) (Key, error) {
	number, second, dated := strings.Cut(run, "~")
	n, wrong := strconv.Atoi(number)
	at := repository.FindRunParams{Job: clean(job), Number: int64(n)}
	if dated {
		began, err := strconv.ParseInt(second, 10, 64)
		at.Second, wrong = &began, errors.Join(wrong, err)
	}
	if wrong != nil {
		return Key{}, ErrUnknown
	}
	started, err := s.queries.FindRun(ctx, at)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnknown
	}
	return Key{job, n, started}, err
}

// Projects lists the projects that have a past run.
func (s *Store) Projects(ctx context.Context) ([]boundary.ProjectEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	stored, err := s.queries.Projects(ctx)
	made, unread := s.queries.PastProducts(ctx)
	out := []boundary.ProjectEntry{}
	for _, p := range stored {
		name := p.Project
		if p.Sourced {
			name = nameOf(name)
		}
		machines := []boundary.ProjectMachine{}
		for _, m := range p.Machines {
			products := []boundary.Product{}
			for _, x := range made {
				if x.Project == p.Project && x.Machine == m {
					products = append(products, boundary.Product{Name: x.Name, Image: x.Image})
				}
			}
			machines = append(machines, boundary.ProjectMachine{Machine: m, Products: products})
		}
		out = append(out, boundary.ProjectEntry{Project: p.Project, Name: name, Machines: machines})
	}
	return out, errors.Join(err, unread)
}

// nameOf is the last part of the address of a source, without `.git`.
func nameOf(source string) string {
	source = strings.TrimSuffix(strings.TrimRight(source, "/"), ".git")
	return path.Base(source[strings.LastIndex(source, ":")+1:])
}

// clean replaces what PostgreSQL refuses in a text: a NUL character and broken UTF-8.
func clean(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", "\uFFFD"), "\uFFFD")
}
