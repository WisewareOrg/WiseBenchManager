// Package builds holds what every finished build did and answers what the pages ask across builds.
package builds

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/upstream"
)

// period is how often finished builds are looked for.
const period = 15 * time.Second

// Build is one build as the pages' server lists it.
type Build struct {
	Job     string  `json:"job"`
	Number  int     `json:"number"`
	Board   string  `json:"board"`
	State   string  `json:"state"`
	Steps   []int   `json:"stepIds"`
	Commit  *string `json:"commit"`
	Running bool    `json:"runRunning"`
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
	Artifact(ctx context.Context, job string, number int, path string) (io.ReadCloser, error)
}

// Keeper reads each finished build once and keeps its record in memory; Jenkins holds the originals.
type Keeper struct {
	list    func(context.Context) ([]Build, error)
	jenkins Jenkins
	folder  string

	mu    sync.Mutex
	held  []held // the newest first
	ready bool
}

// New makes a Keeper. The folder holds files kept outside Jenkins, as <job>/<number>/<board>.tar.gz; empty for none.
func New(list func(context.Context) ([]Build, error), jenkins Jenkins, folder string) *Keeper {
	return &Keeper{list: list, jenkins: jenkins, folder: folder}
}

// Listed asks the pages' server which builds there are.
func Listed(pages *url.URL) func(context.Context) ([]Build, error) {
	return func(ctx context.Context) ([]Build, error) {
		ctx, cancel := context.WithTimeout(ctx, period)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, pages.JoinPath("/api/live").String()+"?t=core", nil)
		if err != nil {
			return nil, fmt.Errorf("asking for the builds: %w", err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("asking for the builds: %w", err)
		}
		defer res.Body.Close() //nolint:errcheck // the stream is left once its first message is read
		line, err := bufio.NewReader(res.Body).ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("reading the builds: %w", err)
		}
		var message struct {
			Payload struct {
				Builds []Build `json:"builds"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &message); err != nil {
			return nil, fmt.Errorf("reading the builds: %w", err)
		}
		return message.Payload.Builds, nil
	}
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
	listed, err := k.list(ctx)
	if err != nil {
		return err
	}
	k.mu.Lock()
	before := k.held
	k.mu.Unlock()
	var now []held
	var failed error
	for _, b := range listed {
		if b.State == "running" {
			continue
		}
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
	archive, err := k.jenkins.Artifact(ctx, b.Job, b.Number, "records/"+name)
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
	for _, h := range k.held {
		if h.job != job || h.board != board || h.number >= number || len(h.record.Calls) == 0 {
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
