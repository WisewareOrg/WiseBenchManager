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
	return New(upstream.Jenkins{URL: up.URL + "/jenkins", User: "reader", Password: "secret"})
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
	for topic, want := range map[string]string{
		"core":                                   "boundary.Snapshot",
		"status":                                 "boundary.Status",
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
}

func TestAPageOfAnUnknownRunOrBoardIsUnknown(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	if _, err := l.Build(orchard, 1, "none"); !errors.Is(err, ErrUnknown) {
		t.Errorf("build: %v", err)
	}
	if _, err := l.Tests(orchard, 99, "apple", "soak_dir"); !errors.Is(err, ErrUnknown) {
		t.Errorf("tests: %v", err)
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
