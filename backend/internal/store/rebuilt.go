package store

import (
	"context"
	"errors"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

// keepRebuilt adds what a build made again.
func keepRebuilt(ctx context.Context, q *repository.Queries, build int64, made []boundary.Rebuilt) error {
	var errs []error
	for _, r := range made {
		errs = append(errs, q.AddRebuilt(ctx, repository.AddRebuiltParams{Part: build, Software: clean(r.Software), Ms: r.Ms}))
	}
	return errors.Join(errs...)
}

// Rebuilt gives what the past builds of a project for one kind of machine made again and what that costs in an average run,
// where the latest runs count most, or ErrUnknown.
func (s *Store) Rebuilt(ctx context.Context, project, machine string) (*boundary.MadeAgain, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	stored, err := s.queries.MadeAgain(ctx, repository.MadeAgainParams{Project: project, Machine: machine})
	out := &boundary.MadeAgain{Software: []boundary.SoftwareMadeAgain{}}
	for _, r := range stored {
		out.Runs = int(r.Counted)
		if r.Counted == 0 && r.Built > 0 {
			out.Software = nil
		}
		if r.Software != "" {
			out.Software = append(out.Software, boundary.SoftwareMadeAgain{Software: r.Software, Ms: r.Ms, Runs: int(r.Runs)})
		}
	}
	return out, err
}
