package live

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

const (
	orchard = "group/orchard"
	// at is where the job lives in the mock.
	at = "/jenkins/job/group/job/orchard"
)

// follows is a Live that reads the mock, and has read it once.
func follows(t *testing.T, m *mock.Mock) *Live {
	t.Helper()
	l := unread(t, m)
	if err := l.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return l
}

// unread is a Live that has read nothing.
func unread(t *testing.T, m *mock.Mock) *Live {
	t.Helper()
	up := httptest.NewServer(m)
	t.Cleanup(up.Close)
	return New(
		upstream.Jenkins{URL: up.URL + "/jenkins", User: "reader", Password: "secret"},
		&upstream.Bakery{URL: up.URL + "/bakery", Org: "org", Only: []string{"orchard"}},
		Links{Jenkins: "http://jenkins.example", Bakery: "http://bakery.example"},
	)
}

func numbers(l *Live) []int {
	var out []int
	for _, b := range l.Overview().Builds {
		out = append(out, b.Number)
	}
	slices.Sort(out)
	return out
}

func TestATopicIsWhatOnePageKeepsCurrent(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	l.refreshCaches(t.Context())
	for topic, want := range map[string]string{
		"core":                                   "boundary.Snapshot",
		"caches":                                 "boundary.CacheSnapshot",
		"build:group/orchard#1:apple":            "*boundary.BuildPage",
		"test:group/orchard#1:apple:soak_dir":    "*boundary.TestPage",
		"":                                       "<nil>",
		"other":                                  "<nil>",
		"build:group/orchard#x:apple":            "<nil>",
		"build:group/orchard#99:apple":           "<nil>",
		"build:group/orchard#1":                  "<nil>",
		"build:group/orchard#1:none":             "<nil>",
		"test:group/orchard#1:apple:none":        "<nil>",
		"test:group/orchard#1:apple":             "<nil>",
		"test:group/orchard#99:apple:soak_dir":   "<nil>",
		"build:group/orchard#1:apple:soak_dir":   "<nil>",
		"test:group/orchard#1:apple:soak_dir:no": "<nil>",
	} {
		if got := fmt.Sprintf("%T", l.Topic(topic)); got != want {
			t.Errorf("%q is %s, want %s", topic, got, want)
		}
	}
	if caches := l.Topic("caches").(boundary.CacheSnapshot); !caches.Health.Ok || caches.Data == nil {
		t.Errorf("caches %+v", caches)
	}
}

func TestAPageOfAnUnknownRunOrBoardIsUnknown(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	if _, err := l.Build(orchard, 1, "none"); !errors.Is(err, ErrUnknown) {
		t.Errorf("build: %v", err)
	}
	if _, err := l.Tests(orchard, 99, "apple", "soak_dir"); !errors.Is(err, ErrUnknown) {
		t.Errorf("tests: %v", err)
	}
	if _, err := l.Output(t.Context(), orchard, 99, "apple", "soak_dir", "x", 0); !errors.Is(err, ErrUnknown) {
		t.Errorf("output of a run not held: %v", err)
	}
	if _, err := l.Output(t.Context(), orchard, 1, "apple", "none", "x", 0); !errors.Is(err, ErrUnknown) {
		t.Errorf("output of a directory with no test run: %v", err)
	}
}

func TestTheBuildPageOfARunThatGoesOnListsTheTestsStillToCome(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	p, err := l.Build(orchard, 3, "apple")
	if err != nil {
		t.Fatal(err)
	}
	var coming []string
	for _, c := range p.Coming {
		coming = append(coming, c.Label)
	}
	if !slices.Equal(coming, []string{"Unit checks", "Soak runs"}) {
		t.Errorf("coming %q", coming)
	}
}

func TestAFailedTestShowsHowItWentTheLastTimeTheSuiteRan(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	p, err := l.Tests(orchard, 2, "apple", "unit_checks")
	if err != nil {
		t.Fatal(err)
	}
	rows := p.Step.Pytest.Tests
	if got := rows[0].Earlier; rows[0].State != boundary.CellStateFailed || got == nil || *got != (boundary.Earlier{Job: orchard, Number: 1}) {
		t.Errorf("test_a %s, earlier %+v", rows[0].State, got)
	}
	if rows[1].Earlier != nil {
		t.Errorf("a test that did not fail has an earlier: %+v", rows[1].Earlier)
	}
}

