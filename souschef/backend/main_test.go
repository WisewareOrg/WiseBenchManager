package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/live"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
)

// start runs the whole program against the mock Jenkins and bakery and gives its address.
func start(t *testing.T, upstreams *mock.Mock) string {
	t.Helper()
	up := httptest.NewServer(upstreams)
	t.Cleanup(up.Close)
	pages := t.TempDir()
	if err := os.WriteFile(filepath.Join(pages, "index.html"), []byte("the pages"), 0o600); err != nil {
		t.Fatal(err)
	}
	port, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := port.Addr().String()
	if err := port.Close(); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"JENKINS_URL": up.URL + "/jenkins", "JENKINS_USER": "reader", "JENKINS_PASSWORD": "secret",
		"JENKINS_PUBLIC_URL": "http://jenkins.example", "BAKERY_URL": up.URL + "/bakery", "BAKERY_ORG": "org",
		"BAKERY_PROJECTS": "orchard",
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- serve(ctx, func(name string) string { return env[name] }, listen, pages) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	at := "http://" + listen
	for range 100 {
		if res, err := http.Get(at + "/healthz"); err == nil {
			if err := res.Body.Close(); err != nil {
				t.Error(err)
			}
			return at
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the server never answered")
	return ""
}

func get(t *testing.T, address string) (int, string) {
	t.Helper()
	res, err := http.Get(address) //nolint:gosec // the address is the test's own server
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Error(err)
	}
	return res.StatusCode, string(body)
}

func ask[T any](t *testing.T, address string) T {
	t.Helper()
	status, body := get(t, address)
	var out T
	if err := json.Unmarshal([]byte(body), &out); err != nil || status != http.StatusOK {
		t.Fatalf("%s: %d %s", address, status, body)
	}
	return out
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}

func text(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}

func TestARunShowsUnderTheNamesItsPipelineGave(t *testing.T) {
	at := start(t, mock.New(time.Now()))
	core := ask[live.Snapshot](t, at+"/api/now?t=core")

	var builds, tests, coming []string
	for _, b := range core.Builds {
		builds = append(builds, fmt.Sprintf("%d %s %s on %s: %s, %s", b.Number, text(b.Board), b.Label, text(b.Agent), b.State, b.Verdict))
		same(t, "commit", text(b.Commit)+" "+text(b.Message), mock.Commit+" feat: riper")
	}
	for _, x := range core.Tests {
		tests = append(tests, fmt.Sprintf("%d %s %s: %s, %s", x.Number, x.Dir, x.Label, x.State, x.Verdict))
	}
	for _, c := range core.Coming {
		coming = append(coming, fmt.Sprintf("%s %s: %s", c.Board, c.Label, c.Holder.Text))
	}
	same(t, "builds", builds, []string{
		"3 apple Compile on bigbox: running, Building, 50% of tasks done",
		"2 apple Compile on bigbox: passed, Built, 75% from the cache",
		"1 apple Compile on bigbox: passed, Built, 75% from the cache",
	})
	same(t, "tests", tests, []string{
		"2 unit_checks Unit checks: aborted, Unit checks stopped, 1 of 2 done",
		"1 soak_dir Soak runs: failed, 1 of 2 soak runs failed",
		"1 unit_checks Unit checks: passed, 1 test passed",
	})
	same(t, "coming", coming, []string{
		"apple Unit checks: after the compile", "apple Soak runs: after the unit checks",
		"pear Compile: Waits for a machine labelled big", "pear Unit checks: after the compile", "pear Soak runs: after the unit checks",
	})
	same(t, "queue", core.Queue, []live.Queued{{ID: 1, Job: "group/orchard", Why: "Waiting for big", Since: 1000}})
	same(t, "machine", core.Agents[0].Running, &live.Running{Job: "group/orchard", Number: 3, Display: "group » orchard #3"})
	same(t, "machine", core.Agents[1].State+" "+text(core.Agents[1].Reason), "offline Unplugged")
}

func TestThePagesOfARun(t *testing.T) {
	at := start(t, mock.New(time.Now()))
	run := at + "/api/now?t="

	build := ask[live.BuildPage](t, run+"build:group/orchard%231:apple")
	same(t, "image", build.Build.Image.Name, "apple.img")
	same(t, "uploaded", build.Build.Cache.Push.Uploaded, 2)
	same(t, "warnings", build.Steps[0].BitBake.Warnings, []string{"WARNING: the oven is <hot>"})
	same(t, "link", text(build.Link), "http://jenkins.example/job/group/job/orchard/1/")
	same(t, "others", len(build.Others), 2)

	soak := ask[live.TestPage](t, run+"test:group/orchard%231:apple:soak_dir")
	failed := soak.Step.Pytest.Tests[1]
	same(t, "failure", []string{failed.ID, text(failed.Message), text(failed.Brief.Doc), text(failed.Brief.Call), text(failed.Brief.At)}, []string{
		"checks/soak_dir/test_y.py::TestY::test_dry", "assert 3 == 0", "The barrel stays dry.", "assert wet == 0", "tests/soak_dir/test_y.py:12",
	})
	unit := ask[live.TestPage](t, run+"test:group/orchard%231:apple:unit_checks")
	same(t, "a test only the report has", unit.Step.Pytest.Tests[0].ID, "checks/unit_checks/test_x.py::test_lost")

	tests := at + "/api/tests/group%2Forchard/1/apple/"
	ripe := ask[live.Output](t, tests+"unit_checks?id=checks/unit_checks/test_x.py::test_a[ORC1]")
	same(t, "output", ripe, live.Output{Lines: []string{"it is ripe"}, Total: 1, Failure: []string{}})
	lost := ask[live.Output](t, tests+"unit_checks?id=checks/unit_checks/test_x.py::test_lost")
	same(t, "failure from the report", lost.Failure, []string{"from the tree", "it fell"})
	log := ask[live.Log](t, at+"/api/runs/group%2Forchard/1/log?node=8")
	same(t, "log", []any{log.Scope, log.Total}, []any{"push", 2})

	status, body := get(t, at+"/download/group%2Forchard/1/out/apple.img")
	same(t, "download", []any{status, body}, []any{200, "image"})
	for _, path := range []string{
		"/download/group%2Forchard/1/out/other.img", "/api/tests/group%2Forchard/1/apple/unit_checks?id=none",
		"/api/runs/group%2Forchard/99/log", "/api/nothing",
	} {
		if status, _ := get(t, at+path); status != http.StatusNotFound {
			t.Errorf("%s: %d", path, status)
		}
	}
	_, page := get(t, at+"/builds/group%2Forchard/1/apple")
	same(t, "page", page, "the pages")
}

func TestARunIsComparedWithTheOneBefore(t *testing.T) {
	at := start(t, mock.New(time.Now()))
	type change struct {
		Name string `json:"name"`
		Was  int64  `json:"was_kib"`
		Now  int64  `json:"now_kib"`
	}
	type record struct {
		Status string `json:"status"`
		Image  struct {
			Number  int      `json:"number"`
			Changes []change `json:"changes"`
		} `json:"image"`
	}
	var got record
	for range 100 {
		if got = ask[record](t, at+"/api/builds/group%2Forchard/2/apple/record"); got.Status == "ready" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	same(t, "changes since run", got.Image.Number, 1)
	same(t, "changes", got.Image.Changes, []change{{"kernel-image", 3000, 6000}})

	missing := ask[[]map[string]any](t, at+"/api/caches/missing")
	same(t, "missing", []any{len(missing), missing[0]["recipe"], missing[0]["built"]}, []any{1, "kernel", 2.0})
	space := ask[map[string]any](t, at+"/api/caches/space")
	same(t, "space", space["bytes"], float64(3<<20))
}

func TestAStreamSaysWhenJenkinsStopsAnswering(t *testing.T) {
	upstreams := mock.New(time.Now())
	at := start(t, upstreams)
	ask[live.Snapshot](t, at+"/api/now?t=core")
	res, err := http.Get(at + "/api/live?t=core")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // the test is over
	upstreams.Fail()
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		if strings.Contains(lines.Text(), "Jenkins answered HTTP 503") {
			if !strings.Contains(lines.Text(), `"number":1`) {
				t.Error("the runs are gone")
			}
			return
		}
	}
	t.Error("the stream ended")
}

func TestASettingThatIsMissingStopsTheProgram(t *testing.T) {
	env := map[string]string{"JENKINS_URL": "http://x", "JENKINS_USER": "u", "JENKINS_PASSWORD": "p", "BAKERY_URL": "http://y"}
	err := serve(t.Context(), func(name string) string { return env[name] }, "127.0.0.1:0", "")
	if err == nil || err.Error() != "BAKERY_ORG is not set" {
		t.Error(err)
	}
}
