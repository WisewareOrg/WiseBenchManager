package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/records"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store/repository"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const orchard = "https://git.example/group/orchard.git"

// shelf is a Store on a database of its own, which is at an address.
type shelf struct {
	t  *testing.T
	at string
	*Store
}

func newShelf(t *testing.T) *shelf {
	t.Helper()
	at := test.Database(t)
	s, err := Open(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &shelf{t, at, s}
}

func (s *shelf) hold(runs ...Run) {
	s.t.Helper()
	for _, r := range runs {
		if err := s.Save(s.t.Context(), r); err != nil {
			s.t.Fatal(err)
		}
	}
}

// answers is what a Store says of the past.
func answers(t *testing.T, s *Store) string {
	t.Helper()
	var all []any
	add := func(answer any, err error) {
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, answer)
	}
	add(s.Projects(t.Context()))
	add(s.Builds(t.Context(), orchard, "apple", "0"))
	add(s.Tests(t.Context(), orchard, "apple", "0"))
	add(s.Run(t.Context(), "apple", "1"))
	add(s.Build(t.Context(), "apple", "1", "apple.image"))
	add(s.Graph(t.Context(), "apple", "1", "apple.image"))
	add(s.Images(t.Context(), orchard, "apple", "0"))
	add(s.Image(t.Context(), orchard, "apple", "orchard-image"))
	add(s.Product(t.Context(), orchard, "apple", "orchard-image"))
	add(s.Insights(t.Context(), orchard, "apple"))
	add(s.Test(t.Context(), orchard, "apple", "a.py::test_bad"))
	add(s.Rebuilt(t.Context(), orchard, "apple"))
	add(s.Latest(t.Context(), orchard, "apple"))
	out, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// holding is a shelf with two past runs, the first with every figure, and its answers.
func holding(t *testing.T) (s *shelf, before string) {
	t.Helper()
	s = newShelf(t)
	first := full()
	first.Graphs = map[string]boundary.Graph{"apple.image": {Software: []string{"kernel", "tool"}, Needs: [][]int{{0, 1}}}}
	first.Signatures = map[string]records.Signatures{"apple.image": {}}
	s.hold(first, past(2, boundary.PartStatePassed, nil, nil))
	return s, answers(t, s.Store)
}

// newer are the migrations of a newer Souschef, which has one more, and the number of that one.
func newer(t *testing.T, sql string) (files fs.FS, number int) {
	t.Helper()
	shipped, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil || len(shipped) == 0 {
		t.Fatalf("there are no migrations: %v", err)
	}
	number = len(shipped) + 1
	all := fstest.MapFS{fmt.Sprintf("migrations/%06d_next.up.sql", number): {Data: []byte(sql)}}
	for _, name := range shipped {
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		all[name] = &fstest.MapFile{Data: body}
	}
	return all, number
}

func TestAnUpdateKeepsTheFigures(t *testing.T) {
	s, before := holding(t)
	files, _ := newer(t, "CREATE TABLE next (id bigint);")

	updated, err := open(t.Context(), s.at, files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(updated.Close)

	if after := answers(t, updated); after != before {
		t.Errorf("after the update:\n got %s\nwant %s", after, before)
	}
	if older, err := Open(t.Context(), s.at); err == nil {
		older.Close()
		t.Error("an older Souschef starts on the database of a newer one")
	}
}

func TestAnUpdateThatFailsHalfwayCostsNoFigure(t *testing.T) {
	s, before := holding(t)
	files, number := newer(t, "CREATE TABLE next (id bigint); SELECT 1 / 0;")

	_, failed := open(t.Context(), s.at, files)
	_, refused := Open(t.Context(), s.at)
	repair(t, s.at, number-1)
	repaired, err := Open(t.Context(), s.at)
	if err != nil {
		t.Fatalf("after the repair: %v", err)
	}
	t.Cleanup(repaired.Close)

	if failed == nil || !strings.Contains(failed.Error(), "division by zero") {
		t.Errorf("the update gives %v, want the migration's own error", failed)
	}
	if refused == nil || !regexp.MustCompile(fmt.Sprintf(`\b%d\b`, number)).MatchString(refused.Error()) {
		t.Errorf("the next start gives %v, want a refusal that names migration %d", refused, number)
	}
	if after := answers(t, repaired); after != before {
		t.Errorf("after the repair:\n got %s\nwant %s", after, before)
	}
}

// repair runs the statement that the README has for a migration that was cut off or failed, with the number of the last one
// that is whole.
func repair(t *testing.T, at string, whole int) {
	t.Helper()
	readme, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	statement := regexp.MustCompile("UPDATE schema_migrations .*").FindString(string(readme))
	if !strings.Contains(statement, "= M,") {
		t.Fatalf("the README's statement %q has no place for a number", statement)
	}
	pool, err := pgxpool.New(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(t.Context(), strings.Replace(statement, "= M,", fmt.Sprintf("= %d,", whole), 1)); err != nil {
		t.Fatal(err)
	}
}

// began is when the runs of a shelf begin; each hour has one.
var began = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// past is the nth run of the job apple, which has ended with the parts given.
func past(n int, state boundary.PartState, builds []boundary.Build, tests []boundary.TestRun) Run {
	at := began.Add(time.Duration(n) * time.Hour)
	return Run{
		Key: Key{"apple", n, at}, Project: orchard, Ended: new(at.Add(time.Minute)), State: state, Complete: true, Builds: builds, Tests: tests,
	}
}

// dated moves each run, with its parts, to the time in its place.
func dated(runs []Run, at ...time.Time) []Run {
	for n := range runs {
		by := at[n].Sub(runs[n].Started)
		move := func(p *boundary.Part) {
			for _, moment := range []*console.Time{&p.StartedAt, &p.EndedAt} {
				if *moment != 0 {
					*moment += console.Time(by.Milliseconds())
				}
			}
		}
		runs[n].Started = at[n]
		if runs[n].Ended != nil {
			runs[n].Ended = new(runs[n].Ended.Add(by))
		}
		for i := range runs[n].Builds {
			move(&runs[n].Builds[i].Part)
		}
		for i := range runs[n].Tests {
			move(&runs[n].Tests[i].Part)
		}
	}
	return runs
}

// piece is a part on a kind of machine, or on none that is known; it began with the hour of its run, if it began at all.
func piece(n int, name, machine string, state boundary.PartState) boundary.Part {
	p := boundary.Part{Key: name, Label: name, Machine: boundary.Known(machine), State: state}
	if state != boundary.PartStateNotrun {
		p.StartedAt = console.Time(began.Add(time.Duration(n) * time.Hour).UnixMilli())
	}
	return p
}

func build(p boundary.Part) boundary.Build {
	return boundary.Build{Part: p, BuildPart: boundary.BuildPart{
		Products: []boundary.Product{}, Working: []boundary.WorkingStep{}, Failures: []boundary.StepFailure{},
	}}
}

// rows are the parts that the only page of a list names, each with its run; a run that failed before anything in it
// started has none.
func (s *shelf) rows(list, machine string) []string {
	s.t.Helper()
	out := []string{}
	add := func(run string, part *string) {
		if part == nil {
			part = new("nothing started")
		}
		out = append(out, run+" "+*part)
	}
	if list == "tests" {
		page, err := s.Tests(s.t.Context(), orchard, machine, "0")
		if err != nil {
			s.t.Fatalf("tests on %s: %v", machine, err)
		}
		for _, r := range page.Rows {
			add(r.Run, &r.Part)
		}
		return out
	}
	page, err := s.Builds(s.t.Context(), orchard, machine, "0")
	if err != nil {
		s.t.Fatalf("builds for %s: %v", machine, err)
	}
	for _, r := range page.Rows {
		add(r.Run, r.Part)
	}
	return out
}

var same = test.Same

func TestEachListHasItsOwn(t *testing.T) {
	const passed, failed, stopped = boundary.PartStatePassed, boundary.PartStateFailed, boundary.PartStateStopped
	const notrun, unknown = boundary.PartStateNotrun, boundary.PartStateUnknown
	s := newShelf(t)
	goesOn := past(7, boundary.PartStateRunning, []boundary.Build{build(piece(7, "apple.image", "apple", passed))}, nil)
	goesOn.Ended = nil
	runs := []Run{
		past(1, passed, []boundary.Build{build(piece(1, "apple.image", "apple", passed))}, nil),
		past(2, passed, nil, []boundary.TestRun{{Part: piece(2, "pear.check", "pear", passed)}}),
		past(3, failed, []boundary.Build{build(piece(3, "apple.image", "apple", passed))},
			[]boundary.TestRun{{Part: piece(3, "apple.check", "apple", failed)}}),
		past(4, failed, []boundary.Build{build(piece(4, "apple.image", "apple", notrun))},
			[]boundary.TestRun{{Part: piece(4, "apple.check", "apple", notrun)}}),
		past(5, failed, []boundary.Build{build(piece(5, "apple.image", "apple", failed))},
			[]boundary.TestRun{{Part: piece(5, "apple.check", "apple", notrun)}}),
		past(6, passed, []boundary.Build{build(piece(6, "-.image", "", passed))}, nil),
		goesOn,
		past(8, stopped, []boundary.Build{build(piece(8, "apple.image", "apple", notrun))}, nil),
		past(9, passed, nil, nil),
		past(10, unknown, nil, nil),
	}
	slices.Reverse(runs) // the order they were stored in tells nothing
	s.hold(runs...)

	projects, err := s.Projects(t.Context())
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects %+v, %v", projects, err)
	}
	var machines []string
	for _, m := range projects[0].Machines {
		machines = append(machines, m.Machine)
	}
	slices.Sort(machines)

	same(t, "kinds of machine", machines, []string{"-", "apple", "pear"})
	for _, c := range []struct {
		list, machine string
		want          []string
	}{
		{"builds", "apple", []string{"5 apple.image", "4 nothing started", "3 apple.image", "1 apple.image"}},
		{"builds", "pear", []string{"4 nothing started"}},
		{"builds", "-", []string{"6 -.image", "4 nothing started"}},
		{"tests", "apple", []string{"3 apple.check"}},
		{"tests", "pear", []string{"2 pear.check"}},
		{"tests", "-", []string{}},
	} {
		same(t, c.list+" on "+c.machine, s.rows(c.list, c.machine), c.want)
	}
}

// only is the error of a call.
func only(_ any, err error) error { return err }

func TestWhatIsNotKnownIsUnknown(t *testing.T) {
	const nobody = "nobody\x00\xff" // PostgreSQL refuses both
	s := newShelf(t)
	// Of a project that has parts, a run without any makes no kind of machine.
	image := build(piece(1, "apple.image", "apple", boundary.PartStatePassed))
	image.Products = []boundary.Product{{Name: "orchard-image", Image: true}}
	run := past(1, boundary.PartStatePassed, []boundary.Build{image}, []boundary.TestRun{{
		Part: piece(1, "apple.check", "apple", boundary.PartStatePassed), TestPart: boundary.TestPart{Results: []boundary.Result{resultOf("test_a", 'P')}},
	}})
	run.Details = map[string]boundary.BuildDetail{image.Key: {Images: []boundary.BuildImage{imageOf("orchard-image", "")}}}
	s.hold(run, past(2, boundary.PartStatePassed, nil, nil))
	// of is the place in a list or the name of a thing, and wrong one that nobody knows; empty where nothing is named.
	for what, c := range map[string]struct {
		ask       func(project, machine, of string) error
		of, wrong string
	}{
		"builds":              {func(p, m, of string) error { return only(s.Builds(t.Context(), p, m, of)) }, "0", "nowhere"},
		"test runs":           {func(p, m, of string) error { return only(s.Tests(t.Context(), p, m, of)) }, "0", "nowhere"},
		"images":              {func(p, m, of string) error { return only(s.Images(t.Context(), p, m, of)) }, "0", "nowhere"},
		"sizes of an image":   {func(p, m, of string) error { return only(s.Image(t.Context(), p, m, of)) }, "orchard-image", nobody},
		"builds of a product": {func(p, m, of string) error { return only(s.Product(t.Context(), p, m, of)) }, "orchard-image", nobody},
		"history of a test":   {func(p, m, of string) error { return only(s.Test(t.Context(), p, m, of)) }, "a.py::test_a", nobody},
		"insights":            {func(p, m, _ string) error { return only(s.Insights(t.Context(), p, m)) }, "", ""},
		"what was made again": {func(p, m, _ string) error { return only(s.Rebuilt(t.Context(), p, m)) }, "", ""},
		"latest results":      {func(p, m, _ string) error { return only(s.Latest(t.Context(), p, m)) }, "", ""},
	} {
		if err := c.ask(orchard, "apple", c.of); err != nil {
			t.Errorf("the %s of what is known: %v", what, err)
		}
		unknown := map[string]error{
			"project": c.ask(nobody, "apple", c.of), "kind of machine": c.ask(orchard, nobody, c.of), "lack of a machine": c.ask(orchard, "-", c.of),
		}
		if c.wrong != "" {
			unknown["place or name"] = c.ask(orchard, "apple", c.wrong)
		}
		for name, err := range unknown {
			if !errors.Is(err, ErrUnknown) {
				t.Errorf("the %s of an unknown %s: %v", what, name, err)
			}
		}
	}
}

// All parts of a run begin at one moment, so only their place in the run tells the rows apart.
func TestAPageGoesOnWhereTheOneBeforeItEnded(t *testing.T) {
	s := newShelf(t)
	runs := []Run{past(1, boundary.PartStatePassed, nil, nil), past(2, boundary.PartStatePassed, nil, nil)}
	var want []string
	for i := range runs {
		products, images := []boundary.Product{}, []boundary.BuildImage{}
		for n := range 101 {
			name := fmt.Sprintf("apple.%03d", n)
			runs[i].Builds = append(runs[i].Builds, build(piece(i+1, name, "apple", boundary.PartStatePassed)))
			runs[i].Tests = append(runs[i].Tests, boundary.TestRun{Part: piece(i+1, name+"-check", "apple", boundary.PartStatePassed)})
			products, images = append(products, boundary.Product{Name: name, Image: true}), append(images, imageOf(name, ""))
			want = append(want, fmt.Sprint(i+1, " ", name))
		}
		runs[i].Builds[0].Products = products
		runs[i].Details = map[string]boundary.BuildDetail{"apple.000": {Images: images}}
	}
	slices.Reverse(want)
	s.hold(runs...)

	for list, read := range map[string]func(before string) (rows []string, next *string, err error){
		"builds": func(before string) (rows []string, next *string, err error) {
			page, err := s.Builds(t.Context(), orchard, "apple", before)
			for _, r := range page.Rows {
				rows = append(rows, r.Run+" "+*r.Part)
			}
			return rows, page.Next, err
		},
		"test runs": func(before string) (rows []string, next *string, err error) {
			page, err := s.Tests(t.Context(), orchard, "apple", before)
			for _, r := range page.Rows {
				rows = append(rows, r.Run+" "+strings.TrimSuffix(r.Part, "-check"))
			}
			return rows, page.Next, err
		},
		"images": func(before string) (rows []string, next *string, err error) {
			page, err := s.Images(t.Context(), orchard, "apple", before)
			for _, r := range page.Rows {
				rows = append(rows, r.Run+" "+r.Name)
			}
			return rows, page.Next, err
		},
	} {
		var got []string
		pages := 0
		for before := new("0"); before != nil && pages < 4; pages++ {
			rows, next, err := read(*before)
			if err != nil {
				t.Fatal(err)
			}
			got, before = append(got, rows...), next
		}

		same(t, list, got, want)
		same(t, "number of pages of the "+list, pages, 3)
	}
}

// full is a run with every figure.
func full() Run {
	at := console.Time(began.Add(time.Hour).UnixMilli())
	run := past(1, boundary.PartStateFailed, nil, nil)
	run.Commit = &boundary.Commit{ID: strings.Repeat("a", 40), Message: new("feat: a \"longer\" <b>ladder</b>")}
	part := func(name string, state boundary.PartState, from, ms int64) boundary.Part {
		p := piece(1, name, "apple", state)
		p.Label = "Label of " + name
		p.StartedAt, p.EndedAt = at+console.Time(from), at+console.Time(from+ms)
		p.LastOutputAt, p.DurationMs, p.Commit = p.EndedAt-1, &ms, run.Commit
		return p
	}
	image := build(part("apple.image", boundary.PartStateFailed, 1000, 40_000))
	image.Lookups = &boundary.Lookups{Wanted: 9, Found: 6}
	image.Waits = []boundary.Wait{{From: int64(at), Until: at + 1000, Holder: boundary.Holder{
		Kind: boundary.HolderKindJenkins, Text: "Waiting for a machine", Parts: []string{}, Machines: []boundary.HolderMachine{},
	}}}
	image.Products = []boundary.Product{{Name: "orchard-sdk"}, {Name: "orchard-image", Image: true}, {Name: "debug-image", Image: true}}
	image.Failures = []boundary.StepFailure{{Software: "kernel", Step: "compile", Reason: nil}}
	image.Warnings = []boundary.Warning{{Text: "lib-1.0-r0 do_package: two things\nand more", Count: 4}, {Text: "the oven is hot", Count: 1}}
	inner := build(part("apple.check.build", boundary.PartStatePassed, 43_000, 2000))
	inner.Inside, inner.Waits, inner.Warnings = new("apple.check"), []boundary.Wait{}, []boundary.Warning{}
	check := boundary.TestRun{Part: part("apple.check", boundary.PartStateFailed, 42_000, 9000), TestPart: boundary.TestPart{
		Total: new(3), Results: []boundary.Result{
			{Test: "a.py::test_ok", File: "a.py", Name: "test_ok", Requirement: new("REQ-007"), Outcome: boundary.ResultOutcomePassed, Order: 1, Values: []boundary.Value{}},
			{Test: "a.py::test_bad", File: "a.py", Name: "test_bad", Outcome: boundary.ResultOutcomeFailed, Order: 2, StartedAt: at + 44_000,
				Ms: new(int64(5)), Reason: new("it fell\nfar"), Values: []boundary.Value{
					{Name: "boot time", Value: 75, Unit: new("s"), Limits: []boundary.Limit{
						{Kind: boundary.LimitKindMax, Bound: 60, Requirement: new("REQ-012"), Distance: -15},
						{Kind: boundary.LimitKindMin, Bound: 50, Distance: 25},
					}, Left: new(-0.25), Standing: new(boundary.StandingBeyond)},
					{Name: "image size", Value: 0.1, Limits: []boundary.Limit{}},
				}},
		}}}
	lost := boundary.TestRun{Part: piece(1, "apple.soak", "", boundary.PartStateUnknown)}
	lost.StartedAt = 0
	run.Builds, run.Tests = []boundary.Build{image, inner}, []boundary.TestRun{check, lost}
	run.FilesGoneEarly, run.Files = new(false), []boundary.File{
		{Path: "out/apple.img", Size: new(int64(5)), Image: new(true)}, {Path: "out/apple.sum", Image: new(false), Deleted: true}, {Path: "notes"},
	}
	run.Layers = map[string]map[string]string{"apple.image": {"meta": "111", "meta-orchard": "222"}}
	run.Details = map[string]boundary.BuildDetail{"apple.image": {
		Steps:   []boundary.BuildStep{{Software: "kernel", Version: "6.1", Step: "compile", Start: int64(at) + 2000, Ms: 30_000, State: boundary.StepStateFailed}},
		Load:    &boundary.Load{BucketMs: 5000, Processor: []*float64{new(0.5), nil}, Memory: []*float64{nil, nil}},
		Outputs: []boundary.Output{{Software: "kernel", Step: "package"}},
		Rebuilt: []boundary.Rebuilt{
			{Software: "kernel", Ms: new(int64(30_000)), Causes: []boundary.Cause{{Software: "tool", Step: "unpack", Inputs: []string{"SRC_URI"}}}},
			{Software: "lib", Causes: []boundary.Cause{}, NotHeld: true}, {Software: "app"},
		},
		Images: []boundary.BuildImage{{Name: "orchard-image", Bytes: new(int64(5000)), Software: []boundary.Software{
			{Name: "libfruit", Software: "fruit", Version: "74-2", Bytes: new(int64(900))},
		}}},
	}}
	return run
}

func TestAStoredRunIsTheRunThatWasSaved(t *testing.T) {
	s := newShelf(t)
	run := full()
	s.hold(run)
	s.hold(run) // saved again, it takes the place of what was there

	got, err := s.Run(t.Context(), "apple", "1")
	if err != nil {
		t.Fatal(err)
	}

	same(t, "builds", got.Builds, run.Builds)
	same(t, "test runs", got.Tests, run.Tests)
	same(t, "files", got.Files, run.Files)
	same(t, "run", []any{got.Job, got.Run, got.Number, got.Project, got.State, got.StartedAt, int64(got.EndedAt), got.Commit}, []any{
		"apple", "1", 1, orchard, boundary.PartStateFailed, run.Started.UnixMilli(), run.Ended.UnixMilli(), run.Commit,
	})
	for _, name := range []string{"2", "1~1", "x", "1~x", ""} {
		if _, err := s.Run(t.Context(), "apple", name); !errors.Is(err, ErrUnknown) {
			t.Errorf("run %q: %v, want that it is not known", name, err)
		}
	}
}

// A job that is made again counts from 1 again. Each run that an answer names has to lead to that run, not to the newer one.
func TestAnAnswerTellsARunFromTheNewerOneOfItsNumber(t *testing.T) {
	s := newShelf(t)
	runs := append([]Run{}, full(), full())
	dated(runs, runs[0].Started, began.AddDate(0, 0, 1))
	// What only the older one has is told of it alone.
	check := &runs[1].Tests[0]
	check.Label, check.Results[1].Values[0].Name = "Another label", "start time"
	s.hold(runs...)
	named := regexp.MustCompile(`"run":"([^"]*)"`)
	names := map[string]string{"1": "newer", fmt.Sprintf("1~%d", runs[0].Started.Unix()): "older"}
	told := func(answer any, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		text, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, run := range named.FindAllStringSubmatch(string(text), -1) {
			out = append(out, cmp.Or(names[run[1]], run[1]))
		}
		return strings.Join(out, " ")
	}

	insights, err := s.Insights(t.Context(), orchard, "apple")

	same(t, "margins, each with its latest runs before its own", told(insights.Margins, err), "older newer older older newer newer")
	same(t, "reliability of two tests", told(insights.Reliability, err), "older newer older newer")
	same(t, "latest result of each set of tests", told(s.Latest(t.Context(), orchard, "apple")), "newer older")
	same(t, "a test, and three values of it", told(s.Test(t.Context(), orchard, "apple", "a.py::test_bad")), strings.Repeat("older newer ", 3)+"older newer")
	same(t, "builds of a product", told(s.Product(t.Context(), orchard, "apple", "orchard-image")), "older newer")
	same(t, "images, each before the one it is compared with", told(s.Images(t.Context(), orchard, "apple", "0")), "newer older older")
	same(t, "sizes of an image", told(s.Image(t.Context(), orchard, "apple", "orchard-image")), "older newer")
	same(t, "what an image and the layers of three products are compared with", told(s.Build(t.Context(), "apple", "1", "apple.image")), "older older older older")
}

func TestAStorageWithoutRoomIsCalledFull(t *testing.T) {
	s := newShelf(t)
	test.Full(t, s.at)

	err := s.Save(t.Context(), full())

	same(t, "the trouble", Trouble(err), "the storage is full")
}

// A build that passed left nothing unmade, so no later one is compared with what came before the last two of those.
func TestSignaturesAreKeptAsFarBackAsABuildIsComparedWith(t *testing.T) {
	s := newShelf(t)
	runs := bakes(orchard,
		built{machine: "apple", products: "orchard-image", minutes: "1 1F 1 1F 1 1F"},
		built{machine: "apple", products: "debug-image", minutes: ". 1 . . . ."},
		built{machine: "pear", products: "orchard-image", minutes: "1 . . . . ."},
	)
	for i := range runs {
		runs[i].Signatures = map[string]records.Signatures{}
		for _, b := range runs[i].Builds {
			runs[i].Signatures[b.Key] = records.Signatures{}
		}
	}
	s.hold(runs...)

	for machine, want := range map[string][]string{"apple": {"6 apple.0", "5 apple.0", "4 apple.0", "3 apple.0", "2 apple.1"}, "pear": {"1 pear.2"}} {
		signed, err := s.Signed(t.Context(), orchard, machine, began.AddDate(0, 0, 1), Key{})
		if err != nil {
			t.Fatal(err)
		}
		kept := []string{}
		for _, b := range signed {
			kept = append(kept, fmt.Sprintf("%d %s", int(b.Started.Sub(began).Hours()), b.part))
		}
		same(t, "builds for "+machine+" with signatures", kept, want)
	}
}

// slowSecond makes the database take 4 s to store the run with the number 2.
func (s *shelf) slowSecond() {
	s.t.Helper()
	_, err := s.pool.Exec(s.t.Context(), `CREATE FUNCTION slowly() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN PERFORM pg_sleep(4); RETURN NEW; END $$;
		CREATE TRIGGER slowly BEFORE INSERT ON run FOR EACH ROW WHEN (NEW.number = 2) EXECUTE FUNCTION slowly()`)
	if err != nil {
		s.t.Fatal(err)
	}
}

// What is read of a run that has ended can be large, and a run that goes on is saved again soon.
func TestOnlyARunThatIsReadWholeMayTakeLongToBeSaved(t *testing.T) {
	for name, complete := range map[string]bool{"read whole": true, "not yet": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newShelf(t)
			s.slowSecond()
			run := past(2, boundary.PartStatePassed, nil, nil)
			run.Complete = complete

			err := s.Save(t.Context(), run)

			if complete && err != nil {
				t.Errorf("a run that takes 4 s is not saved: %v", err)
			}
			if !complete && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("a run that takes 4 s gives %v, want that its time is over", err)
			}
		})
	}
}

