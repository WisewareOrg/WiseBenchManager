package store

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

// built is a build for a kind of machine in run after run, a word of each text for each run, and `.` for a run without it.
// The n-th line of a history is the n-th build of its run, and begins n minutes after the run.
type built struct {
	machine string
	// products are what it makes; one whose name ends in `image` is an image.
	products string
	// minutes is how long it took: `9`, `9F` when it failed, and `9*` when its run still goes on.
	minutes string
	// found is how many outputs it found in the build caches of those it looked for, `3/9`; `-` where it did not say.
	found string
	// contents is what its image holds, by the product: `lib-1,app-2`; `-` where that was not recorded, and `x` where no
	// image was made.
	contents map[string]string
	// layers is the revision of each of its layers: `meta=1,orchard=4`; `-` where that was not recorded.
	layers string
}

// bakes gives the runs that lines tell of, all of the one job of a project. Run n begins at hour n.
func bakes(project string, lines ...built) []Run {
	var out []Run
	for i, l := range lines {
		for n, minutes := range strings.Fields(l.minutes) {
			if n == len(out) {
				run := past(n+1, boundary.PartStatePassed, nil, nil)
				run.Job, run.Project, run.Details, run.Layers = nameOf(project), project, map[string]boundary.BuildDetail{}, map[string]map[string]string{}
				out = append(out, run)
			}
			if minutes == "." {
				continue
			}
			if strings.HasSuffix(minutes, "*") {
				out[n].Ended = nil
			}
			state := boundary.PartStatePassed
			if strings.HasSuffix(minutes, "F") {
				state = boundary.PartStateFailed
			}
			b := build(piece(n+1, fmt.Sprintf("%s.%d", l.machine, i), l.machine, state))
			b.StartedAt += console.Time(time.Duration(i) * time.Minute / time.Millisecond)
			b.EndedAt = b.StartedAt + console.Time(number(strings.TrimRight(minutes, "F*"))*60_000)
			if found := word(l.found, n); found != "-" {
				b.Lookups = &boundary.Lookups{}
				if _, err := fmt.Sscanf(found, "%d/%d", &b.Lookups.Found, &b.Lookups.Wanted); err != nil {
					panic(err)
				}
			}
			detail := boundary.BuildDetail{Images: []boundary.BuildImage{}}
			for _, name := range strings.Fields(l.products) {
				b.Products = append(b.Products, boundary.Product{Name: name, Image: strings.HasSuffix(name, "image")})
				if contents := word(l.contents[name], n); contents != "x" && strings.HasSuffix(name, "image") {
					detail.Images = append(detail.Images, boundary.BuildImage{Name: name, Software: software(contents)})
				}
			}
			out[n].Builds = append(out[n].Builds, b)
			out[n].Details[b.Key] = detail
			if layers := word(l.layers, n); layers != "-" {
				out[n].Layers[b.Key] = revisions(layers)
			}
		}
	}
	return out
}

// word is the n-th word of a text, or `-` where it has none.
func word(text string, n int) string {
	if words := strings.Fields(text); n < len(words) {
		return words[n]
	}
	return "-"
}

func revisions(layers string) map[string]string {
	out := map[string]string{}
	for one := range strings.SplitSeq(layers, ",") {
		name, revision, _ := strings.Cut(one, "=")
		out[name] = revision
	}
	return out
}

func software(contents string) []boundary.Software {
	if contents == "-" {
		return nil
	}
	out := []boundary.Software{}
	for one := range strings.SplitSeq(contents, ",") {
		name, version, _ := strings.Cut(one, "-")
		out = append(out, boundary.Software{Name: name, Software: name + "-recipe", Version: version})
	}
	return out
}

