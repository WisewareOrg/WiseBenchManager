package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/web"
)

const (
	orchard = mock.Orchard
	image   = mock.Image
)

// site is the routes over a Live that reads a mock Jenkins, and a browser that asks them. It runs on the mock clock, and only
// its database is reached over a real socket.
type site struct {
	t        *testing.T
	mock     *mock.Mock
	database string
	over     http.RoundTripper
	browser  *http.Client
}

// onMockClock runs a test with a Jenkins that holds nothing and a site that is not started yet.
func onMockClock(t *testing.T, tell func(s *site)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		m := mock.Empty()
		tell(&site{t: t, mock: m, database: test.Database(t), over: httptest.NewTestServer(t, m).Client().Transport})
	})
}

// start answers the browser until the test ends, and gives Jenkins the time to be read.
func (s *site) start() {
	s.t.Helper()
	jenkins := upstream.Jenkins{URL: "http://upstream.example.com/jenkins", User: "reader", Password: "secret", Transport: s.over}
	past, err := store.Open(s.t.Context(), s.database)
	if err != nil {
		s.t.Fatal(err)
	}
	all := live.New(jenkins, nil, past)
	ctx, stop := context.WithCancel(context.Background())
	var loops sync.WaitGroup
	loops.Go(func() { all.Run(ctx) })
	s.t.Cleanup(func() {
		stop()
		loops.Wait()
		past.Close()
	})
	s.browser = httptest.NewTestServer(s.t, web.Server{Live: all, Jenkins: jenkins, Past: past}.Handler()).Client()
	s.wait()
}

// wait lets the stated 10 s pass, and then all that they set going.
func (s *site) wait() {
	time.Sleep(10 * time.Second)
	synctest.Wait()
}

// arrived is what a browser gets of an answer; broken says that it broke off.
type arrived struct {
	status int
	header http.Header
	body   string
	broken bool
}

func (s *site) get(address string) arrived {
	s.t.Helper()
	res, err := s.browser.Get("http://souschef.example.com" + address)
	if err != nil {
		s.t.Fatal(err)
	}
	body, broken := io.ReadAll(res.Body)
	if err := res.Body.Close(); err != nil && broken == nil {
		s.t.Fatal(err)
	}
	return arrived{res.StatusCode, res.Header, string(body), broken != nil}
}

// run is what the site says of a run of the job apple.
func (s *site) run(name string) boundary.Run {
	s.t.Helper()
	got := s.get("/api/runs/apple/" + name)
	var out boundary.Run
	if err := json.Unmarshal([]byte(got.body), &out); err != nil || got.status != http.StatusOK {
		s.t.Fatalf("run %s: %d %s", name, got.status, got.body)
	}
	return out
}

// fileAt is where a file of the first run of the job apple is.
func fileAt(path string) string { return (&url.URL{Path: "/download/apple/1/" + path}).EscapedPath() }

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}

func TestTheWholeLog(t *testing.T) {
	onMockClock(t, func(s *site) {
		write := func(run *mock.Run) {
			c := run.Console
			apple, pear := c.Branch("apple"), c.Branch("pear")
			first := c.Step(c.Stage(apple, "compile (apple)", "bigbox"), "+ just build", "<b>not markup</b> & no \"entity\"", "<script>alert(1)</script>")
			second := c.Step(c.Stage(pear, "compile (pear)", "bigbox"), "+ just build")
			for n := range 20 {
				c.Line(first, fmt.Sprintf("apple %d", n))
				c.Line(second, fmt.Sprintf("pear %d", n))
			}
		}
		ended, goesOn := s.mock.Run("apple", orchard), s.mock.Run("apple", orchard)
		write(ended)
		ended.End("SUCCESS")
		write(goesOn)
		s.start()

		for name, run := range map[string]*mock.Run{"1": ended, "2": goesOn} {
			got := s.get("/api/runs/apple/" + name + "/log")

			same(t, "status of the log of run "+name, []any{got.status, got.broken}, []any{http.StatusOK, false})
			same(t, "lines of the log of run "+name, strings.Split(got.body, "\n"), strings.Split(run.Console.Plain(), "\n"))
			if kind := got.header.Get("Content-Type"); !strings.HasPrefix(kind, "text/plain") {
				t.Errorf("the log of run %s is sent as %q, want text/plain", name, kind)
			}
			same(t, "what the browser is told about guessing", got.header.Get("X-Content-Type-Options"), "nosniff")
		}
	})
}

