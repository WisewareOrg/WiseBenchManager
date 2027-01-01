package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

const (
	image = "out/apple.img"
	// listing is longer than the ten minutes after which Souschef lists every run again.
	listing = 11 * time.Minute
)

func logAt(job, run string) string { return runAt(job, run) + "/log" }

func fileAt(job, run, path string) string {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/download/" + url.PathEscape(job) + "/" + url.PathEscape(run) + "/" + strings.Join(parts, "/")
}

// arrived is what a browser gets of an answer; broken says that it broke off.
type arrived struct {
	status int
	header http.Header
	body   string
	broken bool
}

func (h *house) fetch(address string) arrived {
	h.t.Helper()
	res, err := h.browser.Get(h.at + address)
	if err != nil {
		h.t.Fatal(err)
	}
	body, broken := io.ReadAll(res.Body)
	if err := res.Body.Close(); err != nil && broken == nil {
		h.t.Fatal(err)
	}
	return arrived{res.StatusCode, res.Header, string(body), broken != nil}
}

// kept is what Souschef says of the log and the files of a run.
func (h *house) kept(job, run string) string {
	h.t.Helper()
	r := asks[boundary.Run](h, runAt(job, run))
	out := "log " + string(r.Log)
	for _, f := range r.Files {
		state := "kept"
		if f.Deleted {
			state = "deleted"
		}
		out += fmt.Sprintf(", %s %s", f.Path, state)
	}
	if r.FilesGoneEarly {
		out += ", files gone early"
	}
	return out
}

