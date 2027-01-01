package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

// pieceIn is a piece of software in an image, with all its packages together.
type pieceIn struct {
	Software string `json:"software"`
	// Version is all that its packages have, which is mostly one.
	Version string `json:"version"`
	// Bytes is its installed size; nil when the sizes in its image were not recorded.
	Bytes *int64 `json:"bytes"`
}

// summed puts the packages of an image together by what they were built from, by name.
func summed(packages []boundary.Software) []pieceIn {
	of := map[string][]boundary.Software{}
	for _, p := range packages {
		of[p.Software] = append(of[p.Software], p)
	}
	out := []pieceIn{}
	for _, name := range slices.Sorted(maps.Keys(of)) {
		sum, versions := new(int64(0)), []string{}
		for _, p := range of[name] {
			versions = append(versions, p.Version)
			if p.Bytes == nil || sum == nil {
				sum = nil
			} else {
				*sum += *p.Bytes
			}
		}
		slices.Sort(versions)
		out = append(out, pieceIn{name, strings.Join(slices.Compact(versions), ", "), sum})
	}
	return out
}

// piecesOf reads what is stored of the software in an image; nil when that was not recorded.
func piecesOf(stored []byte) ([]pieceIn, error) {
	if stored == nil {
		return nil, nil
	}
	var out []pieceIn
	err := json.Unmarshal(stored, &out)
	return out, err
}

// sized says whether the sizes of the software in an image are known.
func sized(pieces []pieceIn) bool {
	return pieces != nil && !slices.ContainsFunc(pieces, func(p pieceIn) bool { return p.Bytes == nil })
}

// resized are the pieces in which two images differ, the greatest change in size first; nil when the contents of one of them
// are not known. Without the sizes of both it goes by the versions alone.
func resized(was, now []pieceIn) []boundary.SoftwareChange {
	if was == nil || now == nil {
		return nil
	}
	known := sized(was) && sized(now)
	before := map[string]pieceIn{}
	for _, p := range was {
		before[p.Software] = p
	}
	out := []boundary.SoftwareChange{}
	add := func(software string, was, now *string, grew int64) {
		change := boundary.SoftwareChange{Software: software, Was: was, Now: now}
		if known {
			change.Grew = &grew
		}
		out = append(out, change)
	}
	size := func(p pieceIn) int64 { return *cmp.Or(p.Bytes, new(int64(0))) }
	for _, p := range now {
		old, there := before[p.Software]
		delete(before, p.Software)
		grew := size(p) - size(old)
		if !there {
			add(p.Software, nil, &p.Version, grew)
		} else if old.Version != p.Version || known && grew != 0 {
			add(p.Software, &old.Version, &p.Version, grew)
		}
	}
	for _, p := range before {
		add(p.Software, &p.Version, nil, -size(p))
	}
	amount := func(c boundary.SoftwareChange) int64 {
		grew := *cmp.Or(c.Grew, new(int64(0)))
		return max(grew, -grew)
	}
	slices.SortFunc(out, func(a, b boundary.SoftwareChange) int {
		return cmp.Or(cmp.Compare(amount(b), amount(a)), cmp.Compare(a.Software, b.Software))
	})
	return out
}

// Image gives the installed size of each image of a name that past builds made for one kind of machine, and of the software in
// them, the oldest first, or ErrUnknown.
func (s *Store) Image(ctx context.Context, project, machine, name string) (*boundary.ImageHistory, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	stored, err := s.queries.ImagesOfName(ctx, repository.ImagesOfNameParams{Project: project, Machine: machine, Name: clean(name)})
	if err == nil && len(stored) == 0 {
		err = ErrUnknown
	}
	out := &boundary.ImageHistory{Images: []boundary.PastImage{}}
	contents := [][]pieceIn{}
	for _, i := range stored {
		pieces, damaged := piecesOf(i.Pieces)
		err = errors.Join(err, damaged)
		contents = append(contents, pieces)
		out.Images = append(out.Images, boundary.PastImage{
			Job: i.Job, Run: called(i.Number, i.Older, i.RunStarted), Part: i.Key, At: i.Since.UnixMilli(), Bytes: i.Bytes, Sized: sized(pieces),
		})
	}
	out.Software = followed(contents)
	return out, err
}

// followed follows each piece of software through some images, by its size in the last one whose sizes are known. An image
// without them tells nothing.
func followed(images [][]pieceIn) []boundary.SoftwareHistory {
	histories := map[string]boundary.SoftwareHistory{}
	latest := -1
	for n, pieces := range images {
		if !sized(pieces) {
			continue
		}
		latest = n
		for _, p := range pieces {
			if _, there := histories[p.Software]; !there {
				histories[p.Software] = boundary.SoftwareHistory{Software: p.Software, Bytes: make([]*int64, len(images))}
			}
			histories[p.Software].Bytes[n] = p.Bytes
		}
	}
	if latest < 0 {
		return []boundary.SoftwareHistory{}
	}
	for _, p := range images[latest] {
		h := histories[p.Software]
		h.Version = &p.Version
		histories[p.Software] = h
	}
	// What the last one does not hold comes after even what has no size in it.
	size := func(h boundary.SoftwareHistory) int64 { return *cmp.Or(h.Bytes[latest], new(int64(-1))) }
	return slices.SortedFunc(maps.Values(histories), func(a, b boundary.SoftwareHistory) int {
		return cmp.Or(cmp.Compare(size(b), size(a)), cmp.Compare(a.Software, b.Software))
	})
}