func TestATestRunLinksToTheBuildsAndTestsOfTheOtherBoards(t *testing.T) {
	build := func(board string) *boundary.BuildItem {
		return &boundary.BuildItem{Item: boundary.Item{Board: &board}, BuildPart: boundary.BuildPart{Page: board}}
	}
	test := func(board string) *boundary.TestRunItem {
		return &boundary.TestRunItem{Item: boundary.Item{Board: &board}, TestPart: boundary.TestPart{Dir: "unit"}}
	}
	r := &runs.Run{
		Builds: []*boundary.BuildItem{build("apple"), build("pear")}, Tests: []*boundary.TestRunItem{test("apple"), test("pear")},
	}
	want := []boundary.OtherItem{
		{Kind: boundary.KindBuild, Board: new("pear"), At: "pear"}, {Kind: boundary.KindTest, Board: new("pear"), At: "unit"},
	}
	if got := others(r, "apple", "unit"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestTheWholeConsoleOfARunIsItsLogWithNoStep(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	log, err := l.Log(t.Context(), orchard, 1, 0, 0)
	if err != nil || log.Scope != "" || log.Total < 20 {
		t.Errorf("%+v, %v", log, err)
	}
}

func TestALogOrOutputThatCannotBeReadAgainIsAnError(t *testing.T) {
	for _, path := range []string{at + "/1/testReport", at + "/1/logText"} {
		m := mock.New(time.Now())
		l := follows(t, m)
		m.Fail(path, mock.Refuses)
		if _, err := l.Log(t.Context(), orchard, 1, 0, 0); err == nil || err.Error() != "Jenkins answered HTTP 500" {
			t.Errorf("%s: %v", path, err)
		}
		m.Mend(path)
		if _, err := l.Log(t.Context(), orchard, 1, 0, 0); err != nil {
			t.Errorf("%s once mended: %v", path, err)
		}
	}
}

// Whatever a log asks for, nothing is left locked: the next answer comes.
func TestNothingStaysLockedAfterALog(t *testing.T) {
	m := mock.New(time.Now())
	l := follows(t, m)
	m.Fail(at+"/2/logText", mock.Refuses)
	asks := []func() error{
		func() error { _, err := l.Log(t.Context(), orchard, 1, 0, 0); return err },
		func() error { _, err := l.Log(t.Context(), orchard, 1, 8, 1); return err },
		func() error { _, err := l.Log(t.Context(), orchard, 3, 0, 0); return err },
		func() error { _, err := l.Log(t.Context(), orchard, 2, 0, 0); return err },
		func() error { _, err := l.Log(t.Context(), orchard, 99, 0, 0); return err },
		func() error { _, err := l.Output(t.Context(), orchard, 1, "apple", "none", "x", 0); return err },
	}
	for i, ask := range asks {
		answered := make(chan struct{})
		go func() {
			if err := ask(); err != nil {
				t.Log(err)
			}
			l.Topic("core")
			l.Overview()
			close(answered)
		}()
		select {
		case <-answered:
		case <-time.After(2 * time.Second):
			t.Fatalf("after ask %d the pages wait for a lock", i)
		}
	}
}

func TestOnlyTheNewestConsolesReadAgainAreKept(t *testing.T) {
	l := New(upstream.Jenkins{}, nil, Links{})
	var keys []key
	for n := range opened + 1 {
		k := key{orchard, n}
		keys = append(keys, k)
		h := &held{run: nil}
		l.runs[k] = h
		l.keep(k, h, &held{run: nil, console: nil, report: nil, read: upstream.Chunk{Next: int64(n)}})
	}
	if l.runs[keys[0]].read.Next != 0 || l.runs[keys[0]].console != nil {
		t.Errorf("the oldest was kept: %+v", l.runs[keys[0]])
	}
	for _, k := range keys[1:] {
		if l.runs[k].read.Next != int64(k.number) {
			t.Errorf("%v was let go", k)
		}
	}
}

func TestAConsoleReadAgainIsKeptOnlyForTheRunItWasReadFor(t *testing.T) {
	l := New(upstream.Jenkins{}, nil, Links{})
	k := key{orchard, 1}
	current, other := &held{}, &held{read: upstream.Chunk{Next: 1}}
	l.runs[k] = current
	l.keep(k, other, &held{read: upstream.Chunk{Next: 2}})
	if l.runs[k] != current || len(l.open) != 0 {
		t.Errorf("the console of a run that was read again meanwhile took its place: %+v", l.runs[k])
	}
}

func TestARunThatCannotBeReadIsNamedAndTheOthersGoOn(t *testing.T) {
	for _, path := range []string{"/2/api/json", "/2/testReport/api/json", "/2/wfapi/describe", "/2/wfapi/artifacts", "/2/logText/progressiveHtml"} {
		m := mock.New(time.Now())
		m.Fail(at+path, mock.Refuses)
		l := follows(t, m)
		got := l.Overview().Unread
		if want := []boundary.UnreadRun{{Job: orchard, Number: 2, Error: "Jenkins answered HTTP 500"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: unread %+v", path, got)
		}
		if got := numbers(l); !slices.Equal(got, []int{1, 3}) {
			t.Errorf("%s: runs read %v", path, got)
		}
		m.Mend(at + path)
		if err := l.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := l.Overview().Unread; len(got) != 0 {
			t.Errorf("%s: unread once mended %+v", path, got)
		}
		if got := numbers(l); !slices.Equal(got, []int{1, 2, 3}) {
			t.Errorf("%s: runs read once mended %v", path, got)
		}
	}
}

func TestTheRunsAreListedHighestNumberFirstAmongTheUnread(t *testing.T) {
	m := mock.New(time.Now())
	m.Fail(at+"/1/wfapi/artifacts", mock.Refuses)
	m.Fail(at+"/2/wfapi/artifacts", mock.Refuses)
	var numbersUnread []int
	for _, u := range follows(t, m).Overview().Unread {
		numbersUnread = append(numbersUnread, u.Number)
	}
	if !slices.Equal(numbersUnread, []int{2, 1}) {
		t.Errorf("unread %v", numbersUnread)
	}
}

func TestJenkinsStaysWellWhileOneRunCannotBeRead(t *testing.T) {
	m := mock.New(time.Now())
	m.Fail(at+"/2/wfapi/artifacts", mock.Refuses)
	l := unread(t, m)
	go l.Run(t.Context())
	l.First(t.Context())
	if h := l.Overview().Jenkins; !h.Ok || h.Error != nil {
		t.Errorf("health %+v", h)
	}
}

func TestAPassThatCannotListOrAskTheMachinesIsAnError(t *testing.T) {
	for _, path := range []string{"/jenkins/api/json", "/jenkins/computer", "/jenkins/queue"} {
		m := mock.New(time.Now())
		m.Fail(path, mock.Refuses)
		if err := unread(t, m).refresh(t.Context()); err == nil || err.Error() != "Jenkins answered HTTP 500" {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestTheSnapshotOfBakeryIsNotChangedByTheNextReading(t *testing.T) {
	m := mock.New(time.Now())
	l := follows(t, m)
	l.refreshCaches(t.Context())
	before := l.Overview()
	was := *before.Bakery
	m.Fail("/bakery/api/v1/instance", mock.Refuses)
	m.Fail("/bakery/api/v1/orgs/org/projects", mock.Refuses)
	l.refreshCaches(t.Context())
	if *before.Bakery != was || !was.Ok {
		t.Errorf("a snapshot taken before changed: %+v, was %+v", *before.Bakery, was)
	}
	if now := l.Overview().Bakery; now.Ok || now.Error == nil || now.At != was.At {
		t.Errorf("the failure is not shown, or the time of the last reading is lost: %+v", now)
	}
}

func TestTheLoopsEndWhenTheContextDoes(t *testing.T) {
	l := unread(t, mock.New(time.Now()))
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		l.Run(ctx)
		close(ended)
	}()
	l.First(ctx)
	stop()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("the loop goes on")
	}
}
