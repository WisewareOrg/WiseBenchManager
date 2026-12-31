package records

import (
	"cmp"
	"slices"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
)

// Layers lists the layers whose revision differs, by name.
func Layers(before, now *boundary.BuildRecord) []boundary.Change {
	was, is := layers(before), layers(now)
	out := []boundary.Change{}
	for name, rev := range is {
		if was[name] != rev {
			out = append(out, boundary.Change{Name: name, Was: was[name], Now: rev})
		}
	}
	for name, rev := range was {
		if _, kept := is[name]; !kept {
			out = append(out, boundary.Change{Name: name, Was: rev})
		}
	}
	slices.SortFunc(out, func(a, b boundary.Change) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func layers(r *boundary.BuildRecord) map[string]string {
	for _, c := range slices.Backward(r.Calls) {
		if len(c.Layers) > 0 {
			return c.Layers
		}
	}
	return nil
}

// Image is the image the build made; nil when its contents were not kept.
func Image(r *boundary.BuildRecord) *boundary.ImageRecord {
	for _, c := range slices.Backward(r.Calls) {
		if c.Image != nil {
			return c.Image
		}
	}
	return nil
}

// Packages lists the packages that came, went, grew, shrank or changed version, the largest difference first.
func Packages(before, now *boundary.ImageRecord) []boundary.Change {
	all := map[string]*boundary.Change{}
	for _, p := range before.Packages {
		all[p.Name] = &boundary.Change{Name: p.Name, Recipe: p.Recipe, Was: p.Version, WasKib: p.Kib}
	}
	for _, p := range now.Packages {
		c := all[p.Name]
		if c == nil {
			c = &boundary.Change{Name: p.Name}
			all[p.Name] = c
		}
		c.Recipe, c.Now, c.NowKib = p.Recipe, p.Version, p.Kib
	}
	out := []boundary.Change{}
	for _, c := range all {
		if c.Was != c.Now || c.WasKib != c.NowKib {
			out = append(out, *c)
		}
	}
	slices.SortFunc(out, func(a, b boundary.Change) int {
		return cmp.Or(cmp.Compare(moved(b), moved(a)), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// moved is by how much a package's size differs.
func moved(c boundary.Change) int64 { return max(c.NowKib-c.WasKib, c.WasKib-c.NowKib) }