// The pages lead to a test in the log by the words of its first line: the time it started, and its id.
func TestTheLogHasEachTestWhereItStarted(t *testing.T) {
	onMockClock(t, func(s *site) {
		write := func(run *mock.Run) {
			c := run.Console
			lanes := []int{
				c.Step(c.Stage(c.Branch("apple"), "check (apple)", "rig1"), mock.Pytest()...),
				c.Step(c.Stage(c.Branch("pear"), "check (pear)", "rig2"), mock.Pytest()...),
			}
			for _, line := range []string{"checks/test_a.py::test_1 ", "PASSED [ 50%]", "checks/test_a.py::test_2[TST034] ", "PASSED [100%]"} {
				for _, lane := range lanes {
					time.Sleep(time.Millisecond)
					c.Line(lane, line)
				}
			}
		}
		ended := s.mock.Run("apple", orchard)
		write(ended)
		ended.End("SUCCESS")
		write(s.mock.Run("apple", orchard))
		s.start()

		for _, run := range []string{"1", "2"} {
			log := strings.Split(s.get("/api/runs/apple/"+run+"/log").body, "\n")
			found := map[string]int{}
			for _, part := range s.run(run).Tests {
				for _, x := range part.Results {
					first := fmt.Sprintf("[%s] %s ", time.UnixMilli(int64(x.StartedAt)).UTC().Format("2006-01-02T15:04:05.000Z"), x.Test)
					for _, line := range log {
						if line == first {
							found[part.Key+" "+x.Name]++
						}
					}
				}
			}

			same(t, "lines that the tests of run "+run+" start with", found, map[string]int{
				"apple.check test_1": 1, "apple.check test_2[TST034]": 1, "pear.check test_1": 1, "pear.check test_2[TST034]": 1,
			})
		}
	})
}

func TestWhatCannotBeHadIsAnError(t *testing.T) {
	for name, c := range map[string]struct {
		how    mock.How
		status int
		broken bool
	}{
		"Jenkins refuses it":                       {mock.Refuses, http.StatusBadGateway, false},
		"Jenkins hangs":                            {mock.Hangs, http.StatusBadGateway, false},
		"Jenkins has it no longer":                 {mock.Lacks, http.StatusGone, false},
		"Jenkins stops sending part of the way on": {mock.BreaksOff, http.StatusOK, true},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(s *site) {
				run := s.mock.Run("apple", orchard)
				run.Keep(image, []byte(strings.Repeat("image", 100_000)))
				run.Console.Step(run.Console.Stage(0, "compile", "bigbox"), strings.Repeat("a long line ", 10_000))
				run.End("SUCCESS")
				s.start()
				s.mock.Fail("/jenkins/job/apple/1/consoleText", c.how)
				s.mock.Fail("/jenkins/job/apple/1/artifact", c.how)

				for what, address := range map[string]string{"log": "/api/runs/apple/1/log", "file": fileAt(image)} {
					got := s.get(address)

					same(t, "status of the "+what+", and whether it broke off", []any{got.status, got.broken}, []any{c.status, c.broken})
					if strings.Contains(got.body, "example.com") {
						t.Errorf("the %s tells the address of Jenkins: %s", what, got.body)
					}
				}
				same(t, "what is said of the run", test.Kept(s.run("1")), "log kept, "+image+" kept")
			})
		})
	}
}