func TestTheBuildsOfAProductFromRunToRun(t *testing.T) {
	s := newShelf(t)
	s.hold(bakes(orchard,
		built{machine: "apple", products: "orchard-image", minutes: "10 20F . 5 9 7*", found: "9/9 3/9 . 0/9 0/0 4/9"},
		built{machine: "apple", products: "debug-image orchard-sdk", minutes: "30 . 40 . . .", found: "1/4 . - . . ."},
		built{machine: "apple", products: "", minutes: "1 1 1 1 1 1"},
		built{machine: "apple", products: "orchard-image", minutes: ". . 11 . . .", found: ". . 1/2 . . ."},
		built{machine: "pear", products: "orchard-image", minutes: "60 . 50F . . .", found: "2/8 . 8/8 . . ."},
	)...)
	s.hold(bakes(meadow, built{machine: "apple", products: "orchard-image", minutes: "3", found: "1/5"})...)
	waits := past(7, boundary.PartStateFailed, []boundary.Build{build(piece(7, "apple.0", "apple", boundary.PartStateNotrun))}, nil)
	waits.Job, waits.Builds[0].Products = "orchard", []boundary.Product{{Name: "orchard-image", Image: true}}
	s.hold(waits)

	for _, c := range []struct {
		project, machine, product string
		want                      []string
	}{
		{orchard, "apple", "orchard-image", []string{
			"1 apple.0 passed: 10 min, found 1", "2 apple.0 failed: 20 min, found 0.333", "3 apple.3 passed: 11 min, found 0.5",
			"4 apple.0 passed: 5 min, found 0", "5 apple.0 passed: 9 min, found -",
		}},
		{orchard, "apple", "debug-image", []string{"1 apple.1 passed: 30 min, found 0.25", "3 apple.1 passed: 40 min, found -"}},
		{orchard, "apple", "orchard-sdk", []string{"1 apple.1 passed: 30 min, found 0.25", "3 apple.1 passed: 40 min, found -"}},
		{orchard, "pear", "orchard-image", []string{"1 pear.4 passed: 60 min, found 0.25", "3 pear.4 failed: 50 min, found 1"}},
		{orchard, "pear", "orchard-sdk", []string{}},
		{meadow, "apple", "orchard-image", []string{"1 apple.0 passed: 3 min, found 0.2"}},
	} {
		got, err := s.Product(t.Context(), c.project, c.machine, c.product)
		if err != nil {
			t.Fatalf("%s of %s for %s: %v", c.product, c.project, c.machine, err)
		}
		rows := []string{}
		for _, b := range got.Builds {
			rows = append(rows, fmt.Sprintf("%s %s %s: %d min, found %s", b.Run, b.Part, b.State, *b.DurationMs/60_000, share(b.Share)))
		}
		same(t, "builds of "+c.product+" of "+c.project+" for "+c.machine, rows, c.want)
	}
	sdk, err := s.Product(t.Context(), orchard, "apple", "orchard-sdk")
	if err != nil || len(sdk.Builds) == 0 {
		t.Fatalf("builds %+v, %v", sdk, err)
	}
	same(t, "job and start of a build", []any{sdk.Builds[0].Job, sdk.Builds[0].At}, []any{"orchard", began.Add(time.Hour + time.Minute).UnixMilli()})
	for name, at := range map[string][2]string{"project": {"nobody", "apple"}, "kind of machine": {orchard, "nobody"}} {
		if _, err := s.Product(t.Context(), at[0], at[1], "orchard-image"); !errors.Is(err, ErrUnknown) {
			t.Errorf("builds of a product of an unknown %s: %v", name, err)
		}
	}
}

func TestWhatIsMadeForEachKindOfMachine(t *testing.T) {
	s := newShelf(t)
	s.hold(bakes(orchard,
		built{machine: "apple", products: "orchard-sdk orchard-image", minutes: "1 1 1*"},
		built{machine: "apple", products: "debug-image", minutes: ". 1 ."},
		built{machine: "apple", products: "new-image", minutes: ". . 1*"},
		built{machine: "pear", products: "orchard-image", minutes: "1 . ."},
		built{machine: "plum", products: "", minutes: "1 . ."},
	)...)

	projects, err := s.Projects(t.Context())
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects %+v, %v", projects, err)
	}

	got := map[string][]boundary.Product{}
	for _, m := range projects[0].Machines {
		got[m.Machine] = m.Products
	}
	same(t, "products", got, map[string][]boundary.Product{
		"apple": {{Name: "debug-image", Image: true}, {Name: "orchard-image", Image: true}, {Name: "orchard-sdk"}},
		"pear":  {{Name: "orchard-image", Image: true}},
		"plum":  {},
	})
}

// changed says what an image is compared with, and what differs.
func changed(since *boundary.BuildPlace, changes []boundary.Change) string {
	out := "the first"
	if since != nil {
		out = "since " + since.Run + " " + since.Part
	}
	if changes == nil {
		return out + ": not known"
	}
	var all []string
	for _, c := range changes {
		switch {
		case c.Was == nil:
			all = append(all, c.Name+" added "+*c.Now)
		case c.Now == nil:
			all = append(all, c.Name+" removed "+*c.Was)
		default:
			all = append(all, c.Name+" "+*c.Was+" to "+*c.Now)
		}
	}
	return out + ": " + cmp.Or(strings.Join(all, ", "), "no difference")
}

