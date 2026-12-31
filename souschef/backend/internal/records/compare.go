package records

import (
	"cmp"
	"slices"
)

// Change is something that differs between two builds; Was or Now is empty when it is only in the other.
type Change struct {
	Name   string `json:"name"`
	Recipe string `json:"recipe,omitempty"`
	Was    string `json:"was"`
	Now    string `json:"now"`
	WasKiB int64  `json:"was_kib"`
	NowKiB int64  `json:"now_kib"`
}

// Layers lists the layers whose revision differs, by name.
func Layers(before, now *Record) []Change {
	was, is := before.layers(), now.layers()
	out := []Change{}
	for name, rev := range is {
		if was[name] != rev {
			out = append(out, Change{Name: name, Was: was[name], Now: rev})
		}
	}
	for name, rev := range was {
		if _, kept := is[name]; !kept {
			out = append(out, Change{Name: name, Was: rev})
		}
	}
	slices.SortFunc(out, func(a, b Change) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (r *Record) layers() map[string]string {
	for _, c := range slices.Backward(r.Calls) {
		if len(c.Layers) > 0 {
			return c.Layers
		}
	}
	return nil
}

// Image is the image the build made; nil when its contents were not kept.
func (r *Record) Image() *Image {
	for _, c := range slices.Backward(r.Calls) {
		if c.Image != nil {
			return c.Image
		}
	}
	return nil
}

// Packages lists the packages that came, went, grew, shrank or changed version, the largest difference first.
func Packages(before, now *Image) []Change {
	all := map[string]*Change{}
	for _, p := range before.Packages {
		all[p.Name] = &Change{Name: p.Name, Recipe: p.Recipe, Was: p.Version, WasKiB: p.KiB}
	}
	for _, p := range now.Packages {
		c := all[p.Name]
		if c == nil {
			c = &Change{Name: p.Name}
			all[p.Name] = c
		}
		c.Recipe, c.Now, c.NowKiB = p.Recipe, p.Version, p.KiB
	}
	out := []Change{}
	for _, c := range all {
		if c.Was != c.Now || c.WasKiB != c.NowKiB {
			out = append(out, *c)
		}
	}
	slices.SortFunc(out, func(a, b Change) int {
		return cmp.Or(cmp.Compare(b.size(), a.size()), cmp.Compare(a.Name, b.Name))
	})
	return out
}

func (c Change) size() int64 { return max(c.NowKiB-c.WasKiB, c.WasKiB-c.NowKiB) }
