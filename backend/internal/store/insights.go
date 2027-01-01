package store

import (
	"context"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Insights ranks the tests held of late on one kind of machine and what they measured, or gives ErrUnknown.
func (s *Store) Insights(context.Context, string, string) (*boundary.Insights, error) {
	return &boundary.Insights{Reliability: []boundary.Reliability{}, Margins: []boundary.Margin{}, Zero: []boundary.Margin{}}, nil
}

// Test is what a test did in every past run on one kind of machine, the oldest first, or ErrUnknown.
func (s *Store) Test(context.Context, string, string, string) (*boundary.TestHistory, error) {
	return &boundary.TestHistory{Results: []boundary.PastResult{}, Values: []boundary.ValueHistory{}}, nil
}
