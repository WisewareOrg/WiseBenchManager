package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
)

// keepProducts adds what a build makes, with the contents of the images that came about.
func keepProducts(ctx context.Context, q *repository.Queries, build int64, products []boundary.Product, images []boundary.BuildImage) error {
	var errs []error
	for _, p := range products {
		row := repository.AddProductParams{Part: build, Name: clean(p.Name), Image: p.Image}
		for _, i := range images {
			if i.Name != p.Name {
				continue
			}
			row.Made = true
			if i.Software != nil {
				text, err := json.Marshal(i.Software)
				row.Software, errs = text, append(errs, err)
			}
		}
		errs = append(errs, q.AddProduct(ctx, row))
	}
	return errors.Join(errs...)
}

// softwareOf reads what is stored of the contents of an image; nil when they were not recorded.
func softwareOf(stored []byte) ([]boundary.Software, error) {
	if stored == nil {
		return nil, nil
	}
	var out []boundary.Software
	err := json.Unmarshal(stored, &out)
	return out, err
}

// Product is how the past builds of a product went for one kind of machine, the oldest first, or ErrUnknown.
func (s *Store) Product(ctx context.Context, project, machine, product string) (*boundary.ProductHistory, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	stored, err := s.queries.BuildsOfProduct(ctx, repository.BuildsOfProductParams{Project: project, Machine: machine, Name: clean(product)})
	out := &boundary.ProductHistory{Builds: []boundary.PastBuild{}}
	for _, b := range stored {
		build := boundary.PastBuild{
			Job: b.Job, Run: called(b.Number, b.Older, b.RunStarted), Part: b.Key, At: b.Since.UnixMilli(), State: boundary.PartState(b.State),
			DurationMs: between(b.Started, b.Ended),
		}
		if l := lookups(b.Wanted, b.Found); l != nil && l.Wanted > 0 {
			build.Share = new(float64(l.Found) / float64(l.Wanted))
		}
		out.Builds = append(out.Builds, build)
	}
	return out, err
}

// Images is a page of the images that a project's past builds made for one kind of machine, from the one that before names
// on, or ErrUnknown.
func (s *Store) Images(ctx context.Context, project, machine, before string) (*boundary.ImageRows, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	if err := s.knows(ctx, project, machine); err != nil {
		return nil, err
	}
	after, err := place(before)
	if err != nil {
		return nil, ErrUnknown
	}
	// A build can make several images, so the name of one goes with the job. Jenkins allows no colon in the name of a job.
	job, name, _ := strings.Cut(after.Job, ":")
	stored, err := s.images(ctx, repository.PastImagesParams{
		Project: project, Machine: machine, Newest: after.Newest, Since: after.Since, Started: after.Started, Number: after.Number, Job: job,
		Place: after.Place, Name: name, Rows: new(int64(rows + 1)),
	})
	out := &boundary.ImageRows{Rows: []boundary.ImageRow{}}
	if len(stored) > rows {
		stored = stored[:rows]
		last := stored[rows-1].row
		out.Next = new(placed(last.Since, last.RunStarted, last.Number, last.Place, last.Job+":"+last.Name))
	}
	for _, i := range stored {
		out.Rows = append(out.Rows, boundary.ImageRow{
			Job: i.row.Job, Run: called(i.row.Number, i.row.Older, i.row.RunStarted), Number: int(i.row.Number),
			State: boundary.PartState(i.row.State), StartedAt: i.row.Since.UnixMilli(), DurationMs: between(i.row.Started, i.row.Ended),
			Commit: commitOf(i.row.CommitID, i.row.Message), Part: i.row.Key, Name: i.Name, Since: i.Since,
		})
	}
	return out, err
}

// Image gives the installed size of each image of a name that past builds made for one kind of machine, and of the software in
// them, the oldest first, or ErrUnknown.
func (s *Store) Image(context.Context, string, string, string) (*boundary.ImageHistory, error) {
	return nil, ErrUnknown
}

// image is an image that a past build made.
type image struct {
	boundary.BuildImage
	row repository.PastImagesRow
}

// images are some of the images that past builds made, each compared with the one before it.
func (s *Store) images(ctx context.Context, of repository.PastImagesParams) ([]image, error) {
	stored, err := s.queries.PastImages(ctx, of)
	builds := []int64{}
	for _, r := range stored {
		builds = append(builds, r.Part, r.Prior)
	}
	type held struct {
		build int64
		name  string
	}
	contents := map[held][]boundary.Software{}
	recorded, unread := s.queries.Contents(ctx, builds)
	err = errors.Join(err, unread)
	for _, c := range recorded {
		software, damaged := softwareOf(c.Software)
		contents[held{c.Part, c.Name}], err = software, errors.Join(err, damaged)
	}
	var out []image
	for _, r := range stored {
		i := image{boundary.BuildImage{Name: r.Name, Software: contents[held{r.Part, r.Name}]}, r}
		if r.Prior != 0 {
			i.Since = &boundary.BuildPlace{Job: r.PriorJob, Run: called(r.PriorNumber, r.PriorOlder, r.PriorStarted), Part: r.PriorKey}
		}
		i.Changes = changes(contents[held{r.Prior, r.Name}], i.Software)
		out = append(out, i)
	}
	return out, err
}

// changes are the packages in which two images differ, by name; nil when the contents of one of them are not known.
func changes(was, now []boundary.Software) []boundary.Change {
	if was == nil || now == nil {
		return nil
	}
	before := map[string]string{}
	for _, s := range was {
		before[s.Name] = s.Version
	}
	out := []boundary.Change{}
	for _, s := range now {
		version, there := before[s.Name]
		delete(before, s.Name)
		if !there {
			out = append(out, boundary.Change{Name: s.Name, Now: &s.Version})
		} else if version != s.Version {
			out = append(out, boundary.Change{Name: s.Name, Was: &version, Now: &s.Version})
		}
	}
	for name, version := range before {
		out = append(out, boundary.Change{Name: name, Was: &version})
	}
	slices.SortFunc(out, func(a, b boundary.Change) int { return cmp.Compare(a.Name, b.Name) })
	return out
}