func TestWhatChangedSinceTheImageBefore(t *testing.T) {
	contents := func(of string) map[string]string { return map[string]string{"orchard-image": of} }
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", products: "orchard-image", minutes: "1 1 1 1 1 1F 1 1 1 1* 1", contents: contents(
			"lib-1,app-1 tool-1,lib-1,app-1 app-1,lib-1 app-1,lib-1 app-2,lib-1.1,new-3 x app-2,lib-1.1,new-3 - app-3 other-1 app-3,lib-4")},
		built{machine: "apple", products: "debug-image", minutes: "1 . . 1 . . . . . . .", contents: map[string]string{"debug-image": "gdb-1 . . gdb-2"}},
		built{machine: "pear", products: "orchard-image", minutes: ". 1 . . 1 . . . . . .", contents: contents(". far-1 . . far-2")},
		built{machine: "apple", products: "orchard-image", minutes: ". . . 1 . . . . . . 1", contents: contents(". . . app-1,lib-9 . . . . . . app-4,lib-4")},
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(bakes(meadow, built{machine: "apple", products: "orchard-image", minutes: ". . 1", contents: contents(". . grass-1")})...)

	want := map[string][]string{
		"apple": {
			"11 apple.3 orchard-image since 11 apple.0: app 3 to 4",
			"11 apple.0 orchard-image since 9 apple.0: lib added 4",
			"9 apple.0 orchard-image since 8 apple.0: not known",
			"8 apple.0 orchard-image since 7 apple.0: not known",
			"7 apple.0 orchard-image since 5 apple.0: no difference",
			"5 apple.0 orchard-image since 4 apple.3: app 1 to 2, lib 9 to 1.1, new added 3",
			"4 apple.3 orchard-image since 4 apple.0: lib 1 to 9",
			"4 apple.1 debug-image since 1 apple.1: gdb 1 to 2",
			"4 apple.0 orchard-image since 3 apple.0: no difference",
			"3 apple.0 orchard-image since 2 apple.0: tool removed 1",
			"2 apple.0 orchard-image since 1 apple.0: tool added 1",
			"1 apple.1 debug-image the first: not known",
			"1 apple.0 orchard-image the first: not known",
		},
		"pear": {"5 pear.2 orchard-image since 2 pear.2: far 1 to 2", "2 pear.2 orchard-image the first: not known"},
	}
	for machine, want := range want {
		page, err := s.Images(t.Context(), orchard, machine, "0")
		if err != nil {
			t.Fatal(err)
		}
		listed, shown := []string{}, []string{}
		for _, r := range page.Rows {
			listed = append(listed, fmt.Sprintf("%s %s %s %s", r.Run, r.Part, r.Name, changed(r.Since, r.Changes)))
			detail, err := s.Build(t.Context(), r.Job, r.Run, r.Part)
			if err != nil {
				t.Fatal(err)
			}
			for _, image := range detail.Images {
				shown = append(shown, fmt.Sprintf("%s %s %s %s", r.Run, r.Part, image.Name, changed(image.Since, image.Changes)))
			}
		}
		same(t, "list of the images for "+machine, listed, want)
		same(t, "images as their builds show them, for "+machine, shown, want)
	}
}

// relayered says for each product of a past build what its layers are compared with, and which of how many differ.
func (s *shelf) relayered(run, part string) []string {
	s.t.Helper()
	detail, err := s.Build(s.t.Context(), "orchard", run, part)
	if err != nil {
		s.t.Fatalf("build %s of run %s: %v", part, run, err)
	}
	out := []string{}
	for _, l := range detail.Layers {
		count := "-"
		if l.Count != nil {
			count = fmt.Sprint(*l.Count)
		}
		var differ []boundary.Change
		if l.Changes != nil {
			differ = []boundary.Change{}
		}
		for _, c := range l.Changes {
			differ = append(differ, boundary.Change{Name: c.Layer, Was: c.Was, Now: c.Now})
		}
		slices.SortFunc(differ, func(a, b boundary.Change) int { return cmp.Compare(a.Name, b.Name) })
		out = append(out, fmt.Sprintf("%s, %s layers, %s", l.Product, count, changed(l.Since, differ)))
	}
	return out
}

