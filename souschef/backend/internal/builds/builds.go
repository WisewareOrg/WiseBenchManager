// Package builds holds what every finished build did and answers what the pages ask across builds.
package builds

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// period is how often finished builds are looked for.
const period = 15 * time.Second

// Build is a build that is over.
type Build struct {
	Job    string
	Number int
	Board  string
	// Steps are the ids of the steps that ran BitBake.
	Steps  []int
	Commit *string
	// Running says that the run it is part of still goes on, so its files may not be archived yet.
	Running bool
}

type key struct {
	job    string
	number int
	board  string
}

type held struct {
	key
	record  *records.Record
	settled bool
}

// Jenkins is what builds reads from Jenkins.
type Jenkins interface {
	StepLog(ctx context.Context, job string, number, step int) (string, error)
	Artifact(ctx context.Context, job string, number int, path string) (io.ReadCloser, int64, error)
}

// Keeper reads each finished build once and keeps its record in memory; Jenkins holds the originals.
type Keeper struct {
	list    func(context.Context) []Build
	jenkins Jenkins
	folder  string

	mu    sync.Mutex
	held  []held // the newest first
	ready bool
}

// New makes a Keeper of the builds that list gives, the newest first. The folder holds files kept outside Jenkins, as <job>/<number>/<board>.tar.gz; empty for none.
func New(list func(context.Context) []Build, jenkins Jenkins, folder string) *Keeper {
	return &Keeper{list: list, jenkins: jenkins, folder: folder}
}

// Run keeps the records current until the context ends.
func (k *Keeper) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := k.Refresh(ctx); err != nil {
			log.Print(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(period):
		}
	}
}

// Refresh reads the finished builds that are not held yet and drops those Jenkins no longer has.
func (k *Keeper) Refresh(ctx context.Context) error {
	listed := k.list(ctx)
	k.mu.Lock()
	before := k.held
	k.mu.Unlock()
	var now []held
	var failed error
	for _, b := range listed {
		at := key{b.Job, b.Number, b.Board}
		i := slices.IndexFunc(before, func(h held) bool { return h.key == at })
		if i >= 0 && before[i].settled {
			now = append(now, before[i])
			continue
		}
		r, err := k.read(ctx, b)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s #%d for %s: %w", b.Job, b.Number, b.Board, err))
			continue
		}
		now = append(now, held{at, r, !b.Running})
	}
	k.mu.Lock()
	k.held, k.ready = now, true
	k.mu.Unlock()
	return failed
}

