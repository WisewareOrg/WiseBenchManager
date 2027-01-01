package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
	"github.com/jackc/pgx/v5"
)

// keepCauses stores the dependencies and the signatures that a run comes with, and drops the signatures that are no longer
// needed then.
func keepCauses(ctx context.Context, q *repository.Queries, run int64, of Run) error {
	var errs []error
	for part, graph := range of.Graphs {
		body, err := json.Marshal(graph)
		errs = append(errs, err, q.KeepGraph(ctx, repository.KeepGraphParams{Run: run, Part: clean(part), Body: body}))
	}
	for part, signatures := range of.Signatures {
		body, err := json.Marshal(signatures)
		errs = append(errs, err, q.KeepSignatures(ctx, repository.KeepSignaturesParams{Run: run, Part: clean(part), Body: body}))
	}
	return errors.Join(append(errs, q.DropSignatures(ctx))...)
}

// Graph gives what the pieces of software of a build of a past run need of each other, or ErrUnknown.
func (s *Store) Graph(ctx context.Context, job, run, part string) (*boundary.Graph, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	of, err := s.find(ctx, job, run)
	var body []byte
	if err == nil {
		body, err = s.queries.GraphOfBuild(ctx, repository.GraphOfBuildParams{
			Job: clean(job), Number: int64(of.Number), Started: of.Started, Part: clean(part),
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnknown
	}
	if err != nil {
		return nil, err
	}
	out := &boundary.Graph{}
	return out, json.Unmarshal(body, out)
}

// Signed is a past build whose signatures are stored.
type Signed struct {
	Started time.Time
	State   boundary.PartState
	// Did is what it did, but for its images.
	Did boundary.BuildDetail

	run  int64
	part string
}

// Signed lists the builds of a project for one kind of machine that began before a time, the latest first: those of past runs,
// without the run that is given.
func (s *Store) Signed(ctx context.Context, project, machine string, before time.Time, without Key) ([]Signed, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	stored, err := s.queries.SignedBuilds(ctx, repository.SignedBuildsParams{
		Project: clean(project), Machine: clean(machine), Before: before, Job: clean(without.Job), Number: int64(without.Number),
		Started: without.Started,
	})
	var out []Signed
	for _, b := range stored {
		build := Signed{Started: b.Since, State: boundary.PartState(b.State), run: b.Run, part: b.Part}
		err = errors.Join(err, json.Unmarshal(b.Detail, &build.Did))
		out = append(out, build)
	}
	return out, err
}

// Signatures gives those of a build.
func (s *Store) Signatures(ctx context.Context, of Signed) (records.Signatures, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	body, err := s.queries.SignaturesOf(ctx, repository.SignaturesOfParams{Run: of.run, Part: of.part})
	var out records.Signatures
	err = errors.Join(err, json.Unmarshal(body, &out))
	return out, err
}
