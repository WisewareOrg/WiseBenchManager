package store

import (
	"context"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

// keepMessages adds the messages of the commits that a run shows.
func keepMessages(ctx context.Context, q *repository.Queries, of Run) error {
	shown := []*boundary.Commit{of.Commit}
	for _, b := range of.Builds {
		shown = append(shown, b.Commit)
	}
	for _, t := range of.Tests {
		shown = append(shown, t.Commit)
	}
	told := repository.AddMessagesParams{Commits: []string{}, Messages: []string{}}
	for _, c := range shown {
		if c != nil && c.Message != nil {
			told.Commits, told.Messages = append(told.Commits, clean(c.ID)), append(told.Messages, clean(*c.Message))
		}
	}
	return q.AddMessages(ctx, told)
}

// Messages gives the message of each of some commits that a recorded run told.
func (s *Store) Messages(ctx context.Context, commits []string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, keepTime)
	defer cancel()
	stored, err := s.queries.MessagesOf(ctx, commits)
	out := map[string]string{}
	for _, c := range stored {
		out[c.ID] = c.Message
	}
	return out, err
}

// commitOf is a stored commit with its message; nil when it is not known.
func commitOf(id, message *string) *boundary.Commit {
	if id == nil {
		return nil
	}
	return &boundary.Commit{ID: *id, Message: message}
}

func idOf(commit *boundary.Commit) *string {
	if commit == nil {
		return nil
	}
	return new(clean(commit.ID))
}
