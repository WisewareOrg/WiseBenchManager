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
			row.Made, row.Bytes = true, i.Bytes
			if i.Software != nil {
				packages, unwritten := json.Marshal(i.Software)
				pieces, unsummed := json.Marshal(summed(i.Software))
				row.Software, row.Pieces, errs = packages, pieces, append(errs, unwritten, unsummed)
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
	stored, builds, err := s.pastImages(ctx, repository.PastImagesParams{
		Project: project, Machine: machine, Newest: after.Newest, Since: after.Since, Started: after.Started, Number: after.Number, Job: job,
		Place: after.Place, Name: name, Rows: new(int64(rows + 1)),
	})
	pieces := map[held][]pieceIn{}
	recorded, unread := s.queries.Pieces(ctx, builds)
	err = errors.Join(err, unread)
	for _, p := range recorded {
		of, damaged := piecesOf(p.Pieces)
		pieces[held{p.Part, p.Name}], err = of, errors.Join(err, damaged)
	}
	out := &boundary.ImageRows{Rows: []boundary.ImageRow{}}
	if len(stored) > rows {
		stored = stored[:rows]
		last := stored[rows-1]
		out.Next = new(placed(last.Since, last.RunStarted, last.Number, last.Place, last.Job+":"+last.Name))
	}
	for _, r := range stored {
		was, now := pieces[held{r.Prior, r.Name}], pieces[held{r.Part, r.Name}]
		row := boundary.ImageRow{
			Job: r.Job, Run: called(r.Number, r.Older, r.RunStarted), Number: int(r.Number), State: boundary.PartState(r.State),
			StartedAt: r.Since.UnixMilli(), DurationMs: between(r.Started, r.Ended), Commit: commitOf(r.CommitID, r.Message), Part: r.Key,
			Name: r.Name, Bytes: r.Bytes, Since: priorOf(r), Sized: sized(was) && sized(now), Changes: resized(was, now),
		}
		if r.Bytes != nil && r.PriorBytes != nil {
			row.Grew = new(*r.Bytes - *r.PriorBytes)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, err
}

// held is an image that a build made.
type held struct {
	build int64
	name  string
}

// pastImages are some of the images that past builds made, and the builds that made them and those before them.
func (s *Store) pastImages(ctx context.Context, of repository.PastImagesParams) ([]repository.PastImagesRow, []int64, error) {
	stored, err := s.queries.PastImages(ctx, of)
	builds := []int64{}
	for _, r := range stored {
		builds = append(builds, r.Part, r.Prior)
	}
	return stored, builds, err
}

// priorOf is the build that made the image before one; nil when there is none.
func priorOf(r repository.PastImagesRow) *boundary.BuildPlace {
	if r.Prior == 0 {
		return nil
	}
	return &boundary.BuildPlace{Job: r.PriorJob, Run: called(r.PriorNumber, r.PriorOlder, r.PriorStarted), Part: r.PriorKey}
}

// images are those that a past build made, by name, each compared by its packages with the one before it.
func (s *Store) images(ctx context.Context, project, machine string, build int64) ([]boundary.BuildImage, error) {
	stored, builds, err := s.pastImages(ctx, repository.PastImagesParams{Project: project, Machine: machine, Build: &build, Newest: true})
	contents := map[held][]boundary.Software{}
	recorded, unread := s.queries.Contents(ctx, builds)
	err = errors.Join(err, unread)
	for _, c := range recorded {
		software, damaged := softwareOf(c.Software)
		contents[held{c.Part, c.Name}], err = software, errors.Join(err, damaged)
	}
	out := []boundary.BuildImage{}
	for _, r := range slices.Backward(stored) {
		software := contents[held{r.Part, r.Name}]
		out = append(out, boundary.BuildImage{
			Name: r.Name, Bytes: r.Bytes, Software: software, Since: priorOf(r), Changes: changes(contents[held{r.Prior, r.Name}], software),
		})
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
