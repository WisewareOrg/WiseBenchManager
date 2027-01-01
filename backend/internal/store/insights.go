package store

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/limits"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

const (
	// counted is how many of the latest runs that carried a test out count in its share of passes.
	counted = 50
	// shown is how many of the latest runs that held a test are listed with a ranking.
	shown = 16
)

// measure is a value of a test in a run.
type measure struct {
	test, name string
	run        int64
}

// Insights ranks the tests held of late on one kind of machine and what they measured, or gives ErrUnknown.
func (s *Store) Insights(ctx context.Context, project, machine string) (*boundary.Insights, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	rows, err := s.queries.HeldRuns(ctx, repository.HeldRunsParams{Project: project, Machine: machine, Counted: counted})
	out := &boundary.Insights{Reliability: []boundary.Reliability{}, Margins: []boundary.Margin{}, Zero: []boundary.Margin{}}
	held := map[string][]repository.HeldRunsRow{}
	tests, runs := []string{}, []int64{}
	for _, r := range rows {
		out.Until = console.Time(r.Until.UnixMilli())
		if held[r.Test] == nil {
			tests = append(tests, r.Test)
		}
		if len(held[r.Test]) < shown {
			runs = append(runs, r.Run)
		}
		held[r.Test] = append(held[r.Test], r)
	}
	for _, test := range tests {
		if passes, of := tally(held[test]); of > 0 {
			out.Reliability = append(out.Reliability, boundary.Reliability{
				Test: test, Name: held[test][0].Name, Label: held[test][0].Label,
				Passes: passes, Runs: of, Share: float64(passes) / float64(of),
				Latest: latest(held[test], func(r repository.HeldRunsRow) boundary.RunOutcome {
					return boundary.RunOutcome{
						Job: r.Job, Run: called(r.Number, r.Older, r.Started), At: r.Started.UnixMilli(),
						Outcome: boundary.ResultOutcome(r.Outcome),
					}
				}),
			})
		}
	}
	slices.SortFunc(out.Reliability, func(a, b boundary.Reliability) int {
		return cmp.Or(cmp.Compare(a.Share, b.Share), cmp.Compare(a.Test, b.Test))
	})
	measured, unread := s.queries.Measured(ctx, repository.MeasuredParams{Project: project, Machine: machine, Tests: tests, Runs: runs})
	out.Margins, out.Zero = rankedMargins(measured, held)
	return out, errors.Join(err, unread)
}

// Latest gives for each set of tests the latest past run of it on one kind of machine that passed or failed, by the name of
// the set, or ErrUnknown. A set whose latest one is more than 30 days older than that of any other is left out.
func (s *Store) Latest(ctx context.Context, project, machine string) ([]boundary.LatestResult, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	stored, err := s.queries.LatestResults(ctx, repository.LatestResultsParams{Project: project, Machine: machine})
	out := []boundary.LatestResult{}
	for _, r := range stored {
		result := boundary.LatestResult{
			Label: r.Label, Job: r.Job, Run: called(r.Number, r.Older, r.Started), Part: r.Key, At: r.Since.UnixMilli(),
			State: boundary.PartState(r.State), Failed: int(r.Failed),
		}
		if r.Whole {
			result.Passed = new(int(r.Passed))
		}
		out = append(out, result)
	}
	return out, err
}

// tally counts in how many runs a test passed, and how many carried it out.
func tally(held []repository.HeldRunsRow) (passes, of int) {
	for _, r := range held {
		switch boundary.ResultOutcome(r.Outcome) {
		case boundary.ResultOutcomePassed:
			passes++
			of++
		case boundary.ResultOutcomeFailed, boundary.ResultOutcomeError:
			of++
		}
	}
	return passes, of
}

// latest says something of the latest runs of a test, which come the newest first, and gives it the oldest first.
func latest[T any](held []repository.HeldRunsRow, say func(repository.HeldRunsRow) T) []T {
	out := []T{}
	for _, r := range slices.Backward(held[:min(shown, len(held))]) {
		out = append(out, say(r))
	}
	return out
}

