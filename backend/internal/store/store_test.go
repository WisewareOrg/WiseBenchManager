package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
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
	projects, err := s.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	builds, err := s.Builds(t.Context(), orchard, "-", "0")
	if err != nil {
		t.Fatal(err)
	}
	all := []any{projects, builds}
	add := func(answer any, err error) {
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, answer)
	}
	add(s.Run(t.Context(), "apple", "1"))
	add(s.Build(t.Context(), "apple", "1", "apple.image"))
	add(s.Graph(t.Context(), "apple", "1", "apple.image"))
	add(s.Images(t.Context(), orchard, "apple", "0"))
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

// updated is the storage of an older Souschef, which had the first few migrations and stored what the SQL says, after an
// update.
func updated(t *testing.T, of int, stored string) *Store {
	t.Helper()
	at := test.Database(t)
	shipped, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil || len(shipped) <= of {
		t.Fatalf("there is no migration after the first %d: %v, %v", of, shipped, err)
	}
	older := fstest.MapFS{}
	for _, name := range shipped[:of] {
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		older[name] = &fstest.MapFile{Data: body}
	}
	before, err := open(t.Context(), at, older)
	if err != nil {
		t.Fatal(err)
	}
	_, err = before.pool.Exec(t.Context(), stored)
	before.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// A run that an older Souschef stored is read again, as far as Jenkins has it, for what that one did not keep.
func TestAnUpdateReadsOlderRunsAgain(t *testing.T) {
	for name, of := range map[string]int{"before lists of files were kept": 2, "before measured values were kept": 3, "before the steps of builds were kept": 4,
		"before what builds made was kept": 5, "before causes were kept": 6, "before messages, warnings and layers were kept": 8, "before installed sizes were kept": 9, "before the time of what was made again was kept": 10} {
		t.Run(name, func(t *testing.T) {
			updated := updated(t, of, `WITH j AS (INSERT INTO job (name, project) VALUES ('apple', 'apple') RETURNING id),
				r AS (INSERT INTO run (job, number, started, ended, state, commit_id, complete) SELECT id, 1, now(), now(), 'passed', 'aaaaaaa', true FROM j RETURNING id)
				INSERT INTO part (run, key, ord, kind, label, state, rest) SELECT id, '-.image', 0, 'build', 'Image', 'passed', '{}' FROM r`)

			known, err := updated.Known(t.Context())
			if err != nil || len(known) != 1 {
				t.Fatalf("stored runs %+v, %v", known, err)
			}
			same(t, "whether all of the run is stored", known[0].Complete, false)
			run, err := updated.Run(t.Context(), "apple", "1")
			if err != nil {
				t.Fatal(err)
			}
			same(t, "files of the run", run.Files, []boundary.File(nil))
			same(t, "commit of the run", run.Commit, &boundary.Commit{ID: "aaaaaaa"})
			if len(run.Builds) != 1 {
				t.Fatalf("builds %+v, want the one that is stored", run.Builds)
			}
			same(t, "warnings of its build", run.Builds[0].Warnings, []boundary.Warning(nil))
		})
	}
}

// Jenkins may have deleted what the sizes were in, but the versions were stored.
func TestTheVersionsInOlderImagesStay(t *testing.T) {
	s := updated(t, 9, `WITH j AS (INSERT INTO job (name, project) VALUES ('apple', 'apple') RETURNING id),
		r AS (INSERT INTO run (job, number, started, ended, state, complete)
			SELECT id, n, now() + n * interval '1 hour', now() + n * interval '1 hour', 'passed', true FROM j, generate_series(1, 2) AS n RETURNING id, number),
		p AS (INSERT INTO part (run, key, ord, kind, label, state, rest) SELECT id, '-.image', 0, 'build', 'Image', 'passed', '{}' FROM r RETURNING id, run)
		INSERT INTO product (part, name, image, made, software) SELECT p.id, 'orchard-image', true, true, json_build_array(
			json_build_object('name', 'libfruit', 'software', 'fruit', 'version', r.number::text),
			json_build_object('name', 'fruit-doc', 'software', 'fruit', 'version', r.number::text),
			json_build_object('name', 'app', 'software', 'app', 'version', '1')) FROM p JOIN r ON r.id = p.run`)

	page, err := s.Images(t.Context(), "apple", "-", "0")
	if err != nil {
		t.Fatal(err)
	}

	same(t, "images", grown(page.Rows), []string{
		"2 -.image orchard-image of -, grew -, since 1 -.image: fruit 1 to 2; no sizes to compare",
		"1 -.image orchard-image of -, grew -, the first: not known; no sizes to compare",
	})
}

// Jenkins may have deleted what told of them, but what each build made again was stored with its detail. Of the three here
// one stored all of it, one lacks a time, and one stored nothing of it.
func TestWhatOlderBuildsMadeAgainStays(t *testing.T) {
	s := updated(t, 10, `WITH j AS (INSERT INTO job (name, project) VALUES ('apple', 'apple') RETURNING id),
		r AS (INSERT INTO run (job, number, started, ended, state, complete) SELECT id, n, now(), now(), 'passed', true FROM j, generate_series(1, 3) AS n RETURNING id, number),
		p AS (INSERT INTO part (run, key, ord, kind, label, state, rest) SELECT id, '-.image', 0, 'build', 'Image', 'passed', '{}' FROM r RETURNING id, run)
		INSERT INTO detail (part, body) SELECT p.id, CASE r.number
			WHEN 1 THEN '{"rebuilt": [{"software": "kernel", "ms": 9000, "causes": null, "notHeld": false}, {"software": "lib", "ms": 500, "causes": [], "notHeld": true}]}'
			WHEN 2 THEN '{"rebuilt": [{"software": "kernel", "ms": null, "causes": null, "notHeld": false}]}'
			ELSE '{"rebuilt": null}' END::json FROM p JOIN r ON r.id = p.run`)

	got, err := s.Rebuilt(t.Context(), "apple", "-")
	if err != nil {
		t.Fatal(err)
	}

	same(t, "runs that count", got.Runs, 1)
	same(t, "software made again", averages(got), []string{"kernel 9000 ms, 1 runs", "lib 500 ms, 1 runs"})
}

// repair does what the README says after a migration that was cut off or failed: it sets the number of the last one that
// is whole.
func repair(t *testing.T, at string, whole int) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(t.Context(), "UPDATE schema_migrations SET version = $1, dirty = false", whole); err != nil {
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

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
	}
}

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

