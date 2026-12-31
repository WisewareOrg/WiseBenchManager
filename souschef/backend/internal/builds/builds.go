// Package builds holds what every finished build did and answers what the pages ask across builds.
package builds

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/records"
)

// period is how often finished builds are looked for.
const period = 5 * time.Second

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
	list   func() (all []Build, read bool)
	files  Files
	folder string

	mu    sync.Mutex
	held  []held // the newest first
	ready bool
}

// New makes a Keeper of the builds that list gives, the newest first, once it says that they have been read. The folder
// holds files kept outside Jenkins, as <job>/<number>/<board type>.tar.gz; empty for none.
func New(list func() (all []Build, read bool), files Files, folder string) *Keeper {
	return &Keeper{list: list, files: files, folder: folder}
}

// Run keeps the records current until the context ends. A pass that finds nothing new asks for nothing.
func (k *Keeper) Run(ctx context.Context) {
	for ctx.Err() == nil {
		k.Refresh(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(period):
		}
	}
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

// filesOf is what the run archived of the build's own files, or what the folder holds of them. None is no error, and
// neither is a damaged archive, since asking again would give the same.
func (k *Keeper) filesOf(ctx context.Context, b Build) (records.Files, error) {
	var file io.ReadCloser
	var err error
	if b.Archived {
		file, _, err = k.files.Artifact(ctx, b.Job, b.Number, ArchivePath(b.Page))
	} else {
		file, err = os.OpenInRoot(k.folder, filepath.Join(b.Job, strconv.Itoa(b.Number), b.Page+".tar.gz"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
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

// Of is one build's record and what changed since the build before.
func (k *Keeper) Of(job string, number int, page string) boundary.RecordState {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := slices.IndexFunc(k.held, func(h held) bool { return h.key == key{job, number, page} })
	if i < 0 && !k.ready {
		return boundary.RecordState{Status: boundary.RecordStatusPending}
	}
	if i < 0 || len(k.held[i].record.Calls) == 0 {
		return boundary.RecordState{Status: boundary.RecordStatusNone}
	}
	r := k.held[i].record
	a := &boundary.ReadyRecord{Record: *r, Built: []boundary.Missing{}, EarlierCompiled: []int{}}
	compare(a, k.held, k.held[i].key)
	own := records.Built(r)
	for _, m := range k.missing(func(h held) bool { return h.job == job && h.page == page && h.number <= number }) {
		if b, built := own[m.Recipe]; built {
			m.SpentMs, m.How = b.Spent, &b.How
			a.Built = append(a.Built, m)
		}
	}
	slices.SortStableFunc(a.Built, func(x, y boundary.Missing) int { return cmp.Compare(y.SpentMs, x.SpentMs) })
	return boundary.RecordState{Status: boundary.RecordStatusReady, Ready: a}
}

// compare says what differs from the builds of the same board before this one.
func compare(a *boundary.ReadyRecord, all []held, this key) {
	r := &a.Record
	for _, h := range all {
		if h.job != this.job || h.page != this.page || h.number >= this.number || len(h.record.Calls) == 0 {
			continue
		}
		a.EarlierCompiled = append(a.EarlierCompiled, compiled(h.record))
		if a.Layers == nil {
			a.Layers = since(h, records.Layers(h.record, r))
		}
		if was, is := records.Image(h.record), records.Image(r); a.Image == nil && was != nil && is != nil {
			a.Image = since(h, records.Packages(was, is))
			a.Image.RootfsKib = was.RootfsKib
		}
	}
}

func since(h held, changes []boundary.Change) *boundary.Since {
	return &boundary.Since{
		Number: h.number, DurationMs: records.Duration(h.record), Commit: h.record.Commit, Changes: changes,
	}
}

func compiled(r *boundary.BuildRecord) int {
	n := 0
	for _, b := range records.Built(r) {
		if b.How == boundary.HowCompiled {
			n++
		}
	}
	return n
}

// Missing lists every recipe that was built more than once, the one that cost most first; nil before the builds have been
// read.
func (k *Keeper) Missing() []boundary.Missing {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.ready {
		return nil
	}
	return slices.DeleteFunc(k.missing(func(held) bool { return true }), func(m boundary.Missing) bool { return m.Built < 2 })
}

func (k *Keeper) missing(in func(held) bool) []boundary.Missing {
	by, of := map[string]*boundary.Missing{}, 0
	for _, h := range k.held {
		if !in(h) || len(h.record.Calls) == 0 {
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