func TestWhichLayersChangedSinceTheBuildBefore(t *testing.T) {
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", products: "orchard-image", minutes: "1 1F 1 . 1 1* 1",
			layers: "meta=1,orchard=3,old=7,same=1 meta=1,orchard=4,old=7,same=1 meta=2,orchard=3,new=1,same=1 . meta=2,orchard=5,new=1,same=1 meta=8 meta=2,orchard=5,new=1,same=1"},
		built{machine: "apple", products: "debug-image", minutes: ". 1 . . . . .", layers: ". meta=9,same=1"},
		built{machine: "apple", products: "orchard-image debug-image", minutes: ". . . 1 . . .", layers: ". . . meta=2,orchard=5,new=1,same=1"},
		built{machine: "pear", products: "orchard-image", minutes: ". 1 1 . 1 . .", layers: ". meta=6 meta=7 . meta=7"},
		built{machine: "apple", products: "orchard-image", minutes: ". . . . . . 1", layers: ". . . . . . meta=3,orchard=5,new=1,same=1"},
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(bakes(meadow, built{machine: "apple", products: "orchard-image", minutes: ". 1 1 1 1", layers: ". meta=5 meta=5 meta=5 meta=5"})...)

	for _, c := range []struct {
		name, run, part string
		want            []string
	}{
		{"the build before it failed, and one layer went on, one back, one came and one went", "3", "apple.0",
			[]string{"orchard-image, 4 layers, since 2 apple.0: meta 1 to 2, new added 1, old removed 7, orchard 4 to 3"}},
		{"each of two products has a build of its own before it", "4", "apple.2", []string{
			"orchard-image, 4 layers, since 3 apple.0: orchard 3 to 5",
			"debug-image, 4 layers, since 2 apple.1: meta 9 to 2, new added 1, orchard added 5",
		}},
		{"no layer differs", "5", "apple.0", []string{"orchard-image, 4 layers, since 4 apple.2: no difference"}},
		{"the run before it still goes on", "7", "apple.0", []string{"orchard-image, 4 layers, since 5 apple.0: no difference"}},
		{"the build before it is in the same run", "7", "apple.4", []string{"orchard-image, 4 layers, since 7 apple.0: meta 2 to 3"}},
		{"another kind of machine", "3", "pear.3", []string{"orchard-image, 1 layers, since 2 pear.3: meta 6 to 7"}},
	} {
		same(t, c.name, s.relayered(c.run, c.part), c.want)
	}
}

func TestLayersWithNothingToCompareThemWith(t *testing.T) {
	s := newShelf(t)
	s.hold(bakes(orchard, built{machine: "apple", products: "orchard-image", minutes: "1 1 1", layers: "meta=1 - meta=1"})...)

	for name, c := range map[string]struct{ run, want string }{
		"the first of its product":                  {"1", "orchard-image, 1 layers, the first: not known"},
		"a build that did not record its layers":    {"2", "orchard-image, - layers, since 1 apple.0: not known"},
		"a build after one that did not record any": {"3", "orchard-image, 1 layers, since 2 apple.0: not known"},
	} {
		same(t, name, s.relayered(c.run, "apple.0"), []string{c.want})
	}
}

func TestAPageOfImagesGoesOnWhereTheOneBeforeItEnded(t *testing.T) {
	var names, want []string
	for n := range 101 {
		names = append(names, fmt.Sprintf("n%03d-image", n))
	}
	s := newShelf(t)
	s.hold(bakes(orchard, built{machine: "apple", products: strings.Join(names, " "), minutes: "1 1"})...)
	for _, run := range []string{"2", "1"} {
		for _, name := range slices.Backward(names) {
			want = append(want, run+" "+name)
		}
	}

	var got []string
	pages := 0
	for before := new("0"); before != nil; pages++ {
		page, err := s.Images(t.Context(), orchard, "apple", *before)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Rows {
			got = append(got, r.Run+" "+r.Name)
		}
		before = page.Next
	}

	same(t, "images", got, want)
	same(t, "number of pages", pages, 3)
	for name, at := range map[string][3]string{
		"project": {"nobody", "apple", "0"}, "kind of machine": {orchard, "nobody", "0"}, "place in the list": {orchard, "apple", "nowhere"},
	} {
		if _, err := s.Images(t.Context(), at[0], at[1], at[2]); !errors.Is(err, ErrUnknown) {
			t.Errorf("images of an unknown %s: %v", name, err)
		}
	}
}

func TestARowOfAnImageIsThatOfItsBuild(t *testing.T) {
	s := newShelf(t)
	run := full()
	s.hold(run)

	page, err := s.Images(t.Context(), orchard, "apple", "0")
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("images %+v, %v", page, err)
	}

	r, b := page.Rows[0], run.Builds[0]
	same(t, "row", []any{r.Job, r.Run, r.Number, r.State, r.StartedAt, r.DurationMs, r.Commit, r.Part, r.Name},
		[]any{"apple", "1", 1, b.State, int64(b.StartedAt), b.DurationMs, b.Commit, b.Key, "orchard-image"})
}