func TestWhatWasDeletedIsGoneAndWhatNeverWasIsUnknown(t *testing.T) {
	onMockClock(t, func(s *site) {
		started := time.Now().Unix()
		older := s.mock.Run("apple", orchard)
		older.Keep(image, []byte("the older image"))
		older.End("SUCCESS")
		s.start()
		s.mock.DeleteJob("apple")
		newer := s.mock.Run("apple", orchard)
		newer.Keep(image, []byte("the newer image"))
		newer.End("SUCCESS")
		s.wait()
		asked := s.mock.Asked("/jenkins/job/apple/1/consoleText") + s.mock.Asked("/jenkins/job/apple/1/artifact")

		gone := fmt.Sprintf("1~%d", started)
		for address, want := range map[string]int{
			"/api/runs/apple/" + gone + "/log":                               http.StatusGone,
			"/download/apple/" + gone + "/" + image:                          http.StatusGone,
			"/api/runs/apple/2/log":                                          http.StatusNotFound,
			"/api/runs/pear/1/log":                                           http.StatusNotFound,
			"/api/runs/apple/x/log":                                          http.StatusNotFound,
			"/download/apple/2/" + image:                                     http.StatusNotFound,
			fileAt("out/other.img"):                                          http.StatusNotFound,
			"/download/apple/1/" + url.PathEscape("../consoleText"):          http.StatusNotFound,
			"/download/apple/1/" + url.PathEscape("../../1/artifact/"+image): http.StatusNotFound,
		} {
			same(t, "status of "+address, s.get(address).status, want)
		}
		same(t, "how often Jenkins was asked for them", s.mock.Asked("/jenkins/job/apple/1/consoleText")+s.mock.Asked("/jenkins/job/apple/1/artifact"), asked)
		same(t, "the image of the newer run", s.get(fileAt(image)).body, "the newer image")
	})
}

