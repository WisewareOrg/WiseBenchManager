package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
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
	listen := freePort(t)
	env := map[string]string{
		"JENKINS_URL": up.URL + "/jenkins", "JENKINS_USER": "reader", "JENKINS_PASSWORD": "secret",
		"BAKERY_URL": up.URL + "/bakery", "BAKERY_ORG": "org",
		"BAKERY_PROJECTS": "orchard", "SOUSCHEF_DEV_LOGIN": "1", "DB_URL": test.Database(t),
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
	waitUntilItAnswers(t, at)
	signIn(t, at)
	return at
}

// freePort is an address of this machine that nothing listens on.
func freePort(t *testing.T) string {
	t.Helper()
	port, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := port.Close(); err != nil {
		t.Fatal(err)
	}
	return port.Addr().String()
}

func waitUntilItAnswers(t *testing.T, at string) {
	t.Helper()
	for range 500 {
		if res, err := http.Get(at + "/healthz"); err == nil {
			if err := res.Body.Close(); err != nil {
				t.Error(err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the server never answered")
}

// signIn makes the default client a browser that has signed in.
func signIn(t *testing.T, at string) {
	t.Helper()
	if status, body := get(t, at+"/api/projects"); status != http.StatusUnauthorized {
		t.Fatalf("before the sign-in: %d %s", status, body)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	http.DefaultClient.Jar = jar
	t.Cleanup(func() { http.DefaultClient.Jar = nil })
	res, err := http.PostForm(at+"/auth/no-password", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Error(err)
	}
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

func TestWhatIsAtNoAddress(t *testing.T) {
	at := start(t, mock.New(time.Now()))
	const ended = "/api/runs/group%2Forchard/1"
	for range 500 { // until the run has been taken in
		if status, body := get(t, at+ended); status == http.StatusOK && strings.Contains(body, "out/apple.img") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	status, body := get(t, at+"/download/group%2Forchard/1/out/apple.img")
	same(t, "download", []any{status, body}, []any{200, "image"})
	for _, path := range []string{
		"/download/group%2Forchard/1/out/other.img", "/api/runs/group%2Forchard/99", "/api/runs/group%2Forchard/1~5", "/api/nothing",
	} {
		status, _ := get(t, at+path)
		same(t, "status of "+path, status, http.StatusNotFound)
	}
	_, page := get(t, at+"/builds/group%2Forchard/apple")
	same(t, "page", page, "the pages")
}

func TestTheCachesAreTold(t *testing.T) {
	at := start(t, mock.New(time.Now()))
	var missing []boundary.Missing
	for range 100 {
		if missing = ask[[]boundary.Missing](t, at+"/api/caches/missing"); missing != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(missing) != 1 {
		t.Fatalf("missing %+v, want one piece of software", missing)
	}
	same(t, "missing", []any{missing[0].Recipe, missing[0].Built}, []any{"kernel", 2})
	space := ask[boundary.Space](t, at+"/api/caches/space")
	same(t, "space", space.Bytes, int64(3<<20))
}

func TestAStreamSaysWhenJenkinsStopsAnswering(t *testing.T) {
	upstreams := mock.New(time.Now())
	at := start(t, upstreams)
	const goesOn = "/api/runs/group%2Forchard/3"
	ask[boundary.Run](t, at+goesOn)
	res, err := http.Get(at + "/api/live?t=status")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // the test is over
	upstreams.Fail("/jenkins", mock.Refuses)
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		if strings.Contains(lines.Text(), "Jenkins answered HTTP 500") {
			same(t, "state of the run that went on", ask[boundary.Run](t, at+goesOn).State, boundary.PartStateRunning)
			return
		}
	}
	t.Error("the stream ended")
}

func TestASettingThatIsMissingStopsTheProgram(t *testing.T) {
	onlyRead, err := url.Parse(test.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	options := onlyRead.Query()
	options.Set("default_transaction_read_only", "on")
	onlyRead.RawQuery = options.Encode()
	for name, c := range map[string]struct{ setting, value, says string }{
		"bakery without its organisation":  {"BAKERY_ORG", "", "BAKERY_ORG is not set"},
		"no way to sign in":                {"SOUSCHEF_DEV_LOGIN", "", "there is no way to sign in"},
		"no database":                      {"DB_URL", "", "DB_URL is not set"},
		"an address that is none":          {"DB_URL", "postgres://souschef:hunter2@db:port/souschef", "the address of the database cannot be used"},
		"a database that does not answer":  {"DB_URL", "postgres://souschef:hunter2@127.0.0.1:1/souschef", "connection refused"},
		"a database that can only be read": {"DB_URL", onlyRead.String(), "read-only transaction"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{
				"JENKINS_URL": "http://x", "JENKINS_USER": "u", "JENKINS_PASSWORD": "p", "BAKERY_URL": "http://y", "BAKERY_ORG": "org",
				"SOUSCHEF_DEV_LOGIN": "1", "DB_URL": "postgres://127.0.0.1:1/souschef",
			}
			env[c.setting] = c.value
			// A program that starts all the same ends by itself, and then without an error.
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()

			err := serve(ctx, func(name string) string { return env[name] }, "127.0.0.1:0", "")

			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("the program ends with %v, want it to say %q", err, c.says)
			}
			if strings.Contains(fmt.Sprint(err), "hunter2") {
				t.Errorf("the password of the database is told: %v", err)
			}
		})
	}
}

func TestTheProgramEndsWithItsStatus(t *testing.T) {
	up := httptest.NewServer(mock.New(time.Now()))
	t.Cleanup(up.Close)
	for name, c := range map[string]struct {
		args []string
		env  map[string]string
		want int
	}{
		"an option it does not know": {args: []string{"-bogus"}, want: 2},
		"a setting that is missing":  {args: nil, env: map[string]string{"JENKINS_URL": ""}, want: 1},
	} {
		for k, v := range c.env {
			t.Setenv(k, v)
		}
		if got := run(c.args); got != c.want {
			t.Errorf("%s: status %d", name, got)
		}
	}
}

func TestTheProgramServesUntilItIsTold(t *testing.T) {
	up := httptest.NewServer(mock.New(time.Now()))
	t.Cleanup(up.Close)
	for k, v := range map[string]string{
		"JENKINS_URL": up.URL + "/jenkins", "JENKINS_USER": "reader", "JENKINS_PASSWORD": "secret", "BAKERY_URL": "", "BAKERY_ORG": "",
		"SOUSCHEF_DEV_LOGIN": "1", "DB_URL": test.Database(t),
	} {
		t.Setenv(k, v)
	}
	listen := freePort(t)
	status := make(chan int)
	go func() { status <- run([]string{"-listen", listen, "-pages", t.TempDir()}) }()
	waitUntilItAnswers(t, "http://"+listen)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-status:
		if got != 0 {
			t.Errorf("status %d", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the program goes on")
	}
}

func TestAnAddressThatIsTakenStopsTheProgram(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close() //nolint:errcheck // the test is over
	env := map[string]string{"JENKINS_URL": "http://x", "JENKINS_USER": "u", "JENKINS_PASSWORD": "p", "SOUSCHEF_DEV_LOGIN": "1", "DB_URL": test.Database(t)}
	err = serve(t.Context(), func(name string) string { return env[name] }, taken.Addr().String(), "")
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Error(err)
	}
}

func TestMainEndsWithTheStatusOfRun(t *testing.T) {
	was, args := exit, os.Args
	t.Cleanup(func() { exit, os.Args = was, args })
	got := -1
	exit, os.Args = func(status int) { got = status }, []string{"souschef", "-bogus"}
	main()
	if got != 2 {
		t.Errorf("status %d", got)
	}
}
