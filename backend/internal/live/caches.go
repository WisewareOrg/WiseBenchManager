package live

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	// restock is how often the build caches are read while a screen shows them, from the start of one reading to the next.
	// A reading may take as long as one of Jenkins, so that a change shows within 10 s.
	restock = 5 * time.Second
	// fresh is how long what was read of a build cache is taken to be current.
	fresh = 10 * time.Second
)

// stock is what was last read of a build cache.
type stock struct {
	bytes, left *int64
	// software is the space of each piece, the most first; nil when that is not known.
	software []boundary.SoftwareSpace
	// read is when that was, and zero until it has been read once.
	read console.Time
	// lost says why it could not be read the last time.
	lost string
}

// Watch notes that a screen shows what goes on, until leave is called. The build caches are read only for those.
func (l *Live) Watch() (leave func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.screens++
	if l.screens == 1 {
		close(l.watched)
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.screens--
		if l.screens == 0 {
			l.watched = make(chan struct{})
		}
	}
}

// tend reads the build caches again and again while a screen shows them, until the context ends.
func (l *Live) tend(ctx context.Context) {
	for ctx.Err() == nil {
		l.mu.Lock()
		watched := l.watched
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-watched:
		}
		next := time.After(restock)
		l.weigh(ctx)
		select {
		case <-ctx.Done():
		case <-next:
		}
	}
}

// weigh reads every build cache, each on its own, so that one that fails or hangs marks no other.
func (l *Live) weigh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	there, err := l.bakery.Caches(ctx)
	tell(&l.unlisted, "the build caches are not read", err)
	l.set(func() {
		if err != nil {
			for c, was := range l.caches {
				was.lost = l.unlisted
				l.caches[c] = was
			}
			return
		}
		now := map[upstream.Cache]stock{}
		for _, c := range there {
			now[c] = l.caches[c]
		}
		l.caches = now
	})
	var reading sync.WaitGroup
	for _, c := range there {
		reading.Go(func() {
			space, err := l.bakery.Space(ctx, c)
			l.set(func() {
				now := l.caches[c]
				tell(&now.lost, fmt.Sprintf("the build cache %s of %s is not read", c.Kind, c.Project), err)
				if err == nil {
					now.bytes, now.left, now.read = &space.Bytes, nil, console.Time(time.Now().UnixMilli())
					now.software = mostFirst(space.Software)
					if space.Limit != nil {
						now.left = new(max(0, *space.Limit-space.Bytes))
					}
				}
				l.caches[c] = now
			})
		})
	}
	reading.Wait()
}

// mostFirst lists the space of each piece of software, the most first; nil when that is not known.
func mostFirst(of map[string]int64) []boundary.SoftwareSpace {
	if of == nil {
		return nil
	}
	out := []boundary.SoftwareSpace{}
	for software, bytes := range of {
		out = append(out, boundary.SoftwareSpace{Software: software, Bytes: bytes})
	}
	slices.SortFunc(out, func(a, b boundary.SoftwareSpace) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Software, b.Software))
	})
	return out
}

// stocks are the build caches; nil until bakery has said once which there are.
func (l *Live) stocks() []boundary.Cache {
	if l.caches == nil {
		return nil
	}
	out := []boundary.Cache{}
	for c, s := range l.caches {
		shown := boundary.Cache{Project: c.Project, Kind: c.Kind, Bytes: s.bytes, Left: s.left, Software: s.software}
		if s.lost != "" || s.read != 0 && time.Since(time.UnixMilli(int64(s.read))) >= fresh {
			shown.Stale, shown.At = true, s.read
		}
		out = append(out, shown)
	}
	slices.SortFunc(out, func(a, b boundary.Cache) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Kind, b.Kind))
	})
	return out
}

// filesOf are the files of a run that Jenkins lists: what is known of each, or the path alone where the run has not been
// read yet.
func (l *Live) filesOf(run store.Key, as runs.Build) []boundary.File {
	if h := l.held[run]; h != nil && h.run.Files != nil {
		return h.run.Files
	}
	known := l.known[run].Files
	var out []boundary.File
	for _, a := range as.Artifacts {
		f := boundary.File{Path: a.Path}
		if i := slices.IndexFunc(known, func(k boundary.File) bool { return k.Path == a.Path }); i >= 0 {
			f.Size, f.Image = known[i].Size, known[i].Image
		}
		out = append(out, f)
	}
	return out
}

// images is the space that the images take up which Jenkins still keeps, by its latest list.
func (l *Live) images() boundary.KeptImages {
	out := boundary.KeptImages{Stale: !l.health.Ok}
	if l.listed == nil {
		return out
	}
	whole := true
	for run, as := range l.listed.runs {
		for _, f := range l.filesOf(run, as) {
			switch {
			case f.Deleted:
			case f.Image == nil:
				whole = whole && strings.HasPrefix(f.Path, recordsOf)
			case !*f.Image:
			case f.Size == nil:
				out.Count++
				out.SizeUnknown++
			default:
				out.Count++
				out.KnownBytes += *f.Size
			}
		}
	}
	if whole && out.SizeUnknown == 0 {
		out.Bytes = new(out.KnownBytes)
	}
	return out
}