func TestTheWholeLog(t *testing.T) {
	inHouse(t, func(h *house) {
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
		ended, goesOn := h.mock.Run("apple", orchard), h.mock.Run("apple", orchard)
		write(ended)
		ended.End("SUCCESS")
		write(goesOn)
		h.start()
		h.wait()

		for name, run := range map[string]*mock.Run{"1": ended, "2": goesOn} {
			got := h.fetch(logAt("apple", name))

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
	inHouse(t, func(h *house) {
		write := func(run *mock.Run) {
			c := run.Console
			lanes := []int{
				c.Step(c.Stage(c.Branch("apple"), "check (apple)", "rig1"), pytest()...),
				c.Step(c.Stage(c.Branch("pear"), "check (pear)", "rig2"), pytest()...),
			}
			for _, line := range []string{"checks/test_a.py::test_1 ", "PASSED [ 50%]", "checks/test_a.py::test_2[TST034] ", "PASSED [100%]"} {
				for _, lane := range lanes {
					time.Sleep(time.Millisecond)
					c.Line(lane, line)
				}
			}
		}
		ended := h.mock.Run("apple", orchard)
		write(ended)
		ended.End("SUCCESS")
		write(h.mock.Run("apple", orchard))
		h.start()
		h.wait()

		for _, run := range []string{"1", "2"} {
			log := strings.Split(h.fetch(logAt("apple", run)).body, "\n")
			found := map[string]int{}
			for _, part := range asks[boundary.Run](h, runAt("apple", run)).Tests {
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
			inHouse(t, func(h *house) {
				run := h.mock.Run("apple", orchard)
				run.Keep(image, []byte(strings.Repeat("image", 100_000)))
				run.Console.Step(run.Console.Stage(0, "compile", "bigbox"), strings.Repeat("a long line ", 10_000))
				run.End("SUCCESS")
				h.start()
				h.wait()
				h.mock.Fail("/jenkins/job/apple/1/consoleText", c.how)
				h.mock.Fail("/jenkins/job/apple/1/artifact", c.how)

				for what, address := range map[string]string{"log": logAt("apple", "1"), "file": fileAt("apple", "1", image)} {
					got := h.fetch(address)

					same(t, "status of the "+what+", and whether it broke off", []any{got.status, got.broken}, []any{c.status, c.broken})
					if strings.Contains(got.body, "example.com") {
						t.Errorf("the %s tells the address of Jenkins: %s", what, got.body)
					}
				}
				same(t, "what is said of the run", h.kept("apple", "1"), "log kept, "+image+" kept")
			})
		})
	}
}

func TestWhatWasDeletedIsGoneAndWhatNeverWasIsUnknown(t *testing.T) {
	inHouse(t, func(h *house) {
		started := time.Now().Unix()
		older := h.mock.Run("apple", orchard)
		older.Keep(image, []byte("the older image"))
		older.End("SUCCESS")
		h.start()
		h.wait()
		h.mock.DeleteJob("apple")
		newer := h.mock.Run("apple", orchard)
		newer.Keep(image, []byte("the newer image"))
		newer.End("SUCCESS")
		h.wait()
		asked := h.mock.Asked("/jenkins/job/apple/1/consoleText") + h.mock.Asked("/jenkins/job/apple/1/artifact")

		gone := fmt.Sprintf("1~%d", started)
		for address, want := range map[string]int{
			logAt("apple", gone):                                             http.StatusGone,
			fileAt("apple", gone, image):                                     http.StatusGone,
			logAt("apple", "2"):                                              http.StatusNotFound,
			logAt("pear", "1"):                                               http.StatusNotFound,
			logAt("apple", "x"):                                              http.StatusNotFound,
			fileAt("apple", "2", image):                                      http.StatusNotFound,
			fileAt("apple", "1", "out/other.img"):                            http.StatusNotFound,
			"/download/apple/1/" + url.PathEscape("../consoleText"):          http.StatusNotFound,
			"/download/apple/1/" + url.PathEscape("../../1/artifact/"+image): http.StatusNotFound,
		} {
			same(t, "status of "+address, h.status(address), want)
		}
		same(t, "how often Jenkins was asked for them", h.mock.Asked("/jenkins/job/apple/1/consoleText")+h.mock.Asked("/jenkins/job/apple/1/artifact"), asked)
		same(t, "the image of the newer run", h.fetch(fileAt("apple", "1", image)).body, "the newer image")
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
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				run := h.mock.Run("apple", orchard)
				for path, body := range files {
					run.Keep(path, body)
				}
				run.End("SUCCESS")
				h.start()
				h.wait()

				r := asks[boundary.Run](h, runAt("apple", "1"))

				if r.Files == nil || len(r.Files) != len(files) || r.FilesGoneEarly {
					h.t.Fatalf("files %+v, gone early: %t; want the %d that the run kept", r.Files, r.FilesGoneEarly, len(files))
				}
				for _, f := range r.Files {
					want, there := files[f.Path]
					got := h.fetch(fileAt("apple", "1", f.Path))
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

func TestAFileWhoseSizeJenkinsDoesNotGive(t *testing.T) {
	inHouse(t, func(h *house) {
		run := h.mock.Run("apple", orchard)
		run.Keep(image, []byte("image"))
		run.End("SUCCESS")
		h.mock.Fail("/jenkins/job/apple/1/wfapi/artifacts", mock.Lacks)
		h.start()
		h.wait()

		same(t, "files", asks[boundary.Run](h, runAt("apple", "1")).Files, []boundary.File{{Path: image}})
	})
}

func TestWhatIsSaidOfLogsAndFiles(t *testing.T) {
	const archiving = "Archiving artifacts"
	keeps := func(run *mock.Run) { run.Keep(image, []byte("image")) }
	nothing := func(*house, *mock.Run) {}
	for name, c := range map[string]struct {
		runs func(run *mock.Run)
		// before and after are what happens before Souschef starts, and once it has taken the run in.
		before, after func(h *house, run *mock.Run)
		want          string
		// old says that the job has 100 newer runs, so that only the list of all runs holds this one.
		old bool
	}{
		"everything is still there":       {keeps, nothing, nothing, "log kept, " + image + " kept", false},
		"the files were deleted":          {keeps, nothing, func(_ *house, run *mock.Run) { run.DropFiles() }, "log kept, " + image + " deleted", true},
		"the run was deleted whole":       {keeps, nothing, func(_ *house, run *mock.Run) { run.Delete() }, "log deleted, " + image + " deleted", true},
		"the run never kept a file":       {func(*mock.Run) {}, nothing, nothing, "log kept", false},
		"a run without files was deleted": {func(*mock.Run) {}, nothing, func(_ *house, run *mock.Run) { run.Delete() }, "log deleted", true},
		"the files were deleted before Souschef came": {func(run *mock.Run) {
			keeps(run)
			run.Console.Archive(run.Console.Stage(0, "compile", "bigbox"), archiving, "Recording fingerprints")
		}, func(_ *house, run *mock.Run) { run.DropFiles() }, nothing, "log kept, files gone early", false},
		"the archiving found nothing": {func(run *mock.Run) {
			run.Console.Archive(run.Console.Stage(0, "compile", "bigbox"), archiving,
				`No artifacts found that match the file pattern "*.img". Configuration error?`)
		}, nothing, nothing, "log kept", false},
		"the archiving found nothing and failed": {func(run *mock.Run) {
			c := run.Console
			c.Fail(c.Archive(c.Stage(0, "compile", "bigbox"), archiving), 1)
		}, nothing, nothing, "log kept", false},
		"the archiving was stopped": {func(run *mock.Run) {
			c := run.Console
			c.Abort(c.Archive(c.Stage(0, "compile", "bigbox"), archiving))
		}, nothing, nothing, "log kept", false},
		"the archiving was left out": {func(run *mock.Run) {
			run.Console.Archive(run.Console.Stage(0, "compile", "bigbox"), "Skipped archiving because build is not successful")
		}, nothing, nothing, "log kept", false},
		"Jenkins is off": {keeps, nothing, func(h *house, run *mock.Run) {
			h.mock.Fail("/jenkins", mock.Refuses)
			run.DropFiles()
		}, "log kept, " + image + " kept", false},
		"a list missed the job": {keeps, nothing, func(h *house, _ *mock.Run) { h.mock.Hide("apple") }, "log deleted, " + image + " deleted", false},
		"a list missed the job once and has it again": {keeps, nothing, func(h *house, _ *mock.Run) {
			h.mock.Hide("apple")
			time.Sleep(listing)
			synctest.Wait()
			h.mock.Show("apple")
		}, "log kept, " + image + " kept", false},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(h *house) {
				run := h.mock.Run("apple", orchard)
				c.runs(run)
				run.End("SUCCESS")
				for n := 0; c.old && n < 100; n++ {
					time.Sleep(time.Minute)
					h.mock.Run("apple", orchard).End("SUCCESS")
				}
				c.before(h, run)
				h.start()
				h.wait()

				c.after(h, run)
				time.Sleep(listing)
				h.wait()

				same(t, "log and files", h.kept("apple", "1"), c.want)
			})
		})
	}
}

// Without the storage Souschef cannot tell a deleted file from one that never was.
func TestLogsAndFilesWhileTheStorageIsGone(t *testing.T) {
	inHouse(t, func(h *house) {
		run := h.mock.Run("apple", orchard)
		run.Keep(image, []byte("image"))
		run.End("SUCCESS")
		h.start()
		h.wait()

		back := test.Gone(t, h.database)
		for _, address := range []string{logAt("apple", "1"), fileAt("apple", "1", image)} {
			same(t, "status of "+address+" while the storage is gone", h.status(address), http.StatusServiceUnavailable)
		}
		back()
		h.wait()

		same(t, "the log once the storage is back", h.fetch(logAt("apple", "1")).body, run.Console.Plain())
		same(t, "the file once the storage is back", h.fetch(fileAt("apple", "1", image)).body, "image")
	})
}

// Only the list of all runs, every ten minutes, can tell that so old a run without files was deleted. When the storage
// is gone just then, nobody waits ten minutes more.
func TestWhatIsDeletedWhileTheStorageIsGoneIsMarkedOnceItIsBack(t *testing.T) {
	inHouse(t, func(h *house) {
		old := h.mock.Run("apple", orchard)
		old.End("SUCCESS")
		for range 100 {
			time.Sleep(time.Minute)
			h.mock.Run("apple", orchard).End("SUCCESS")
		}
		h.start()
		h.wait()
		same(t, "log and files before", h.kept("apple", "1"), "log kept")

		back := test.Gone(t, h.database)
		old.Delete()
		time.Sleep(listing)
		back()
		h.wait()

		same(t, "log and files once the storage is back", h.kept("apple", "1"), "log deleted")
	})
}
