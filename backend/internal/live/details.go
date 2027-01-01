package live

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
)

// recordsOf begins the path of every file that the pipeline keeps for Souschef.
const recordsOf = "records/"

// made is what the builds of a run did, by their part.
type made struct {
	details map[string]boundary.BuildDetail
	// graphs and signatures are of the builds that recorded them.
	graphs     map[string]boundary.Graph
	signatures map[string]records.Signatures
	// as is how a build stood when all that there was of it had been read: when it ended, and where its files are.
	as map[string]string
}

func newMade() *made {
	return &made{map[string]boundary.BuildDetail{}, map[string]boundary.Graph{}, map[string]records.Signatures{}, map[string]string{}}
}

// detail makes the detail of each build that has ended, unless nothing has changed since it was made. All the files it
// needs have to come within a limit. Where they cannot be read it does without them, and gives the error.
func (l *Live) detail(ctx context.Context, limit time.Duration, from runs.Source, run *boundary.Run, out *made) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var calls map[string][]*bitbake.Call
	var errs []error
	for _, b := range run.Builds {
		archive := archiveOf(run, b)
		now := fmt.Sprint(b.EndedAt, " ", archive)
		if b.EndedAt == 0 || out.as[b.Key] == now {
			continue
		}
		if calls == nil {
			calls = runs.Calls(from)
		}
		files, err := l.files(ctx, run, archive)
		out.details[b.Key] = records.Detail(b, calls[b.Key], files)
		if signatures := files.Signatures(); signatures != nil {
			out.graphs[b.Key], out.signatures[b.Key] = signatures.Graph(), signatures
		}
		if err == nil {
			out.as[b.Key] = now
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// archiveOf is where a run keeps the files of a build, by the kind of machine and, for a second build of it, its number;
// empty when it keeps none. A build inside a test has none.
func archiveOf(run *boundary.Run, of boundary.Build) string {
	if of.Inside != nil || of.Machine == nil {
		return ""
	}
	name, n := recordsOf+*of.Machine, 1
	for _, b := range run.Builds {
		if b.Key == of.Key {
			break
		}
		if b.Inside == nil && b.Machine != nil && *b.Machine == *of.Machine {
			n++
		}
	}
	if n > 1 {
		name = fmt.Sprintf("%s~%d", name, n)
	}
	name += ".tar.gz"
	if !slices.ContainsFunc(run.Files, func(f boundary.File) bool { return f.Path == name && !f.Deleted }) {
		return ""
	}
	return name
}

// files unpacks an archive of a run. One that is damaged, or that Jenkins no longer has, is as good as none: asking again
// would give the same.
func (l *Live) files(ctx context.Context, run *boundary.Run, archive string) (records.Files, error) {
	if archive == "" {
		return nil, nil
	}
	file, _, err := l.jenkins.Artifact(ctx, run.Job, run.Number, archive)
	if err != nil {
		return nil, optional(err)
	}
	packed, err := io.ReadAll(file)
	if errors.Join(err, file.Close()) != nil {
		return nil, fmt.Errorf("%s broke off", archive)
	}
	files, err := records.ReadArchive(packed)
	if err != nil {
		log.Printf("%s of %s #%d: %v", archive, run.Job, run.Number, err)
	}
	return files, nil
}

// richer adds to what was known of some builds what was found now, and keeps what that no longer tells: Jenkins can have
// deleted the files since.
func richer(was, now map[string]boundary.BuildDetail) map[string]boundary.BuildDetail {
	out := map[string]boundary.BuildDetail{}
	maps.Copy(out, was)
	for part, d := range now {
		old := out[part]
		if old.Load != nil && d.Load == nil || old.Steps != nil && d.Steps == nil {
			d.Steps, d.Load = old.Steps, old.Load
		}
		if d.Missed == nil {
			d.Missed = old.Missed
		}
		if d.Rebuilt == nil {
			d.Rebuilt = old.Rebuilt
		}
		d.Rebuilt = kept(old.Rebuilt, d.Rebuilt, func(was, now boundary.Rebuilt) bool { return was.Software == now.Software && was.Causes != nil })
		d.Images = kept(old.Images, d.Images, func(was, now boundary.BuildImage) bool { return was.Name == now.Name && now.Software == nil })
		out[part] = d
	}
	return out
}

// kept is the list of now, with what was known before in the place of what tells less.
func kept[T any](was, now []T, better func(was, now T) bool) []T {
	out := slices.Clone(now)
	for i := range out {
		for _, old := range was {
			if better(old, out[i]) {
				out[i] = old
			}
		}
	}
	return out
}