func TestEveryKeptFileArrivesAsItWas(t *testing.T) {
	every := make([]byte, 0, 256*500)
	for n := range 256 * 500 {
		every = append(every, byte(n))
	}
	for name, files := range map[string]map[string][]byte{
		"no file":  {},
		"one file": {"notes.txt": []byte("ripe")},
		"several files": {
			image: every, "out/deep/er/empty.log": {}, "a folder/50% of #1?.txt": []byte("half"), "a folder/<b>é</b>.html": []byte("<script>"),
			"drawing.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		},
	} {
		t.Run(name, func(t *testing.T) {
			onMockClock(t, func(s *site) {
				run := s.mock.Run("apple", orchard)
				for path, body := range files {
					run.Keep(path, body)
				}
				run.End("SUCCESS")
				s.start()

				r := s.run("1")

				if r.Files == nil || len(r.Files) != len(files) || r.FilesGoneEarly {
					s.t.Fatalf("files %+v, gone early: %t; want the %d that the run kept", r.Files, r.FilesGoneEarly, len(files))
				}
				for _, f := range r.Files {
					want, there := files[f.Path]
					got := s.get(fileAt(f.Path))
					same(t, f.Path+": kept, its size, and the status", []any{there, *f.Size, got.status}, []any{true, int64(len(want)), http.StatusOK})
					if got.broken || got.body != string(want) {
						t.Errorf("%s arrives with %d bytes, want the %d it had", f.Path, len(got.body), len(want))
					}
					if how := got.header.Get("Content-Disposition"); !strings.HasPrefix(how, "attachment") {
						t.Errorf("%s is sent as %q, want an attachment", f.Path, how)
					}
				}
			})
		})
	}
}

// Without the storage Souschef cannot tell a deleted file from one that never was.
func TestLogsAndFilesWhileTheStorageIsGone(t *testing.T) {
	onMockClock(t, func(s *site) {
		run := s.mock.Run("apple", orchard)
		run.Keep(image, []byte("image"))
		run.End("SUCCESS")
		s.start()

		back := test.Gone(t, s.database)
		for _, address := range []string{"/api/runs/apple/1/log", fileAt(image)} {
			same(t, "status of "+address+" while the storage is gone", s.get(address).status, http.StatusServiceUnavailable)
		}
		back()
		s.wait()

		same(t, "the log once the storage is back", s.get("/api/runs/apple/1/log").body, run.Console.Plain())
		same(t, "the file once the storage is back", s.get(fileAt(image)).body, "image")
	})
}

func TestOnlyATestRunThatGoesOnHasItsOutput(t *testing.T) {
	onMockClock(t, func(s *site) {
		s.mock.Whole("apple", orchard)
		pear := s.mock.Bakes("pear", orchard)
		check, _ := pear.TestsOn("rig1")
		goesOn := "/api/runs/pear/1/tests/pear.check/output"
		s.start()

		same(t, "status of a test run that goes on", s.get(goesOn).status, http.StatusOK)
		for what, address := range map[string]string{
			"a test run of the past":             "/api/runs/apple/1/tests/apple.check/output",
			"a test run that has not started":    "/api/runs/pear/1/tests/apple.check/output",
			"a build":                            "/api/runs/pear/1/tests/apple.compile/output",
			"a part nobody knows":                "/api/runs/pear/1/tests/nobody/output",
			"a run nobody knows":                 "/api/runs/pear/9/tests/pear.check/output",
			"a run that no number can stand for": "/api/runs/pear/x/tests/pear.check/output",
		} {
			same(t, "status of "+what, s.get(address).status, http.StatusNotFound)
		}

		pear.Console.End(check)
		s.wait()
		same(t, "status of a test run that has ended in a run that goes on", s.get(goesOn).status, http.StatusNotFound)
	})
}

func TestWhatNobodyKnowsIsNotFound(t *testing.T) {
	const nobody, known = "/api/projects/nobody/machines/-/", "/api/projects/https:%2F%2Fgit.example%2Fgroup%2Forchard.git/machines/"
	onMockClock(t, func(s *site) {
		s.mock.Ended("apple", orchard, "SUCCESS")
		s.start()
		same(t, "status of the project that there is", s.get(known+"apple/builds/0").status, http.StatusOK)

		for what, address := range map[string]string{
			"a run of a job that has fewer":         "/api/runs/apple/99",
			"a run that was never replaced":         "/api/runs/apple/1~5",
			"a project nobody knows":                nobody + "builds/0",
			"a project no database can name":        "/api/projects/%00/machines/-/builds/0",
			"a kind of machine nobody knows":        known + "nobody/builds/0",
			"a place in the list that is none":      known + "apple/builds/9999999999999.x.apple",
			"the test runs of no project":           nobody + "tests/0",
			"the insights of no project":            nobody + "insights",
			"the images of no project":              nobody + "images/0",
			"the sizes of an unknown image":         known + "apple/images/of/nobody",
			"a product for no kind of machine":      known + "nobody/products/orchard-image",
			"a test on no kind of machine":          known + "nobody/tests/of/a.py::test_a",
			"what no project made again":            nobody + "rebuilt",
			"what was made again for no kind":       known + "nobody/rebuilt",
			"the latest results of no project":      nobody + "latest",
			"the latest results on no machine":      known + "nobody/latest",
			"something that is not in the contract": "/api/nothing",
		} {
			same(t, "status of "+what, s.get(address).status, http.StatusNotFound)
		}
	})
}

func TestWhatNoScreenKeepsCurrentIsNothing(t *testing.T) {
	onMockClock(t, func(s *site) {
		s.start()
		topics := []string{"", "other", "run:", "run:apple", "run:apple/9", "run:apple/x"}
		res, err := s.browser.Get("http://souschef.example.com/api/live?" + url.Values{"t": topics}.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close() //nolint:errcheck // the test is over

		got := map[string]string{}
		for lines := bufio.NewScanner(res.Body); len(got) < len(topics) && lines.Scan(); {
			var message struct {
				Topic   string
				Payload json.RawMessage
			}
			if text, sent := strings.CutPrefix(lines.Text(), "data: "); sent && json.Unmarshal([]byte(text), &message) == nil && message.Topic != "beat" {
				got[message.Topic] = string(message.Payload)
			}
		}

		want := map[string]string{}
		for _, topic := range topics {
			want[topic] = "null"
		}
		same(t, "what the stream says of them", got, want)
	})
}
