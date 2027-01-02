package live

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
)

// earlier is a build that another can be compared with. Its signatures are read when they are first needed.
type earlier struct {
	store.Signed
	signatures func() (records.Signatures, error)
}

// explain finds out why the builds of a run that has ended made software again, and puts that into its details. Each piece is
// compared with the latest build before that has signatures of it and did not leave it unmade: one of a past run, or of the
// same run. Only a storage that fails is an error.
func (i *intake) explain(ctx context.Context, run store.Run, project string, calls map[string][]*bitbake.Call) error {
	var errs []error
	own := map[string][]earlier{}
	builds := slices.Clone(run.Builds)
	slices.SortStableFunc(builds, func(a, b boundary.Build) int { return cmp.Compare(a.StartedAt, b.StartedAt) })
	for _, b := range builds {
		signatures := run.Signatures[b.Key]
		if signatures == nil {
			continue
		}
		machine, started := *cmp.Or(b.Machine, new("-")), run.Started
		if b.StartedAt != 0 {
			started = time.UnixMilli(int64(b.StartedAt))
		}
		past, err := i.past.Signed(ctx, project, machine, started, run.Key)
		errs = append(errs, err)
		before := slices.Clone(own[machine])
		for _, p := range past {
			before = append(before, earlier{p, sync.OnceValues(func() (records.Signatures, error) { return i.past.Signatures(ctx, p) })})
		}
		slices.SortStableFunc(before, func(a, b earlier) int { return b.Started.Compare(a.Started) })
		did := run.Details[b.Key]
		did.Rebuilt = records.Explain(did, calls[b.Key], signatures, func(software string) (int, records.Signatures) {
			for n, e := range before {
				if records.Unmade(e.State, e.Did, did, software) {
					continue
				}
				of, err := e.signatures()
				errs = append(errs, err)
				if of.Has(software) {
					return n, of
				}
			}
			return len(before), nil
		})
		run.Details[b.Key] = did
		own[machine] = append(own[machine], earlier{
			store.Signed{Started: started, State: b.State, Did: did}, func() (records.Signatures, error) { return signatures, nil },
		})
	}
	return errors.Join(errs...)
}
