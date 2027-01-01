package records

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Task is a step of a piece of software.
type Task boundary.Lookup

// MarshalText writes a task as BitBake does, `<recipe>:do_<task>`.
func (t Task) MarshalText() ([]byte, error) { return []byte(t.Software + ":do_" + t.Step), nil }

// UnmarshalText reads a task as BitBake writes it.
func (t *Task) UnmarshalText(text []byte) error {
	t.Software, t.Step, _ = strings.Cut(string(text), ":do_")
	if t.Software == "" || t.Step == "" {
		return fmt.Errorf("%q is no task", text)
	}
	return nil
}

// distilled is what a pipeline keeps of BitBake's signatures in build.json. The README states its form.
type distilled struct {
	V      int        `json:"v"`
	Missed []Task     `json:"missed"`
	Tasks  Signatures `json:"tasks"`
}

// distilled reads build.json. What it gives is empty when there is none, or one that is damaged or of another version.
func (f Files) distilled() distilled {
	var out distilled
	if json.Unmarshal([]byte(f["build.json"]), &out) != nil || out.V != 1 {
		return distilled{}
	}
	return out
}

// missed are the outputs that a build did not find in the caches; nil when it missed some and nothing names them, or when
// nothing says whether it did.
func missed(counted *boundary.Lookups, named []Task) []boundary.Lookup {
	if named == nil && (counted == nil || counted.Found < counted.Wanted) {
		return nil
	}
	out := []boundary.Lookup{}
	for _, t := range named {
		out = append(out, boundary.Lookup(t))
	}
	return out
}

// images are those that a build made. Of one that failed or was stopped before its image was whole, the kept files can
// still hold the contents of an older image.
func images(of boundary.Build, calls []*bitbake.Call, files Files) []boundary.BuildImage {
	out := []boundary.BuildImage{}
	machine := ""
	for _, c := range calls {
		machine = cmp.Or(machine, c.Machine)
	}
	for _, p := range of.Products {
		made := of.State == boundary.PartStatePassed || slices.ContainsFunc(calls, func(c *bitbake.Call) bool { return c.Made(p.Name) })
		if p.Image && made {
			out = append(out, boundary.BuildImage{Name: p.Name, Software: files.software(machine, p.Name)})
		}
	}
	slices.SortFunc(out, func(a, b boundary.BuildImage) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// software is what Yocto's buildhistory lists for an image, by name; nil when that was not kept or is damaged. A line has
// the name a package is installed under, which can hold the version of a library, then its own name, that of its recipe,
// and its version. The packages of a kernel hold the version in their own name too.
func (f Files) software(machine, image string) []boundary.Software {
	at := path.Join("buildhistory/images", strings.ReplaceAll(machine, "-", "_"), "*", image, "installed-package-info.txt")
	names := slices.Sorted(maps.Keys(f))
	i := slices.IndexFunc(names, func(name string) bool {
		fits, err := path.Match(at, name)
		return err == nil && fits
	})
	if i < 0 {
		return nil
	}
	out := []boundary.Software{}
	for line := range strings.Lines(f[names[i]]) {
		words := strings.Fields(line)
		if len(words) < 4 {
			return nil
		}
		out = append(out, boundary.Software{Name: unversioned(words[1], words[3]), Software: words[2], Version: words[3]})
	}
	slices.SortFunc(out, func(a, b boundary.Software) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// unversioned is the name of a package without its version, so that an upgrade gives the same name. A name has the version
// as one of the words between its dashes, and only as far as the source of the software has it: `6.12.3` of `1:6.12.3+git`.
func unversioned(name, version string) string {
	_, after, epoch := strings.Cut(version, ":")
	if epoch {
		version = after
	}
	if i := strings.IndexAny(version, "+~-"); i >= 0 {
		version = version[:i]
	}
	words := slices.DeleteFunc(strings.Split(name, "-"), func(word string) bool { return word == version })
	return strings.Join(words, "-")
}
