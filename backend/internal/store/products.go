package store

import (
	"context"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Product is how the past builds of a product went for one kind of machine, the oldest first, or ErrUnknown.
func (s *Store) Product(_ context.Context, _, _, _ string) (*boundary.ProductHistory, error) {
	return &boundary.ProductHistory{}, nil
}

// Images is a page of the images that a project's past builds made for one kind of machine, from the one that before names
// on, or ErrUnknown.
func (s *Store) Images(_ context.Context, _, _, _ string) (*boundary.ImageRows, error) {
	return &boundary.ImageRows{}, nil
}