func TestAListOfWhatIsNotKnownIsUnknown(t *testing.T) {
	s := newShelf(t)
	// Of a project that has parts, a run without any makes no kind of machine.
	s.hold(past(1, boundary.PartStatePassed, []boundary.Build{build(piece(1, "apple.image", "apple", boundary.PartStatePassed))}, nil),
		past(2, boundary.PartStatePassed, nil, nil))
	same(t, "test runs of a machine that is known and has none", s.rows("tests", "apple"), []string{})
	for name, at := range map[string][3]string{
		"project":           {"nobody", "apple", "0"},
		"kind of machine":   {orchard, "nobody", "0"},
		"lack of a machine": {orchard, "-", "0"},
		"place in the list": {orchard, "apple", "nowhere"},
	} {
		if _, err := s.Builds(t.Context(), at[0], at[1], at[2]); !errors.Is(err, ErrUnknown) {
			t.Errorf("builds of an unknown %s: %v", name, err)
		}
		if _, err := s.Tests(t.Context(), at[0], at[1], at[2]); !errors.Is(err, ErrUnknown) {
			t.Errorf("tests of an unknown %s: %v", name, err)
		}
	}
}

// All parts of the run begin at one moment, so only their place in the run tells the rows apart.
func TestAPageGoesOnWhereTheOneBeforeItEnded(t *testing.T) {
	s := newShelf(t)
	run := past(1, boundary.PartStatePassed, nil, nil)
	var want []string
	for n := range 101 {
		name := fmt.Sprintf("apple.%d", n)
		run.Builds = append(run.Builds, build(piece(1, name, "apple", boundary.PartStatePassed)))
		run.Tests = append(run.Tests, boundary.TestRun{Part: piece(1, name+"-check", "apple", boundary.PartStatePassed)})
		want = append(want, name)
	}
	slices.Reverse(want)
	s.hold(run)

	var builds, tests []string
	var pages int
	for before := new("0"); before != nil; pages++ {
		page, err := s.Builds(t.Context(), orchard, "apple", *before)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Rows {
			builds = append(builds, *r.Part)
		}
		before = page.Next
	}
	for before := new("0"); before != nil; pages++ {
		page, err := s.Tests(t.Context(), orchard, "apple", *before)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Rows {
			tests = append(tests, strings.TrimSuffix(r.Part, "-check"))
		}
		before = page.Next
	}

	same(t, "builds", builds, want)
	same(t, "test runs", tests, want)
	same(t, "number of pages of both", pages, 4)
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
			{Test: "a.py::test_ok", File: "a.py", Name: "test_ok", Outcome: boundary.ResultOutcomePassed, Order: 1, Values: []boundary.Value{}},
			{Test: "a.py::test_bad", File: "a.py", Name: "test_bad", Outcome: boundary.ResultOutcomeFailed, Order: 2, StartedAt: at + 44_000,
				Ms: new(int64(5)), Reason: new("it fell\nfar"), Values: []boundary.Value{
					{Name: "boot time", Value: 75, Unit: new("s"), Limits: []boundary.Limit{
						{Kind: boundary.LimitKindMax, Bound: 60, Requirement: new("SRS012"), Distance: -15},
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

// slowly makes the database take a time to store a run.
func (s *shelf) slowly(seconds int) {
	s.t.Helper()
	_, err := s.pool.Exec(s.t.Context(), fmt.Sprintf(`CREATE FUNCTION slowly() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN PERFORM pg_sleep(%d); RETURN NEW; END $$;
		CREATE TRIGGER slowly BEFORE INSERT ON run FOR EACH ROW WHEN (NEW.number = 2) EXECUTE FUNCTION slowly()`, seconds))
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
			s.slowly(4)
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
	s.slowly(4)
	slow := make(chan error, 1)
	go func() { slow <- s.Save(t.Context(), past(2, boundary.PartStatePassed, nil, nil)) }()
	for sleeps := false; !sleeps; time.Sleep(10 * time.Millisecond) {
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
	s.hold(run)
	row := func(p boundary.Part, at int64) boundary.Row {
		return boundary.Row{Job: "apple", Run: "1", Number: 1, State: p.State, StartedAt: at, DurationMs: p.DurationMs, Commit: p.Commit}
	}

	builds, err := s.Builds(t.Context(), orchard, "apple", "0")
	if err != nil || len(builds.Rows) != 2 {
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

	inner, image, check := builds.Rows[0], builds.Rows[1], tests.Rows[0]
	of := func(b boundary.BuildRow) boundary.Row {
		return boundary.Row{Job: b.Job, Run: b.Run, Number: b.Number, State: b.State, StartedAt: b.StartedAt, DurationMs: b.DurationMs, Commit: b.Commit}
	}
	ofTest := func(x boundary.TestRow) boundary.Row {
		return boundary.Row{Job: x.Job, Run: x.Run, Number: x.Number, State: x.State, StartedAt: x.StartedAt, DurationMs: x.DurationMs, Commit: x.Commit}
	}
	same(t, "row of the build", of(image), row(run.Builds[0].Part, int64(run.Builds[0].StartedAt)))
	same(t, "names of the build", []any{image.Part, image.Label, image.Inside}, []any{new("apple.image"), new("Label of apple.image"), (*string)(nil)})
	same(t, "lookups of the build", image.Lookups, run.Builds[0].Lookups)
	same(t, "failures of the build", image.Failures, run.Builds[0].Failures)
	same(t, "how much the builds made again", []any{image.Rebuilt, inner.Rebuilt}, []any{new(3), (*int)(nil)})
	same(t, "products of the build", image.Products, run.Builds[0].Products)
	same(t, "test run that holds the other build", inner.Inside, new("apple.check"))
	same(t, "row of the test run", ofTest(check), row(run.Tests[0].Part, int64(run.Tests[0].StartedAt)))
	same(t, "strip, in the order the tests ran", check.Strip, []boundary.Strip{
		{Outcome: boundary.ResultOutcomePassed}, {Outcome: boundary.ResultOutcomeFailed, Ms: new(int64(5))},
	})
	same(t, "failures of the test run", check.Failures, []boundary.TestFailure{{Test: "a.py::test_bad", Name: "test_bad", Reason: new("it fell\nfar")}})
	same(t, "row of a test run whose start is not known", ofTest(lost.Rows[0]), row(run.Tests[1].Part, run.Started.UnixMilli()))
	same(t, "strip of a test run without results", lost.Rows[0].Strip, []boundary.Strip(nil))
}

func TestTextThatPostgreSQLRefusesIsStored(t *testing.T) {
	s := newShelf(t)
	long := "a.py::test_" + strings.Repeat("x", 5000)
	run := full()
	results := run.Tests[0].Results
	results[0].Test, results[0].Name, results[0].Reason = long, long, new("it \x00 fell \xff far")
	run.Tests[0].Label = "Check\x00"
	s.hold(run)

	got, err := s.Run(t.Context(), "apple", "1")
	if err != nil {
		t.Fatal(err)
	}

	same(t, "name of the test", got.Tests[0].Results[0].Test, long)
	same(t, "reason", got.Tests[0].Results[0].Reason, new("it \uFFFD fell \uFFFD far"))
	same(t, "label", got.Tests[0].Label, "Check\uFFFD")
}

var errMock = errors.New("the mock connection fails")

// mockConnection fails when it is asked, when a row is read, or at the end of the rows.
type mockConnection struct{ asked, read bool }

func (c mockConnection) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errMock
}

func (c mockConnection) Query(context.Context, string, ...any) (pgx.Rows, error) {
	if c.asked {
		return nil, errMock
	}
	return mockRows{read: c.read}, nil
}

func (c mockConnection) QueryRow(context.Context, string, ...any) pgx.Row { return mockRows{} }

// mockRows has a row that cannot be read, or none and an error at the end.
type mockRows struct {
	pgx.Rows
	read bool
}

func (r mockRows) Next() bool        { return r.read }
func (r mockRows) Scan(...any) error { return errMock }
func (r mockRows) Err() error {
	if r.read {
		return nil
	}
	return errMock
}
func (r mockRows) Close() {}

func TestEveryQueryGivesItsErrorBack(t *testing.T) {
	for name, fails := range map[string]mockConnection{
		"when it is asked":       {asked: true},
		"when a row is read":     {read: true},
		"at the end of the rows": {},
	} {
		t.Run(name, func(t *testing.T) {
			queries := reflect.ValueOf(repository.New(fails))
			called := 0
			for method, of := range queries.Methods() {
				kind := of.Type()
				if kind.NumOut() == 0 || kind.Out(kind.NumOut()-1) != reflect.TypeFor[error]() {
					continue // WithTx, which asks nothing
				}
				in := []reflect.Value{reflect.ValueOf(t.Context())}
				for i := 1; i < kind.NumIn(); i++ {
					in = append(in, reflect.Zero(kind.In(i)))
				}

				out := of.Call(in)

				called++
				if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, errMock) {
					t.Errorf("%s gives %v, want the error of the connection", method.Name, err)
				}
			}
			if called == 0 {
				t.Error("there is no query")
			}
		})
	}
}
