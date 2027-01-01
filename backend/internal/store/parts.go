package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

const (
	isBuild = "build"
	isTest  = "test"
)

// rest is what a part has beside its columns.
type rest struct {
	LastOutputAt console.Time           `json:"lastOutputAt"`
	Waits        []boundary.Wait        `json:"waits"`
	Steps        *boundary.Progress     `json:"steps,omitempty"`
	Failures     []boundary.StepFailure `json:"failures,omitempty"`
	Products     []boundary.Product     `json:"products,omitempty"`
	// Warnings are null where they are not known, which is not the same as none.
	Warnings []boundary.Warning `json:"warnings,omitzero"`
	Total    *int               `json:"total,omitempty"`
}

// keep adds the parts of a run and their results.
func keep(ctx context.Context, q *repository.Queries, run int64, of Run) error {
	var errs []error
	for i, b := range of.Builds {
		row, err := rowOf(b.Part, rest{Steps: b.Steps, Failures: b.Failures, Products: b.Products, Warnings: b.Warnings})
		row.Run, row.Ord, row.Kind, row.Inside = run, int64(i), isBuild, b.Inside
		if b.Lookups != nil {
			row.Wanted, row.Found = new(int64(b.Lookups.Wanted)), new(int64(b.Lookups.Found))
		}
		if layers := of.Layers[b.Key]; layers != nil {
			text, unwritten := json.Marshal(layers)
			row.Layers, err = text, errors.Join(err, unwritten)
		}
		detail, told := of.Details[b.Key]
		if detail.Rebuilt != nil {
			row.Rebuilt = new(int64(len(detail.Rebuilt)))
		}
		part, failed := q.AddPart(ctx, row)
		errs = append(errs, err, failed)
		errs = append(errs, keepProducts(ctx, q, part, b.Products, detail.Images), keepRebuilt(ctx, q, part, detail.Rebuilt))
		if told {
			detail.Images, detail.Layers = nil, nil
			body, err := json.Marshal(detail)
			errs = append(errs, err, q.AddDetail(ctx, repository.AddDetailParams{Part: part, Body: body}))
		}
	}
	for i, t := range of.Tests {
		row, err := rowOf(t.Part, rest{Total: t.Total})
		row.Run, row.Ord, row.Kind = run, int64(i), isTest
		part, failed := q.AddPart(ctx, row)
		errs = append(errs, err, failed)
		for _, r := range t.Results {
			errs = append(errs, q.AddResult(ctx, repository.AddResultParams{
				Part: part, Ord: int64(r.Order), Test: clean(r.Test), File: clean(r.File), Name: clean(r.Name), Outcome: string(r.Outcome),
				Started: timeOf(r.StartedAt), Ms: r.Ms, Reason: cleaned(r.Reason),
			}))
			for j, v := range r.Values {
				errs = append(errs, q.AddValue(ctx, valueRow(part, int64(r.Order), int64(j), v)))
			}
		}
	}
	return errors.Join(errs...)
}

func valueRow(part, result, ord int64, v boundary.Value) repository.AddValueParams {
	out := repository.AddValueParams{Part: part, Result: result, Ord: ord, Name: clean(v.Name), Value: v.Value, Unit: cleaned(v.Unit)}
	for _, l := range v.Limits {
		if l.Kind == boundary.LimitKindMax {
			out.Max, out.MaxRequirement = &l.Bound, cleaned(l.Requirement)
		} else {
			out.Min, out.MinRequirement = &l.Bound, cleaned(l.Requirement)
		}
	}
	return out
}

func rowOf(p boundary.Part, more rest) (repository.AddPartParams, error) {
	more.LastOutputAt, more.Waits = p.LastOutputAt, p.Waits
	text, err := json.Marshal(more)
	return repository.AddPartParams{
		Key: clean(p.Key), Machine: cleaned(p.Machine), Label: clean(p.Label), State: string(p.State), Started: timeOf(p.StartedAt),
		Ended: timeOf(p.EndedAt), CommitID: idOf(p.Commit), Rest: text,
	}, err
}

