package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

const (
	// first names the page with the newest rows.
	first = "0"
	// rows is how many a page has.
	rows = 100
)

// Builds is a page of a project's past builds for one kind of machine, from the one that before names on, or
// ErrUnknown.
func (s *Store) Builds(ctx context.Context, project, machine, before string) (*boundary.BuildRows, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	stored, next, err := s.page(ctx, isBuild, project, machine, before)
	out := &boundary.BuildRows{Rows: []boundary.BuildRow{}, Next: next}
	for _, r := range stored {
		row := boundary.BuildRow{
			Job: r.Name, Run: called(r.Number, r.Older, r.RunStarted), Number: int(r.Number), State: boundary.PartState(r.RunState),
			StartedAt: r.Since.UnixMilli(), DurationMs: between(&r.RunStarted, r.RunEnded), Commit: commitOf(r.RunCommit, r.RunMessage),
			Products: []boundary.Product{}, Failures: []boundary.StepFailure{},
		}
		if r.ID != nil {
			var more rest
			err = errors.Join(err, json.Unmarshal(r.Rest, &more))
			row.State, row.DurationMs, row.Commit = boundary.PartState(*r.State), between(r.Started, r.Ended), commitOf(r.CommitID, r.Message)
			row.Part, row.Inside, row.Label, row.Lookups = r.Key, r.Inside, r.Label, lookups(r.Wanted, r.Found)
			if r.Rebuilt != nil {
				row.Rebuilt = new(int(*r.Rebuilt))
			}
			row.Products, row.Failures = listed(more.Products), listed(more.Failures)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, err
}

// Tests is a page of a project's past test runs on one kind of machine, from the one that before names on, or
// ErrUnknown.
func (s *Store) Tests(ctx context.Context, project, machine, before string) (*boundary.TestRows, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	stored, next, err := s.page(ctx, isTest, project, machine, before)
	parts := []int64{}
	for _, r := range stored {
		parts = append(parts, *r.ID)
	}
	results, unread := s.results(ctx, parts)
	out := &boundary.TestRows{Rows: []boundary.TestRow{}, Next: next}
	for _, r := range stored {
		row := boundary.TestRow{
			Job: r.Name, Run: called(r.Number, r.Older, r.RunStarted), Number: int(r.Number), State: boundary.PartState(*r.State),
			StartedAt: r.Since.UnixMilli(), DurationMs: between(r.Started, r.Ended), Commit: commitOf(r.CommitID, r.Message), Part: *r.Key, Label: *r.Label,
			Failures: []boundary.TestFailure{},
		}
		for _, x := range results[*r.ID] {
			outcome := boundary.ResultOutcome(x.Outcome)
			row.Strip = append(row.Strip, boundary.Strip{Outcome: outcome, Ms: x.Ms})
			if fails(outcome) {
				row.Failures = append(row.Failures, boundary.TestFailure{Test: x.Test, Name: x.Name, Reason: x.Reason})
			}
		}
		out.Rows = append(out.Rows, row)
	}
	return out, errors.Join(err, unread)
}

// page gives the rows of a list from the one that before names on, and what names the page after it.
func (s *Store) page(ctx context.Context, kind, project, machine, before string) ([]repository.PastPartsRow, *string, error) {
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, nil, err
	}
	after, err := place(before)
	if err != nil {
		return nil, nil, ErrUnknown
	}
	after.Kind, after.Project, after.Machine, after.Rows = kind, project, machine, rows+1
	stored, err := s.queries.PastParts(ctx, after)
	if len(stored) <= rows {
		return stored, nil, err
	}
	last := stored[rows-1]
	return stored[:rows], new(placed(last.Since, last.RunStarted, last.Number, last.Place, last.Name)), err
}

// placed names a row, so that the next page can go on after it.
func placed(since, started time.Time, number, place int64, job string) string {
	return fmt.Sprintf("%d.%d.%d.%d.%s", since.UnixMilli(), started.UnixMilli(), number, place, job)
}

// entry gives a project, or ErrUnknown for one that has no past run.
func (s *Store) entry(ctx context.Context, project string) (boundary.ProjectEntry, error) {
	projects, err := s.Projects(ctx)
	if err != nil {
		return boundary.ProjectEntry{}, err
	}
	i := slices.IndexFunc(projects, func(p boundary.ProjectEntry) bool { return p.Project == project })
	if i < 0 {
		return boundary.ProjectEntry{}, ErrUnknown
	}
	return projects[i], nil
}

// knows gives ErrUnknown for a project that has no past run, and for a kind of machine that none of its past runs had.
func (s *Store) knows(ctx context.Context, project, machine string) error {
	of, err := s.entry(ctx, project)
	if err == nil && !slices.ContainsFunc(of.Machines, func(m boundary.ProjectMachine) bool { return m.Machine == machine }) {
		err = ErrUnknown
	}
	return err
}

// place reads from the `next` of a page the row that it ended with.
func place(next string) (repository.PastPartsParams, error) {
	if next == first {
		return repository.PastPartsParams{Newest: true}, nil
	}
	parts := strings.SplitN(next, ".", 5)
	if len(parts) < 5 {
		return repository.PastPartsParams{}, ErrUnknown
	}
	var n [4]int64
	var errs []error
	for i := range n {
		var err error
		n[i], err = strconv.ParseInt(parts[i], 10, 64)
		errs = append(errs, err)
	}
	return repository.PastPartsParams{
		Since: time.UnixMilli(n[0]), Started: time.UnixMilli(n[1]), Number: n[2], Place: n[3], Job: clean(parts[4]),
	}, errors.Join(errs...)
}

// called is what a run goes by in addresses: its number, and its start as well once a newer run has the same number.
func called(number int64, older bool, started time.Time) string {
	if older {
		return fmt.Sprintf("%d~%d", number, started.Unix())
	}
	return strconv.FormatInt(number, 10)
}
