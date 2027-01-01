package store

import (
	"context"
	"errors"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
	"github.com/jackc/pgx/v5"
)

// signTime is how long it may take to read or to change a sign-in, which a request waits for.
const signTime = time.Second

// KeepSession stores a new sign-in under the hash of its token, with when it ends at the latest and when it was last used.
func (s *Store) KeepSession(ctx context.Context, token []byte, until, used time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, signTime)
	defer cancel()
	return s.queries.AddSession(ctx, repository.AddSessionParams{Token: token, Until: until, Used: used})
}

// Session gives when a sign-in ends at the latest and when it was last used, or ErrUnknown.
func (s *Store) Session(ctx context.Context, token []byte) (until, used time.Time, err error) {
	ctx, cancel := context.WithTimeout(ctx, signTime)
	defer cancel()
	stored, err := s.queries.SessionOf(ctx, token)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnknown
	}
	return stored.Until, stored.Used, err
}

// UseSession notes when a sign-in was last used. One that is not stored stays so.
func (s *Store) UseSession(ctx context.Context, token []byte, used time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, signTime)
	defer cancel()
	return s.queries.UseSession(ctx, repository.UseSessionParams{Token: token, Used: used})
}

// EndSessions deletes sign-ins.
func (s *Store) EndSessions(ctx context.Context, tokens [][]byte) error {
	ctx, cancel := context.WithTimeout(ctx, signTime)
	defer cancel()
	return s.queries.DropSessions(ctx, tokens)
}

// EndOldSessions deletes the sign-ins that end by a time, and those last used by another, but for some.
func (s *Store) EndOldSessions(ctx context.Context, until, used time.Time, but [][]byte) error {
	ctx, cancel := context.WithTimeout(ctx, signTime)
	defer cancel()
	return s.queries.DropOldSessions(ctx, repository.DropOldSessionsParams{Until: until, Used: used, But: but})
}
