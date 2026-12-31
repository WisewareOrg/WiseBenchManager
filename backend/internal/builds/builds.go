// Package builds holds what every finished build did and answers what the pages ask across builds.
package builds

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
)

// Period is how often to look for finished builds.
const Period = 5 * time.Second

// Build is a build that has ended or that one of its tasks already failed.
type Build struct {
	Job    string
	Number int
	// Page is what addresses it within its run: its board type, with ~2 added for a second build of it.
	Page   string
	Calls  []records.Call
	Commit *string
	// Archived says that its run archived the build's own files.
	Archived bool
	// Over says that its run is over, so that nothing here changes again.
	Over bool
}

type key struct {
	job    string
	number int
	page   string
}

type held struct {
	key
	record *boundary.BuildRecord
	files  records.Files
	// read says that the files need not be asked for again, and final that the record cannot change either.
	read, final bool
}

// Files gives a file a run archived.
type Files interface {
	Artifact(ctx context.Context, job string, number int, path string) (io.ReadCloser, int64, error)
}

// Keeper holds the record of each finished build in memory; Jenkins holds the originals.
type Keeper struct {
	list  func() (all []Build, read bool)
	files Files

	mu    sync.Mutex
	held  []held // the newest first
	ready bool
}

// New makes a Keeper of the builds that list gives, the newest first, once it says that they have been read.
func New(list func() (all []Build, read bool), files Files) *Keeper {
	return &Keeper{list: list, files: files}
}

// Refresh makes the record of each build listed, again on every pass until its run is over, and drops those Jenkins no
// longer has. A build whose files cannot be read shows without them, and they are asked for again.
func (k *Keeper) Refresh(ctx context.Context) {
	listed, read := k.list()
	if !read {
		return
	}
	k.mu.Lock()
	before := k.held
	k.mu.Unlock()
	var now []held
	for _, b := range listed {
		h := held{key: key{b.Job, b.Number, b.Page}}
		if i := slices.IndexFunc(before, func(o held) bool { return o.key == h.key }); i >= 0 {
			h = before[i]
		}
		if !h.final {
			k.make(ctx, b, &h)
		}
		now = append(now, h)
	}
	k.mu.Lock()
	k.held, k.ready = now, true
	k.mu.Unlock()
}

func (k *Keeper) make(ctx context.Context, b Build, h *held) {
	if !h.read {
		files, err := k.filesOf(ctx, b)
		if err != nil {
			log.Printf("the files of %s #%d for %s: %v", b.Job, b.Number, b.Page, err)
		}
		h.files, h.read = files, err == nil && (b.Archived || b.Over)
	}
	h.record = records.New(b.Calls, h.files, b.Commit)
	h.final = h.read && b.Over
	if h.final {
		h.files = nil
	}
}

// ArchivePath is where a run archives the files of one of its builds.
func ArchivePath(page string) string { return "records/" + page + ".tar.gz" }

// filesOf is what the run archived of the build's own files. None is no error, and neither is a damaged
// archive, since asking again would give the same.
func (k *Keeper) filesOf(ctx context.Context, b Build) (records.Files, error) {
	if !b.Archived {
		return nil, nil
	}
	file, _, err := k.files.Artifact(ctx, b.Job, b.Number, ArchivePath(b.Page))
	if err != nil {
		return nil, err
	}
	packed, err := io.ReadAll(file)
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	files, err := records.ReadArchive(packed)
	if err != nil {
		log.Printf("%s #%d for %s: %v", b.Job, b.Number, b.Page, err)
	}
	return files, nil
}

// Missing lists every recipe that was built more than once, the one that cost most first; nil before the builds have been
// read.
func (k *Keeper) Missing() []boundary.Missing {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.ready {
		return nil
	}
	return slices.DeleteFunc(k.missing(), func(m boundary.Missing) bool { return m.Built < 2 })
}

func (k *Keeper) missing() []boundary.Missing {
	by, of := map[string]*boundary.Missing{}, 0
	for _, h := range k.held {
		if len(h.record.Calls) == 0 {
			continue
		}
		of++
		for recipe, b := range records.Built(h.record) {
			m := by[recipe]
			if m == nil {
				m = &boundary.Missing{Recipe: recipe, Layer: records.Layer(h.record, recipe), Last: boundary.LastBuild{Job: h.job, Number: h.number, Page: h.page}}
				by[recipe] = m
			}
			m.Built++
			m.SpentMs += b.Spent
		}
	}
	out := []boundary.Missing{}
	for _, m := range by {
		m.Of = of
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b boundary.Missing) int {
		return cmp.Or(cmp.Compare(b.SpentMs, a.SpentMs), cmp.Compare(a.Recipe, b.Recipe))
	})
	return out
}
