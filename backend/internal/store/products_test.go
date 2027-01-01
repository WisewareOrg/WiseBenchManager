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
	// image was made. `900=lib-1:300,app-2:40` has sizes too: of the image, and of each package. A package is of the piece of
	// software `<package>-recipe`, or of the one it names: `lib@fruit-1`.
	contents map[string]string
	// layers is the revision of each of its layers: `meta=1,orchard=4`; `-` where that was not recorded.
	layers string
	// again is how many seconds it took to make each piece of software again, by the piece: `60`; `.` where it was not made
	// again, and `?` where its time was not recorded.
	again map[string]string
	// silent are the numbers of the runs in which the build did not report what it made again.
	silent string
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
					detail.Images = append(detail.Images, imageOf(name, contents))
				}
			}
			if !slices.Contains(strings.Fields(l.silent), fmt.Sprint(n+1)) {
				detail.Rebuilt = l.rebuilt(n)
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

// rebuilt is what the build made again in the n-th run.
func (l built) rebuilt(n int) []boundary.Rebuilt {
	out := []boundary.Rebuilt{}
	for software, seconds := range l.again {
		switch took := word(seconds, n); took {
		case ".", "-":
		case "?":
			out = append(out, boundary.Rebuilt{Software: software})
		default:
			out = append(out, boundary.Rebuilt{Software: software, Ms: new(int64(number(took) * 1000))})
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

func imageOf(name, contents string) boundary.BuildImage {
	out := boundary.BuildImage{Name: name}
	size, packages, whole := strings.Cut(contents, "=")
	if whole {
		out.Bytes, contents = new(int64(number(size))), packages
	}
	if contents == "-" {
		return out
	}
	for one := range strings.SplitSeq(contents, ",") {
		told, size, sized := strings.Cut(one, ":")
		of, version, _ := strings.Cut(told, "-")
		pack, piece, named := strings.Cut(of, "@")
		if !named {
			piece = pack + "-recipe"
		}
		s := boundary.Software{Name: pack, Software: piece, Version: version}
		if sized {
			s.Bytes = new(int64(number(size)))
		}
		out.Software = append(out.Software, s)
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

// amount is a figure in bytes, or `-` where it is not known.
func amount(bytes *int64) string {
	if bytes == nil {
		return "-"
	}
	return fmt.Sprint(*bytes)
}

// grown says of each image in a list its size, how much it grew, and which software made the difference.
func grown(rows []boundary.ImageRow) []string {
	out := []string{}
	for _, r := range rows {
		var differ []boundary.Change
		if r.Changes != nil {
			differ = []boundary.Change{}
		}
		for _, c := range r.Changes {
			one := boundary.Change{Name: c.Software, Was: c.Was, Now: c.Now}
			if c.Grew != nil {
				// The amount goes behind the version that is told last.
				last := &one.Now
				if c.Now == nil {
					last = &one.Was
				}
				*last = new(fmt.Sprintf("%s by %d", **last, *c.Grew))
			}
			differ = append(differ, one)
		}
		line := fmt.Sprintf("%s %s %s of %s, grew %s, %s", r.Run, r.Part, r.Name, amount(r.Bytes), amount(r.Grew), changed(r.Since, differ))
		if !r.Sized {
			line += "; no sizes to compare"
		}
		out = append(out, line)
	}
	return out
}

func TestWhatChangedSinceTheImageBefore(t *testing.T) {
	contents := func(of string) map[string]string { return map[string]string{"orchard-image": of} }
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", products: "orchard-image", minutes: "1 1 1 1 1F 1 1 1 1* 1", contents: contents(strings.Join([]string{
			"100=lib@fruit-1:10,peel@fruit-1:5,app-1:40,same-1:7,tool-1:30,old-1:8",
			"130=lib@fruit-2:14,peel@fruit-2:9,app-1:50,same-1:7,tool-1:5,new-3:6",
			"120=lib@fruit-2,app-2,same-1,new-3",
			"140=lib@fruit-3:20,app-2:50,same-1:7,new-3:6",
			"x",
			"-",
			"140=lib@fruit-3:20,app-2:50,same-1:7,new-3:6",
			"140=new-3:6,app-2:50,lib@fruit-3:20,same-1:7",
			"999=other-1:1",
			"lib@fruit-3:30,app-2:50,same-1:7,new-3:6",
		}, " "))},
		built{machine: "apple", products: "debug-image", minutes: "1 . . 1 . . . . . .", contents: map[string]string{"debug-image": "50=gdb-1:5 . . 60=gdb-2:6"}},
		built{machine: "pear", products: "orchard-image", minutes: ". 1 . . 1 . . . . .", contents: contents(". 70=far-1:7 . . 70=far-2:7")},
		built{machine: "apple", products: "orchard-image", minutes: ". . . . . . . . . 1", contents: contents(". . . . . . . . . 160=lib@fruit-3:30,app-2:50,same-1:7,new-3:9")},
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(bakes(meadow, built{machine: "apple", products: "orchard-image", minutes: ". . 1", contents: contents(". . 80=grass-1:8")})...)

	for machine, want := range map[string]struct{ bySoftware, byPackage []string }{
		"apple": {[]string{
			"10 apple.3 orchard-image of 160, grew -, since 10 apple.0: new-recipe 3 to 3 by 3",
			"10 apple.0 orchard-image of -, grew -, since 8 apple.0: fruit 3 to 3 by 10",
			"8 apple.0 orchard-image of 140, grew 0, since 7 apple.0: no difference",
			"7 apple.0 orchard-image of 140, grew -, since 6 apple.0: not known; no sizes to compare",
			"6 apple.0 orchard-image of -, grew -, since 4 apple.0: not known; no sizes to compare",
			"4 apple.1 debug-image of 60, grew 10, since 1 apple.1: gdb-recipe 1 to 2 by 1",
			"4 apple.0 orchard-image of 140, grew 20, since 3 apple.0: fruit 2 to 3; no sizes to compare",
			"3 apple.0 orchard-image of 120, grew -10, since 2 apple.0: app-recipe 1 to 2, tool-recipe removed 1; no sizes to compare",
			"2 apple.0 orchard-image of 130, grew 30, since 1 apple.0: tool-recipe 1 to 1 by -25, app-recipe 1 to 1 by 10, fruit 1 to 2 by 8, " +
				"old-recipe removed 1 by -8, new-recipe added 3 by 6",
			"1 apple.1 debug-image of 50, grew -, the first: not known; no sizes to compare",
			"1 apple.0 orchard-image of 100, grew -, the first: not known; no sizes to compare",
		}, []string{
			"10 apple.3 orchard-image since 10 apple.0: no difference",
			"10 apple.0 orchard-image since 8 apple.0: no difference",
			"8 apple.0 orchard-image since 7 apple.0: no difference",
			"7 apple.0 orchard-image since 6 apple.0: not known",
			"6 apple.0 orchard-image since 4 apple.0: not known",
			"4 apple.1 debug-image since 1 apple.1: gdb 1 to 2",
			"4 apple.0 orchard-image since 3 apple.0: lib 2 to 3",
			"3 apple.0 orchard-image since 2 apple.0: app 1 to 2, peel removed 2, tool removed 1",
			"2 apple.0 orchard-image since 1 apple.0: lib 1 to 2, new added 3, old removed 1, peel 1 to 2",
			"1 apple.1 debug-image the first: not known",
			"1 apple.0 orchard-image the first: not known",
		}},
		"pear": {
			[]string{"5 pear.2 orchard-image of 70, grew 0, since 2 pear.2: far-recipe 1 to 2 by 0", "2 pear.2 orchard-image of 70, grew -, the first: not known; no sizes to compare"},
			[]string{"5 pear.2 orchard-image since 2 pear.2: far 1 to 2", "2 pear.2 orchard-image the first: not known"},
		},
	} {
		page, err := s.Images(t.Context(), orchard, machine, "0")
		if err != nil {
			t.Fatal(err)
		}
		shown := []string{}
		for _, r := range page.Rows {
			detail, err := s.Build(t.Context(), r.Job, r.Run, r.Part)
			if err != nil {
				t.Fatal(err)
			}
			for _, image := range detail.Images {
				shown = append(shown, fmt.Sprintf("%s %s %s %s", r.Run, r.Part, image.Name, changed(image.Since, image.Changes)))
			}
		}
		same(t, "list of the images for "+machine, grown(page.Rows), want.bySoftware)
		same(t, "images as their builds show them, for "+machine, shown, want.byPackage)
	}
}

func TestTheSizeOfEachImage(t *testing.T) {
	sizes := func(name, of string) map[string]string { return map[string]string{name: of} }
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", products: "orchard-image", minutes: "1 1 1 1 1F 1F 1 1*", contents: sizes("orchard-image",
			"100=lib-1:1 130=lib-1:1 lib-1:1 90=lib-1:1 x 90=lib-1:1 95=lib-1:1 999=lib-1:1")},
		built{machine: "apple", products: "orchard-image orchard-sdk debug-image", minutes: ". . . 1 . . . .",
			contents: map[string]string{"orchard-image": ". . . 91=lib-1:1", "debug-image": ". . . 50=lib-1:1"}},
		built{machine: "pear", products: "orchard-image", minutes: "1 . . . . . . .", contents: sizes("orchard-image", "200=lib-1:1")},
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(bakes(meadow, built{machine: "apple", products: "orchard-image", minutes: "1", contents: sizes("orchard-image", "300=lib-1:1")})...)

	for _, c := range []struct {
		project, machine, name string
		want                   []string
	}{
		{orchard, "apple", "orchard-image", []string{
			"1 apple.0: 100", "2 apple.0: 130", "3 apple.0: -", "4 apple.0: 90", "4 apple.1: 91", "6 apple.0: 90", "7 apple.0: 95",
		}},
		{orchard, "apple", "debug-image", []string{"4 apple.1: 50"}},
		{orchard, "pear", "orchard-image", []string{"1 pear.2: 200"}},
		{meadow, "apple", "orchard-image", []string{"1 apple.0: 300"}},
	} {
		got, err := s.Image(t.Context(), c.project, c.machine, c.name)
		if err != nil {
			t.Fatalf("%s of %s for %s: %v", c.name, c.project, c.machine, err)
		}
		rows := []string{}
		for _, i := range got.Images {
			rows = append(rows, fmt.Sprintf("%s %s: %s", i.Run, i.Part, amount(i.Bytes)))
		}
		same(t, "sizes of "+c.name+" of "+c.project+" for "+c.machine, rows, c.want)
	}
	debug, err := s.Image(t.Context(), orchard, "apple", "debug-image")
	if err != nil || len(debug.Images) != 1 {
		t.Fatalf("images %+v, %v", debug, err)
	}
	same(t, "job and start of a build", []any{debug.Images[0].Job, debug.Images[0].At}, []any{"orchard", began.Add(4*time.Hour + time.Minute).UnixMilli()})
	for what, at := range map[string][3]string{
		"project": {"nobody", "apple", "orchard-image"}, "kind of machine": {orchard, "nobody", "orchard-image"}, "name": {orchard, "apple", "nobody"},
	} {
		if _, err := s.Image(t.Context(), at[0], at[1], at[2]); !errors.Is(err, ErrUnknown) {
			t.Errorf("images of an unknown %s: %v", what, err)
		}
	}
}

