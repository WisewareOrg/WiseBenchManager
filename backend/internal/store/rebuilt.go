package store

import (
	"context"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Rebuilt gives what the past builds of a project made again and what that costs in an average run, where the latest runs
// count most, or ErrUnknown.
func (s *Store) Rebuilt(context.Context, string) (*boundary.MadeAgain, error) {
	return nil, ErrUnknown
}