// rankedMargins lists each value as it was measured last: those with a limit other than zero, the least left first, and those
// with a limit of zero.
func rankedMargins(measured []repository.MeasuredRow, held map[string][]repository.HeldRunsRow) (ranked, zero []boundary.Margin) {
	left := map[measure]*float64{}
	// Of a run that measured a value twice the latter counts, which comes first.
	for _, m := range slices.Backward(measured) {
		left[measure{m.Test, m.Value.Name, m.Run}] = judged(m.Value).Left
	}
	ranked, zero = []boundary.Margin{}, []boundary.Margin{}
	for _, m := range measured {
		if m.Place > 1 {
			continue
		}
		margin := boundary.Margin{
			Test: m.Test, Value: judged(m.Value), Job: m.Job, Run: called(m.Number, m.Older, m.Started), At: m.Started.UnixMilli(),
			Latest: latest(held[m.Test], func(r repository.HeldRunsRow) boundary.RunLeft {
				return boundary.RunLeft{Job: r.Job, Run: called(r.Number, r.Older, r.Started), Left: left[measure{m.Test, m.Value.Name, r.Run}]}
			}),
		}
		if margin.Value.Left != nil {
			ranked = append(ranked, margin)
		}
		if slices.ContainsFunc(margin.Value.Limits, func(l boundary.Limit) bool { return l.Bound == 0 }) {
			zero = append(zero, margin)
		}
	}
	byName := func(a, b boundary.Margin) int {
		return cmp.Or(cmp.Compare(a.Test, b.Test), cmp.Compare(a.Value.Name, b.Value.Name))
	}
	slices.SortFunc(ranked, func(a, b boundary.Margin) int {
		return cmp.Or(cmp.Compare(*a.Value.Left, *b.Value.Left), byName(a, b))
	})
	slices.SortFunc(zero, byName)
	return ranked, zero
}

// judged is a stored value with how it stands to its limits.
func judged(v repository.Value) boundary.Value {
	return limits.Judge(boundary.Value{
		Name: v.Name, Value: v.Value, Unit: v.Unit, Limits: limits.Of(v.Max, v.MaxRequirement, v.Min, v.MinRequirement),
	})
}

// Test is what a test did in every past run on one kind of machine, the oldest first, or ErrUnknown.
func (s *Store) Test(ctx context.Context, project, machine, test string) (*boundary.TestHistory, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	test = clean(test)
	results, err := s.queries.ResultsOfTest(ctx, repository.ResultsOfTestParams{Project: project, Machine: machine, Test: test})
	held, uncounted := s.queries.HeldRuns(ctx, repository.HeldRunsParams{Project: project, Machine: machine, Test: test, Counted: counted})
	out := &boundary.TestHistory{Results: []boundary.PastResult{}, Values: []boundary.ValueHistory{}}
	if out.Passes, out.Runs = tally(held); out.Runs > 0 {
		out.Share = new(float64(out.Passes) / float64(out.Runs))
	}
	runs := []int64{}
	for _, r := range results {
		runs = append(runs, r.Run)
		out.Results = append(out.Results, boundary.PastResult{
			Job: r.Job, Run: called(r.Number, r.Older, r.Started), Part: r.Key, At: r.Started.UnixMilli(),
			Outcome: boundary.ResultOutcome(r.Outcome), Ms: r.Ms, Reason: r.Reason,
		})
	}
	measured, unread := s.queries.Measured(ctx, repository.MeasuredParams{
		Project: project, Machine: machine, Tests: []string{test}, Runs: runs,
	})
	out.Values = histories(measured, results)
	return out, errors.Join(err, uncounted, unread)
}

// histories follows each value of a test through its results, by the names of the values.
func histories(measured []repository.MeasuredRow, results []repository.ResultsOfTestRow) []boundary.ValueHistory {
	out := []boundary.ValueHistory{}
	values := map[string]map[tested]*boundary.Value{}
	for _, m := range measured {
		if values[m.Value.Name] == nil {
			values[m.Value.Name] = map[tested]*boundary.Value{}
			out = append(out, boundary.ValueHistory{Name: m.Value.Name, Unit: m.Value.Unit})
		}
		values[m.Value.Name][tested{m.Value.Part, m.Value.Result}] = new(judged(m.Value))
	}
	for i := range out {
		for _, r := range results {
			out[i].Points = append(out[i].Points, boundary.Point{
				Job: r.Job, Run: called(r.Number, r.Older, r.Started), At: r.Started.UnixMilli(), Value: values[out[i].Name][tested{r.Part, r.Ord}],
			})
		}
	}
	slices.SortFunc(out, func(a, b boundary.ValueHistory) int { return cmp.Compare(a.Name, b.Name) })
	return out
}