func TestTheSizeOfEachPieceOfSoftware(t *testing.T) {
	s := newShelf(t)
	orchards := bakes(orchard,
		built{machine: "apple", products: "orchard-image debug-image plain-image", minutes: "1 1 1 1 1 1*", contents: map[string]string{
			"orchard-image": strings.Join([]string{
				"100=grows-1:10,shrinks-1:50,stays-1:5,gone-1:7,lib@parts-1:3,doc@parts-1:4",
				"-",
				"100=grows-1:20,shrinks-1:40,stays-1:5,gone-1:7,late-1:2,lib@parts-1:3,doc@parts-1:5",
				"100=grows-2,shrinks-1,stays-1,late-1,lib@parts-1,doc@parts-1",
				"100=grows-2:60,shrinks-1:30,stays-1:5,late-1:2,lib@parts-1:4,doc@parts-1:5",
				"100=grows-3:1,shrinks-1:900",
			}, " "),
			"debug-image": "50=gdb-1:1,libc-1:2 x 50=gdb-1:5,libc-1:2 x 50=gdb-2,libc-2,new-1",
			"plain-image": "x x 50=gdb-1,libc-1 x x",
		}},
		built{machine: "pear", products: "orchard-image", minutes: "1 . . . 1 .", contents: map[string]string{"orchard-image": "80=grows-1:70 . . . 80=grows-9:71"}},
	)
	slices.Reverse(orchards) // the order they were stored in tells nothing
	s.hold(orchards...)
	s.hold(bakes(meadow, built{machine: "apple", products: "orchard-image", minutes: ". 1", contents: map[string]string{"orchard-image": ". 80=grows-1:80"}})...)

	for _, c := range []struct {
		name, machine  string
		images, pieces []string
	}{
		{"orchard-image", "apple", []string{"1 sized", "2", "3 sized", "4", "5 sized"}, []string{
			"grows-recipe 2: 10 - 20 - 60", "shrinks-recipe 1: 50 - 40 - 30", "parts 1: 7 - 8 - 9", "stays-recipe 1: 5 - 5 - 5",
			"late-recipe 1: - - 2 - 2", "gone-recipe -: 7 - 7 - -",
		}},
		{"debug-image", "apple", []string{"1 sized", "3 sized", "5"}, []string{"gdb-recipe 1: 1 5 -", "libc-recipe 1: 2 2 -"}},
		{"plain-image", "apple", []string{"3"}, []string{}},
		{"orchard-image", "pear", []string{"1 sized", "5 sized"}, []string{"grows-recipe 9: 70 71"}},
	} {
		got, err := s.Image(t.Context(), orchard, c.machine, c.name)
		if err != nil {
			t.Fatalf("%s for %s: %v", c.name, c.machine, err)
		}
		images := []string{}
		for _, i := range got.Images {
			if i.Sized {
				i.Run += " sized"
			}
			images = append(images, i.Run)
		}
		pieces := []string{}
		for _, p := range got.Software {
			line := p.Software + " " + *cmp.Or(p.Version, new("-")) + ":"
			for _, bytes := range p.Bytes {
				line += " " + amount(bytes)
			}
			pieces = append(pieces, line)
		}
		same(t, "images of "+c.name+" for "+c.machine, images, c.images)
		same(t, "software in "+c.name+" for "+c.machine, pieces, c.pieces)
		if got.Software == nil {
			t.Errorf("the software in %s for %s is not a list", c.name, c.machine)
		}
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