func TestARunIsSavedWhileAnotherOfItsJobTakesLong(t *testing.T) {
	s := newShelf(t)
	s.hold(past(1, boundary.PartStatePassed, nil, nil))
	s.slowSecond()
	slow := make(chan error, 1)
	go func() { slow <- s.Save(t.Context(), past(2, boundary.PartStatePassed, nil, nil)) }()
	for sleeps := false; !sleeps; time.Sleep(10 * time.Millisecond) {
		if len(slow) > 0 {
			t.Fatalf("the slow run was never on: %v", <-slow)
		}
		const asks = "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'PgSleep')"
		if err := s.pool.QueryRow(t.Context(), asks).Scan(&sleeps); err != nil {
			t.Fatal(err)
		}
	}
	other := past(3, boundary.PartStateRunning, nil, nil)
	other.Ended, other.Complete = nil, false

	err := s.Save(t.Context(), other)

	if err != nil {
		t.Errorf("the other run is not saved: %v", err)
	}
	if err := <-slow; err != nil {
		t.Errorf("the slow run is not saved: %v", err)
	}
}

func TestWhatABuildDidIsStored(t *testing.T) {
	s := newShelf(t)
	run := full()
	s.hold(run)
	s.hold(run)

	loaded, err := s.Load(t.Context(), run.Key)
	if err != nil {
		t.Fatal(err)
	}

	same(t, "what is loaded", loaded.Details, run.Details)
	same(t, "layers that are loaded", loaded.Layers, run.Layers)
	first := run.Details["apple.image"]
	for _, p := range run.Builds[0].Products {
		first.Layers = append(first.Layers, boundary.ProductLayers{Product: p.Name, Count: new(2)})
	}
	for part, want := range map[string]boundary.BuildDetail{
		"apple.image": first, "apple.check.build": {Images: []boundary.BuildImage{}, Layers: []boundary.ProductLayers{}},
	} {
		got, err := s.Build(t.Context(), "apple", "1", part)
		if err != nil {
			t.Fatalf("%s: %v", part, err)
		}
		same(t, "what "+part+" did", *got, want)
	}
	for _, at := range [][2]string{{"2", "apple.image"}, {"1", "nobody"}, {"1", "apple.check"}} {
		if _, err := s.Build(t.Context(), "apple", at[0], at[1]); !errors.Is(err, ErrUnknown) {
			t.Errorf("build %s of run %s: %v, want that it is not known", at[1], at[0], err)
		}
	}
}

