package live

import (
	"context"
	"fmt"
	"maps"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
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

// read lists the runs that l has read: those that go on, and those that have ended with a build.
func read(l *Live) []string {
	var out []string
	for n := range 4 {
		if l.OnNow(orchard, strconv.Itoa(n)) != nil {
			out = append(out, fmt.Sprintf("%d goes on", n))
		}
	}
	ended, _ := l.Finished()
	for _, b := range ended {
		out = append(out, fmt.Sprintf("%d %s", b.Number, b.Part))
	}
	return out
}

func TestOnlyWhatAPageKeepsCurrentIsATopic(t *testing.T) {
	l := follows(t, mock.New(time.Now()))
	for topic, want := range map[string]string{"status": "boundary.Status", "": "<nil>", "other": "<nil>"} {
		if got := fmt.Sprintf("%T", l.Topic(topic)); got != want {
			t.Errorf("%q is %s, want %s", topic, got, want)
		}
	}
}

func TestARunThatCannotBeReadLeavesTheOthersAsTheyAre(t *testing.T) {
	for _, path := range []string{
		"/2/api/json", "/2/testReport/api/json", "/2/wfapi/describe", "/2/execution", "/2/wfapi/artifacts", "/2/logText/progressiveHtml",
	} {
		t.Run(path, func(t *testing.T) {
			m := mock.New(time.Now())
			m.Fail(at+path, mock.Refuses)
			l := follows(t, m)
			unread := read(l)

			m.Mend(at + path)
			if err := l.refresh(t.Context()); err != nil {
				t.Fatal(err)
			}

			if want := []string{"3 goes on", "1 apple.compile"}; !slices.Equal(unread, want) {
				t.Errorf("read while run 2 fails: %q, want %q", unread, want)
			}
			if got, want := read(l), []string{"3 goes on", "2 apple.compile", "1 apple.compile"}; !slices.Equal(got, want) {
				t.Errorf("read once mended: %q, want %q", got, want)
			}
		})
	}
}

func TestEachBuildHasItsOwnArchive(t *testing.T) {
	m := mock.Empty()
	r := m.Run("orchard", "")
	apple := r.Console.Branch("apple")
	for _, stage := range []string{"image (apple)", "debug image (apple)", "bare image (apple)"} {
		r.Console.Step(r.Console.Stage(apple, stage, "bigbox"), mock.Bitbake(true)...)
	}
	r.Console.Step(r.Console.Stage(apple, "check (apple)", "rig"), slices.Concat([]string{"+ pytest checks", "===== test session starts ====="},
		mock.Bitbake(true), []string{"===== 1 passed in 1.00s ====="})...)
	r.Keep("records/apple.tar.gz", nil)
	r.Keep("records/apple~2.tar.gz", nil)
	r.End("SUCCESS")

	ended, _ := follows(t, m).Finished()

	got := map[string]string{}
	for _, b := range ended {
		got[b.Part] = b.Archive
	}
	want := map[string]string{
		"apple.image": "records/apple.tar.gz", "apple.debug_image": "records/apple~2.tar.gz", "apple.bare_image": "", "apple.check.build": "",
	}
	if !maps.Equal(got, want) {
		t.Errorf("archives %q, want %q", got, want)
	}
}

func TestAPassThatCannotListTheRunsIsAnError(t *testing.T) {
	m := mock.New(time.Now())
	m.Fail("/jenkins/api/json", mock.Refuses)
	if err := unread(t, m).refresh(t.Context()); err == nil || err.Error() != "Jenkins answered HTTP 500" {
		t.Errorf("the pass gives %v", err)
	}
}

func TestJenkinsStaysWellWhileOneRunCannotBeRead(t *testing.T) {
	m := mock.New(time.Now())
	m.Fail(at+"/2/wfapi/artifacts", mock.Refuses)
	l := unread(t, m)
	go l.Run(t.Context())
	l.First(t.Context())
	if status, ok := l.Topic("status").(boundary.Status); !ok || !status.Jenkins.Ok || status.Jenkins.Error != nil {
		t.Errorf("status %+v", status)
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