func (k *Keeper) read(ctx context.Context, b Build) (*records.Record, error) {
	calls := []*records.Call{}
	for _, step := range b.Steps {
		text, err := k.jenkins.StepLog(ctx, b.Job, b.Number, step)
		if errors.Is(err, upstream.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if c := records.ParseConsole(strconv.Itoa(step), text); c != nil {
			calls = append(calls, c)
		}
	}
	files, err := k.kept(ctx, b)
	if err != nil {
		return nil, err
	}
	return records.New(calls, files, b.Commit), nil
}

// kept is what the run archived of the build's own files, or what the folder holds of them; none is no error.
func (k *Keeper) kept(ctx context.Context, b Build) (records.Files, error) {
	name := b.Board + ".tar.gz"
	archive, _, err := k.jenkins.Artifact(ctx, b.Job, b.Number, "records/"+name)
	if errors.Is(err, upstream.ErrNotFound) && k.folder != "" {
		archive, err = os.OpenInRoot(k.folder, filepath.Join(b.Job, strconv.Itoa(b.Number), name))
	}
	if errors.Is(err, upstream.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return records.Files{}, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := records.ReadArchive(archive)
	return files, errors.Join(err, archive.Close())
}

// Since is what differs from an earlier build.
type Since struct {
	Number    int              `json:"number"`
	Duration  int64            `json:"duration_ms"`
	Commit    *string          `json:"commit"`
	RootfsKiB int64            `json:"rootfs_kib"`
	Changes   []records.Change `json:"changes"`
}

// Answer is a build's record and how it stands among the builds of its board.
type Answer struct {
	Status string          `json:"status"`
	Record *records.Record `json:"record,omitempty"`
	// Built is the recipes the cache did not hold, the one that took longest first.
	Built []Missing `json:"built"`
	// Layers compares with the build before; Image with the last build before whose image contents were kept.
	Layers *Since `json:"layers"`
	Image  *Since `json:"image"`
	// EarlierCompiled counts the recipes the builds before had to compile.
	EarlierCompiled []int `json:"earlierCompiled"`
}

// Of is one build's record and what changed since the build before.
func (k *Keeper) Of(job string, number int, board string) Answer {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := slices.IndexFunc(k.held, func(h held) bool { return h.key == key{job, number, board} })
	if i < 0 && !k.ready {
		return Answer{Status: "pending"}
	}
	if i < 0 || len(k.held[i].record.Calls) == 0 {
		return Answer{Status: "none"}
	}
	r := k.held[i].record
	a := Answer{Status: "ready", Record: r, Built: []Missing{}, EarlierCompiled: []int{}}
	a.compare(k.held, k.held[i].key)
	own := r.Built()
	for _, m := range k.missing(func(h held) bool { return h.job == job && h.board == board && h.number <= number }) {
		if b, built := own[m.Recipe]; built {
			m.Spent, m.How = b.Spent, b.How
			a.Built = append(a.Built, m)
		}
	}
	slices.SortStableFunc(a.Built, func(x, y Missing) int { return cmp.Compare(y.Spent, x.Spent) })
	return a
}

// compare says what differs from the builds of the same board before this one.
func (a *Answer) compare(all []held, this key) {
	r := a.Record
	for _, h := range all {
		if h.job != this.job || h.board != this.board || h.number >= this.number || len(h.record.Calls) == 0 {
			continue
		}
		a.EarlierCompiled = append(a.EarlierCompiled, compiled(h.record))
		if a.Layers == nil {
			a.Layers = since(h, records.Layers(h.record, r))
		}
		if was, is := h.record.Image(), r.Image(); a.Image == nil && was != nil && is != nil {
			a.Image = since(h, records.Packages(was, is))
			a.Image.RootfsKiB = was.RootfsKiB
		}
	}
}

func since(h held, changes []records.Change) *Since {
	return &Since{Number: h.number, Duration: h.record.Duration(), Commit: h.record.Commit, Changes: changes}
}

func compiled(r *records.Record) int {
	recipes := map[string]bool{}
	for _, c := range r.Calls {
		for _, t := range c.Tasks {
			if t.Name == "compile" {
				recipes[t.Recipe] = true
			}
		}
	}
	return len(recipes)
}

// Missing is a recipe the cache did not hold: in how many of the builds, and the task time that cost.
type Missing struct {
	Recipe string `json:"recipe"`
	Layer  string `json:"layer"`
	Built  int    `json:"built"`
	Of     int    `json:"of"`
	Spent  int64  `json:"spent_ms"`
	Last   Last   `json:"last"`
	// How it was built in the build asked about; empty over many builds.
	How string `json:"how,omitempty"`
}

// Last is the newest build that had to build the recipe.
type Last struct {
	Job    string `json:"job"`
	Number int    `json:"number"`
	Board  string `json:"board"`
}

// Missing lists every recipe that was built more than once, the one that cost most first.
func (k *Keeper) Missing() []Missing {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.DeleteFunc(k.missing(func(held) bool { return true }), func(m Missing) bool { return m.Built < 2 })
}

func (k *Keeper) missing(in func(held) bool) []Missing {
	by, of := map[string]*Missing{}, 0
	for _, h := range k.held {
		if !in(h) || len(h.record.Calls) == 0 {
			continue
		}
		of++
		for recipe, b := range h.record.Built() {
			m := by[recipe]
			if m == nil {
				m = &Missing{Recipe: recipe, Layer: h.record.Layer(recipe), Last: Last{h.job, h.number, h.board}}
				by[recipe] = m
			}
			m.Built++
			m.Spent += b.Spent
		}
	}
	out := []Missing{}
	for _, m := range by {
		m.Of = of
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Missing) int {
		return cmp.Or(cmp.Compare(b.Spent, a.Spent), cmp.Compare(a.Recipe, b.Recipe))
	})
	return out
}