func TestTheDependenciesOfABuildAreStored(t *testing.T) {
	s := newShelf(t)
	run := full()
	graph := boundary.Graph{Software: []string{"kernel", "tool"}, Needs: [][]int{{0, 1}}}
	run.Graphs = map[string]boundary.Graph{"apple.image": graph}
	s.hold(run)
	run.Graphs = nil
	s.hold(run) // what is not given stays

	for part, want := range map[string]boundary.Graph{"apple.image": graph, "apple.check.build": {}} {
		got, err := s.Graph(t.Context(), "apple", "1", part)
		if err != nil {
			t.Fatalf("%s: %v", part, err)
		}
		same(t, "dependencies in "+part, *got, want)
	}
	for _, at := range [][2]string{{"2", "apple.image"}, {"1", "nobody"}, {"1", "apple.check"}} {
		if _, err := s.Graph(t.Context(), "apple", at[0], at[1]); !errors.Is(err, ErrUnknown) {
			t.Errorf("dependencies in build %s of run %s: %v, want that it is not known", at[1], at[0], err)
		}
	}
}

func TestTheKindOfPartThatARunLacksIsAnEmptyList(t *testing.T) {
	s := newShelf(t)
	s.hold(past(1, boundary.PartStateFailed, nil, nil))

	got, err := s.Run(t.Context(), "apple", "1")
	if err != nil {
		t.Fatal(err)
	}

	// An empty list and none at all look alike when they are printed, but not in JSON.
	lists, err := json.Marshal([]any{got.Builds, got.Tests})
	if err != nil {
		t.Fatal(err)
	}
	same(t, "builds and test runs", string(lists), "[[],[]]")
}

