// Package limits says how far a measured value is from its limits, and whether that stands out.
package limits

import (
	"math"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

const (
	// near is the share of a limit below which a value is close to it.
	near = 0.1
	// rounding is how much of a share can be lost where a figure has no exact fraction.
	rounding = 1e-9
)

// Of lists the limits of a value, the largest before the smallest, each with the requirement behind it. Any of them can
// be unknown.
func Of(largest *float64, largestBy *string, smallest *float64, smallestBy *string) []boundary.Limit {
	out := []boundary.Limit{}
	if largest != nil {
		out = append(out, boundary.Limit{Kind: boundary.LimitKindMax, Bound: *largest, Requirement: largestBy})
	}
	if smallest != nil {
		out = append(out, boundary.Limit{Kind: boundary.LimitKindMin, Bound: *smallest, Requirement: smallestBy})
	}
	return out
}

// Judge gives a value with its distance to each of its limits, the smallest share of a limit that is left, and how it
// stands. A limit of zero has no share.
func Judge(v boundary.Value) boundary.Value {
	beyond := false
	for i := range v.Limits {
		l := &v.Limits[i]
		l.Distance = l.Bound - v.Value
		if l.Kind == boundary.LimitKindMin {
			l.Distance = v.Value - l.Bound
		}
		beyond = beyond || l.Distance < 0
		if share := l.Distance / math.Abs(l.Bound); l.Bound != 0 && (v.Left == nil || share < *v.Left) {
			v.Left = &share
		}
	}
	switch {
	case len(v.Limits) == 0:
	case beyond:
		v.Standing = new(boundary.StandingBeyond)
	case v.Left != nil && *v.Left < near-rounding:
		v.Standing = new(boundary.StandingClose)
	default:
		v.Standing = new(boundary.StandingWithin)
	}
	return v
}