// add gives a run a part that is stored of it.
func (r *Run) add(stored repository.PartsOfRow, results []repository.Result, values map[tested][]boundary.Value) error {
	row := stored.Part
	var more rest
	err := json.Unmarshal(row.Rest, &more)
	p := boundary.Part{
		Key: row.Key, Label: row.Label, Machine: row.Machine, State: boundary.PartState(row.State), LastOutputAt: more.LastOutputAt,
		StartedAt: moment(row.Started), EndedAt: moment(row.Ended), DurationMs: between(row.Started, row.Ended), Commit: commitOf(row.CommitID, stored.Message),
		Waits: more.Waits,
	}
	if row.Kind == isBuild {
		r.Builds = append(r.Builds, boundary.Build{Part: p, BuildPart: boundary.BuildPart{
			Inside: row.Inside, Products: listed(more.Products), Steps: more.Steps, Working: []boundary.WorkingStep{},
			Lookups: lookups(row.Wanted, row.Found), Failures: listed(more.Failures), Warnings: more.Warnings,
		}})
		layers, damaged := layersOf(row.Layers)
		if layers != nil {
			r.Layers[row.Key] = layers
		}
		return errors.Join(err, damaged)
	}
	t := boundary.TestRun{Part: p, TestPart: boundary.TestPart{Total: more.Total}}
	for _, failed := range []bool{true, false} {
		for _, x := range results {
			outcome := boundary.ResultOutcome(x.Outcome)
			if fails(outcome) != failed {
				continue
			}
			t.Results = append(t.Results, boundary.Result{
				Test: x.Test, File: x.File, Name: x.Name, Outcome: outcome, Order: int(x.Ord), StartedAt: moment(x.Started), Ms: x.Ms,
				Reason: x.Reason, Values: listed(values[tested{x.Part, x.Ord}]),
			})
		}
	}
	r.Tests = append(r.Tests, t)
	return err
}

// results are those of some test runs, by the test run, in the order the tests ran.
func (s *Store) results(ctx context.Context, parts []int64) (map[int64][]repository.Result, error) {
	stored, err := s.queries.ResultsOf(ctx, parts)
	out := map[int64][]repository.Result{}
	for _, r := range stored {
		out[r.Part] = append(out[r.Part], r)
	}
	return out, err
}

// tested tells a test: its test run, and its place in the order the tests ran.
type tested struct{ part, ord int64 }

// values are what the tests of some test runs measured, by the test.
func (s *Store) values(ctx context.Context, parts []int64) (map[tested][]boundary.Value, error) {
	stored, err := s.queries.ValuesOf(ctx, parts)
	out := map[tested][]boundary.Value{}
	for _, v := range stored {
		of := tested{v.Part, v.Result}
		out[of] = append(out[of], judged(v))
	}
	return out, err
}

func fails(o boundary.ResultOutcome) bool {
	return o == boundary.ResultOutcomeFailed || o == boundary.ResultOutcomeError
}

func lookups(wanted, found *int64) *boundary.Lookups {
	if wanted == nil || found == nil {
		return nil
	}
	return &boundary.Lookups{Wanted: int(*wanted), Found: int(*found)}
}

// listed is the list, or an empty one where there is none.
func listed[T any](list []T) []T { return append([]T{}, list...) }

func timeOf(at console.Time) *time.Time {
	if at == 0 {
		return nil
	}
	return new(time.UnixMilli(int64(at)))
}

func moment(at *time.Time) console.Time {
	if at == nil {
		return 0
	}
	return console.Time(at.UnixMilli())
}

// between is how long something took in milliseconds, or nil when its start or its end is not known.
func between(started, ended *time.Time) *int64 {
	if started == nil || ended == nil {
		return nil
	}
	return new(ended.Sub(*started).Milliseconds())
}

func cleaned(text *string) *string {
	if text == nil {
		return nil
	}
	return new(clean(*text))
}