func TestARowSaysWhatItsPartDid(t *testing.T) {
	s := newShelf(t)
	run := full()
	bare := run.Builds[1]
	bare.Key, bare.StartedAt, bare.Inside, bare.Lookups = "apple.bare", bare.StartedAt-1, nil, &boundary.Lookups{}
	run.Builds = append(run.Builds, bare)
	check := &run.Tests[0]
	for n, letter := range "SEP" {
		more := resultOf(fmt.Sprintf("test_more_%d", n), letter)
		more.Order = n + 3
		check.Results = append(check.Results, more)
	}
	check.Total = new(len(check.Results))
	slices.Reverse(check.Results) // the order they were stored in tells nothing
	s.hold(run)
	row := func(p boundary.Part, at int64) boundary.Row {
		return boundary.Row{Job: "apple", Run: "1", Number: 1, State: p.State, StartedAt: at, DurationMs: p.DurationMs, Commit: p.Commit}
	}

	builds, err := s.Builds(t.Context(), orchard, "apple", "0")
	if err != nil || len(builds.Rows) != 3 {
		t.Fatalf("builds %+v, %v", builds, err)
	}
	tests, err := s.Tests(t.Context(), orchard, "apple", "0")
	if err != nil || len(tests.Rows) != 1 {
		t.Fatalf("test runs %+v, %v", tests, err)
	}
	lost, err := s.Tests(t.Context(), orchard, "-", "0")
	if err != nil || len(lost.Rows) != 1 {
		t.Fatalf("test runs on an unknown machine %+v, %v", lost, err)
	}

	inner, nothing, image, tested := builds.Rows[0], builds.Rows[1], builds.Rows[2], tests.Rows[0]
	of := func(b boundary.BuildRow) boundary.Row {
		return boundary.Row{Job: b.Job, Run: b.Run, Number: b.Number, State: b.State, StartedAt: b.StartedAt, DurationMs: b.DurationMs, Commit: b.Commit}
	}
	ofTest := func(x boundary.TestRow) boundary.Row {
		return boundary.Row{Job: x.Job, Run: x.Run, Number: x.Number, State: x.State, StartedAt: x.StartedAt, DurationMs: x.DurationMs, Commit: x.Commit}
	}
	same(t, "row of the build", of(image), row(run.Builds[0].Part, int64(run.Builds[0].StartedAt)))
	same(t, "names of the build", []any{image.Part, image.Label, image.Inside}, []any{new("apple.image"), new("Label of apple.image"), (*string)(nil)})
	same(t, "lookups of the build", image.Lookups, run.Builds[0].Lookups)
	same(t, "lookups of a build that looked for nothing", nothing.Lookups, &boundary.Lookups{})
	same(t, "lookups of a build that reported none", inner.Lookups, (*boundary.Lookups)(nil))
	same(t, "failures of the build", image.Failures, run.Builds[0].Failures)
	same(t, "how much the builds made again", []any{image.Rebuilt, inner.Rebuilt}, []any{new(3), (*int)(nil)})
	same(t, "products of the build", image.Products, run.Builds[0].Products)
	same(t, "test run that holds the other build", inner.Inside, new("apple.check"))
	same(t, "row of the test run", ofTest(tested), row(check.Part, int64(check.StartedAt)))
	same(t, "strip, in the order the tests ran", tested.Strip, []boundary.Strip{
		{Outcome: boundary.ResultOutcomePassed}, {Outcome: boundary.ResultOutcomeFailed, Ms: new(int64(5))},
		{Outcome: boundary.ResultOutcomeSkipped, Ms: new(int64(5))}, {Outcome: boundary.ResultOutcomeError, Ms: new(int64(5))},
		{Outcome: boundary.ResultOutcomePassed, Ms: new(int64(5))},
	})
	same(t, "failures of the test run", tested.Failures, []boundary.TestFailure{
		{Test: "a.py::test_bad", Name: "test_bad", Reason: new("it fell\nfar")}, {Test: "a.py::test_more_1", Name: "test_more_1", Reason: new("it fell")},
	})
	same(t, "row of a test run whose start is not known", ofTest(lost.Rows[0]), row(run.Tests[1].Part, run.Started.UnixMilli()))
	same(t, "strip of a test run without results", lost.Rows[0].Strip, []boundary.Strip(nil))
}

