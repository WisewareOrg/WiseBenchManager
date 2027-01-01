package limits

import (
	"math"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

func TestHowAValueStandsToItsLimits(t *testing.T) {
	const beyond, close, within = boundary.StandingBeyond, boundary.StandingClose, boundary.StandingWithin
	for name, c := range map[string]struct {
		value    float64
		max, min *float64
		// toMax and toMin are the distances, and left is the share of a limit that is left.
		toMax, toMin, left *float64
		standing           *boundary.Standing
	}{
		"no limit": {value: 5},

		"well below the largest":                    {value: 30, max: new(60.0), toMax: new(30.0), left: new(0.5), standing: new(within)},
		"10 % below the largest":                    {value: 54, max: new(60.0), toMax: new(6.0), left: new(0.1), standing: new(within)},
		"10 % below one that has no exact fraction": {value: 0.27, max: new(0.3), toMax: new(0.03), left: new(0.1), standing: new(within)},
		"less than 10 % below the largest":          {value: 54.001, max: new(60.0), toMax: new(5.999), left: new(5.999 / 60), standing: new(close)},
		"at the largest":                            {value: 60, max: new(60.0), toMax: new(0.0), left: new(0.0), standing: new(close)},
		"just beyond the largest":                   {value: 60.001, max: new(60.0), toMax: new(-0.001), left: new(-0.001 / 60), standing: new(beyond)},
		"far beyond the largest":                    {value: 180, max: new(60.0), toMax: new(-120.0), left: new(-2.0), standing: new(beyond)},

		"well above the smallest":                          {value: 30, min: new(20.0), toMin: new(10.0), left: new(0.5), standing: new(within)},
		"10 % above the smallest":                          {value: 22, min: new(20.0), toMin: new(2.0), left: new(0.1), standing: new(within)},
		"10 % above a smallest that has no exact fraction": {value: 0.33, min: new(0.3), toMin: new(0.03), left: new(0.1), standing: new(within)},
		"less than 10 % above the smallest":                {value: 21.999, min: new(20.0), toMin: new(1.999), left: new(0.09995), standing: new(close)},
		"at the smallest":                                  {value: 20, min: new(20.0), toMin: new(0.0), left: new(0.0), standing: new(close)},
		"just beyond the smallest":                         {value: 19.999, min: new(20.0), toMin: new(-0.001), left: new(-0.00005), standing: new(beyond)},
		"far beyond the smallest":                          {value: -20, min: new(20.0), toMin: new(-40.0), left: new(-2.0), standing: new(beyond)},

		"10 % below a largest under zero":            {value: -66, max: new(-60.0), toMax: new(6.0), left: new(0.1), standing: new(within)},
		"less than 10 % below a largest under zero":  {value: -65, max: new(-60.0), toMax: new(5.0), left: new(5.0 / 60), standing: new(close)},
		"at a largest under zero":                    {value: -60, max: new(-60.0), toMax: new(0.0), left: new(0.0), standing: new(close)},
		"beyond a largest under zero":                {value: -30, max: new(-60.0), toMax: new(-30.0), left: new(-0.5), standing: new(beyond)},
		"10 % above a smallest under zero":           {value: -18, min: new(-20.0), toMin: new(2.0), left: new(0.1), standing: new(within)},
		"less than 10 % above a smallest under zero": {value: -19, min: new(-20.0), toMin: new(1.0), left: new(0.05), standing: new(close)},
		"at a smallest under zero":                   {value: -20, min: new(-20.0), toMin: new(0.0), left: new(0.0), standing: new(close)},
		"beyond a smallest under zero":               {value: -30, min: new(-20.0), toMin: new(-10.0), left: new(-0.5), standing: new(beyond)},

		"below a largest of zero":   {value: -1, max: new(0.0), toMax: new(1.0), standing: new(within)},
		"at a largest of zero":      {value: 0, max: new(0.0), toMax: new(0.0), standing: new(within)},
		"beyond a largest of zero":  {value: 0.001, max: new(0.0), toMax: new(-0.001), standing: new(beyond)},
		"at a smallest of zero":     {value: 0, min: new(0.0), toMin: new(0.0), standing: new(within)},
		"beyond a smallest of zero": {value: -0.001, min: new(0.0), toMin: new(-0.001), standing: new(beyond)},

		"both, and less is left of the largest":  {value: 55, max: new(60.0), min: new(20.0), toMax: new(5.0), toMin: new(35.0), left: new(5.0 / 60), standing: new(close)},
		"both, and less is left of the smallest": {value: 21, max: new(60.0), min: new(20.0), toMax: new(39.0), toMin: new(1.0), left: new(0.05), standing: new(close)},
		"both, and far from each":                {value: 40, max: new(60.0), min: new(20.0), toMax: new(20.0), toMin: new(20.0), left: new(20.0 / 60), standing: new(within)},
		"both, and beyond the largest":           {value: 66, max: new(60.0), min: new(20.0), toMax: new(-6.0), toMin: new(46.0), left: new(-0.1), standing: new(beyond)},
		"both, and beyond the smallest":          {value: 10, max: new(60.0), min: new(20.0), toMax: new(50.0), toMin: new(-10.0), left: new(-0.5), standing: new(beyond)},
		"both, and at the smallest, which is zero": {
			value: 0, max: new(60.0), min: new(0.0), toMax: new(60.0), toMin: new(0.0), left: new(1.0), standing: new(within),
		},
		"both, and beyond the smallest, which is zero": {
			value: -6, max: new(60.0), min: new(0.0), toMax: new(66.0), toMin: new(-6.0), left: new(1.1), standing: new(beyond),
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := boundary.Value{Name: "load", Value: c.value, Unit: new("s"), Limits: []boundary.Limit{}}
			if c.max != nil {
				v.Limits = append(v.Limits, boundary.Limit{Kind: boundary.LimitKindMax, Bound: *c.max, Requirement: new("SRS012")})
			}
			if c.min != nil {
				v.Limits = append(v.Limits, boundary.Limit{Kind: boundary.LimitKindMin, Bound: *c.min})
			}

			got := Judge(v)

			distances := map[boundary.LimitKind]*float64{}
			for _, l := range got.Limits {
				distances[l.Kind] = &l.Distance
			}
			assertNumber(t, "distance to the largest", distances[boundary.LimitKindMax], c.toMax)
			assertNumber(t, "distance to the smallest", distances[boundary.LimitKindMin], c.toMin)
			assertNumber(t, "share left", got.Left, c.left)
			if (got.Standing == nil) != (c.standing == nil) || got.Standing != nil && *got.Standing != *c.standing {
				t.Errorf("the value stands %v, want %v", said(got.Standing), said(c.standing))
			}
		})
	}
}

func said(s *boundary.Standing) string {
	if s == nil {
		return "nowhere"
	}
	return string(*s)
}

// assertNumber fails the test unless a figure is the one wanted, but for what a computer rounds, or is missing as wanted.
func assertNumber(t *testing.T, what string, got, want *float64) {
	t.Helper()
	switch {
	case got == nil && want == nil:
	case got == nil:
		t.Errorf("there is no %s, want %v", what, *want)
	case want == nil:
		t.Errorf("the %s is %v, want none", what, *got)
	case math.Abs(*got-*want) > 1e-9:
		t.Errorf("the %s is %v, want %v", what, *got, *want)
	}
}