func TestTextThatPostgreSQLRefusesIsStored(t *testing.T) {
	s := newShelf(t)
	long := "a.py::test_" + strings.Repeat("x", 5000)
	run := full()
	results := run.Tests[0].Results
	results[0].Test, results[0].Name, results[0].Reason, results[0].Requirement = long, long, new("it \x00 fell \xff far"), new("REQ\x00")
	run.Tests[0].Label = "Check\x00"
	s.hold(run)

	got, err := s.Run(t.Context(), "apple", "1")
	if err != nil {
		t.Fatal(err)
	}

	same(t, "name of the test", got.Tests[0].Results[0].Test, long)
	same(t, "reason", got.Tests[0].Results[0].Reason, new("it \uFFFD fell \uFFFD far"))
	same(t, "requirement", got.Tests[0].Results[0].Requirement, new("REQ\uFFFD"))
	same(t, "label", got.Tests[0].Label, "Check\uFFFD")
}

var errMock = errors.New("the connection is lost")

// mockConnection is the database, but that the question whose turn it is fails: when it is asked, when a row is read, or at the
// end of the rows.
type mockConnection struct {
	repository.DBTX
	turn int
	when string
}

func (m *mockConnection) fails() bool {
	m.turn--
	return m.turn == 0
}

func (m *mockConnection) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if m.fails() {
		return pgconn.CommandTag{}, errMock
	}
	return m.DBTX.Exec(ctx, sql, args...)
}

func (m *mockConnection) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if m.fails() {
		return mockRows{}
	}
	return m.DBTX.QueryRow(ctx, sql, args...)
}

func (m *mockConnection) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if !m.fails() {
		return m.DBTX.Query(ctx, sql, args...)
	}
	if m.when == "asked" {
		return nil, errMock
	}
	rows, err := m.DBTX.Query(ctx, sql, args...)
	return mockRows{rows, m.when == "read"}, err
}

// mockRows are rows of which the first cannot be read, or whose end never comes.
type mockRows struct {
	pgx.Rows
	unread bool
}

func (m mockRows) Next() bool { return m.unread || m.Rows.Next() }

func (m mockRows) Scan(into ...any) error {
	if m.unread || m.Rows == nil {
		return errMock
	}
	return m.Rows.Scan(into...)
}

func (m mockRows) Err() error { return errMock }

// An answer that lacks what could not be read would pass for the whole one.
func TestAQuestionFailsWithEachQueryBehindIt(t *testing.T) {
	s, _ := holding(t)
	if err := s.KeepSession(t.Context(), []byte("token"), began, began.Add(-time.Hour), began.Add(-time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	run, later := full().Key, began.AddDate(0, 0, 1)
	signed, err := s.Signed(t.Context(), orchard, "apple", later, Key{})
	if err != nil || len(signed) != 1 {
		t.Fatalf("the builds with signatures: %v, %v", signed, err)
	}
	for name, ask := range map[string]func(s *Store) error{
		"Known":      func(s *Store) error { return only(s.Known(t.Context())) },
		"Load":       func(s *Store) error { return only(s.Load(t.Context(), run)) },
		"Run":        func(s *Store) error { return only(s.Run(t.Context(), "apple", "1")) },
		"Build":      func(s *Store) error { return only(s.Build(t.Context(), "apple", "1", "apple.image")) },
		"Graph":      func(s *Store) error { return only(s.Graph(t.Context(), "apple", "1", "apple.image")) },
		"Signed":     func(s *Store) error { return only(s.Signed(t.Context(), orchard, "apple", later, Key{})) },
		"Signatures": func(s *Store) error { return only(s.Signatures(t.Context(), signed[0])) },
		"Messages":   func(s *Store) error { return only(s.Messages(t.Context(), []string{strings.Repeat("a", 40)})) },
		"Projects":   func(s *Store) error { return only(s.Projects(t.Context())) },
		"Builds":     func(s *Store) error { return only(s.Builds(t.Context(), orchard, "apple", "0")) },
		"Tests":      func(s *Store) error { return only(s.Tests(t.Context(), orchard, "apple", "0")) },
		"Images":     func(s *Store) error { return only(s.Images(t.Context(), orchard, "apple", "0")) },
		"Image":      func(s *Store) error { return only(s.Image(t.Context(), orchard, "apple", "orchard-image")) },
		"Product":    func(s *Store) error { return only(s.Product(t.Context(), orchard, "apple", "orchard-image")) },
		"Test":       func(s *Store) error { return only(s.Test(t.Context(), orchard, "apple", "a.py::test_bad")) },
		"Insights":   func(s *Store) error { return only(s.Insights(t.Context(), orchard, "apple")) },
		"Latest":     func(s *Store) error { return only(s.Latest(t.Context(), orchard, "apple")) },
		"Rebuilt":    func(s *Store) error { return only(s.Rebuilt(t.Context(), orchard, "apple")) },
		"Session": func(s *Store) error {
			_, _, err := s.Session(t.Context(), []byte("token"))
			return err
		},
		"UseSession":  func(s *Store) error { return s.UseSession(t.Context(), []byte("token"), time.Now()) },
		"EndSessions": func(s *Store) error { return s.EndSessions(t.Context(), [][]byte{[]byte("other")}) },
	} {
		for _, when := range []string{"asked", "read", "ended"} {
			for turn := 1; ; turn++ {
				connection := &mockConnection{s.pool, turn, when}

				err := ask(&Store{s.pool, repository.New(connection)})

				if connection.turn > 0 {
					if err != nil || turn == 1 {
						t.Errorf("%s without a failure, after %d queries: %v", name, turn-1, err)
					}
					break
				}
				if !errors.Is(err, errMock) || errors.Is(err, ErrUnknown) {
					t.Errorf("%s gives %v when query %d fails as it is %s, want the error of the connection", name, err, turn, when)
				}
			}
		}
	}
}

// mockFailure lets the database refuse the statement of a transaction whose turn it is, and so all that follow.
type mockFailure struct{ turn int }

func (m *mockFailure) TraceQueryStart(ctx context.Context, conn *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	if conn.PgConn().TxStatus() == 'T' {
		if m.turn--; m.turn == 0 {
			if _, err := conn.PgConn().Exec(ctx, "SELECT 1 / 0").ReadAll(); err == nil {
				panic("the transaction still stands")
			}
		}
	}
	return ctx
}

func (m *mockFailure) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestAChangeIsKeptWholeOrNotAtAll(t *testing.T) {
	s, _ := holding(t)
	failure := &mockFailure{}
	config, err := pgxpool.ParseConfig(s.at)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Tracer = failure
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	failing := &Store{pool, repository.New(pool)}
	kept := func() []string { return append(test.Rows(t, s.at, "sessions"), answers(t, s.Store)) }
	run := full()
	run.State, run.Commit = boundary.PartStatePassed, &boundary.Commit{ID: strings.Repeat("b", 40), Message: new("fix: a ladder")}
	run.Graphs, run.Signatures = map[string]boundary.Graph{"apple.image": {}}, map[string]records.Signatures{"apple.image": {}}
	for name, change := range map[string]func() error{
		"Save":        func() error { return failing.Save(t.Context(), run) },
		"Mark":        func() error { return failing.Mark(t.Context(), []Gone{{run.Key, true, []string{"notes"}}}) },
		"KeepSession": func() error { return failing.KeepSession(t.Context(), []byte("token"), began, began, began, nil) },
	} {
		before := kept()
		for turn := 1; ; turn++ {
			failure.turn = turn

			err := change()

			if failure.turn > 0 {
				if after := kept(); err != nil || reflect.DeepEqual(after, before) {
					t.Errorf("%s without a failure gives %v, and changes nothing: %t", name, err, reflect.DeepEqual(after, before))
				}
				break
			}
			if err == nil {
				t.Errorf("%s gives no error when statement %d fails", name, turn)
			}
			same(t, fmt.Sprintf("what is kept when statement %d of %s fails", turn, name), kept(), before)
		}
	}
}
