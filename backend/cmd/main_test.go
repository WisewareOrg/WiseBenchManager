package main

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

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

var same = test.Same

func TestASettingThatCannotWorkStopsTheProgram(t *testing.T) {
	taken := httptest.NewServer(nil)
	defer taken.Close()
	// Where another program listens there already, it is taken as well.
	if held, err := net.Listen("tcp", "127.0.0.1:18090"); err == nil {
		defer held.Close() //nolint:errcheck // nobody came
	}
	onlyRead, err := url.Parse(test.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	database := test.Database(t) // it gets its tables, which the one that can only be read must lack
	options := onlyRead.Query()
	options.Set("default_transaction_read_only", "on")
	onlyRead.RawQuery = options.Encode()
	for name, c := range map[string]struct{ setting, value, says string }{
		"bakery without its organisation":  {"BAKERY_ORG", "", "BAKERY_ORG is not set"},
		"no way to sign in":                {"SOUSCHEF_DEV_LOGIN", "", "there is no way to sign in"},
		"a way to Jenkins that is none":    {"JENKINS_PUBLIC_URL", "ci.example/jenkins", "JENKINS_PUBLIC_URL has to begin with http:// or https://"},
		"a way to bakery that is a script": {"BAKERY_PUBLIC_URL", "javascript:alert(1)", "BAKERY_PUBLIC_URL has to begin with http:// or https://"},
		"a Jenkins that no page can reach": {"JENKINS_URL", "ftp://x", "JENKINS_URL has to begin with http:// or https://"},
		"no Jenkins":                       {"JENKINS_URL", "", "JENKINS_URL is not set"},
		"no user for Jenkins":              {"JENKINS_USER", "", "JENKINS_USER is not set"},
		"no password for Jenkins":          {"JENKINS_PASSWORD", "", "JENKINS_PASSWORD is not set"},
		"no database":                      {"DB_URL", "", "DB_URL is not set"},
		"an address that is none":          {"DB_URL", "postgres://souschef:hunter2@db:port/souschef", "the address of the database cannot be used"},
		"a database that does not answer":  {"DB_URL", "postgres://souschef:hunter2@127.0.0.1:1/souschef", "connection refused"},
		"a database that can only be read": {"DB_URL", onlyRead.String(), "read-only transaction"},
		"no address to listen at":          {"SOUSCHEF_LISTEN", "", "listen tcp 127.0.0.1:18090: bind: address already in use"},
		"an address that is taken":         {"SOUSCHEF_LISTEN", taken.Listener.Addr().String(), "address already in use"},
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{
				"JENKINS_URL": "http://x", "JENKINS_USER": "u", "JENKINS_PASSWORD": "p", "BAKERY_URL": "http://y", "BAKERY_ORG": "org",
				"SOUSCHEF_DEV_LOGIN": "1", "DB_URL": database, "SOUSCHEF_LISTEN": "127.0.0.1:0",
			}
			env[c.setting] = c.value
			// A program that starts all the same ends by itself, and then without an error.
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()

			err := serve(ctx, func(name string) string { return env[name] }, "")

			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("the program ends with %v, want it to say %q", err, c.says)
			}
			if strings.Contains(fmt.Sprint(err), "hunter2") {
				t.Errorf("the password of the database is told: %v", err)
			}
		})
	}
}

func TestTheExampleNamesTheSettingsThatAreRead(t *testing.T) {
	example, err := os.ReadFile("../../deploy/example.env")
	if err != nil {
		t.Fatal(err)
	}
	var named []string
	for _, line := range regexp.MustCompile(`(?m)^(?:# )?([A-Z][A-Z_]*)=`).FindAllSubmatch(example, -1) {
		// Only the container of the database reads these.
		if setting := string(line[1]); !strings.HasPrefix(setting, "POSTGRES_") {
			named = append(named, setting)
		}
	}
	env := map[string]string{
		"JENKINS_URL": "http://x", "JENKINS_USER": "u", "JENKINS_PASSWORD": "p", "BAKERY_URL": "http://y", "BAKERY_ORG": "org",
		"OIDC_ISSUER": "https://id.example", "OIDC_CLIENT_ID": "souschef", "OIDC_CLIENT_SECRET": "secret", "SOUSCHEF_PUBLIC_URL": "https://souschef.example",
		"DB_URL": "postgres://127.0.0.1:1/souschef",
	}
	asked := map[string]bool{}

	err = serve(t.Context(), func(name string) string {
		asked[name] = true
		return env[name]
	}, "")

	// The database is reached for last, once every setting has been read.
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("the program ends with %v, want that its database does not answer", err)
	}
	slices.Sort(named)
	same(t, "the settings that are read, by the example", slices.Sorted(maps.Keys(asked)), named)
}

func TestTheProgramServesUntilItIsTold(t *testing.T) {
	up := httptest.NewServer(mock.New(time.Now()))
	t.Cleanup(up.Close)
	listen := freePort(t)
	for k, v := range map[string]string{
		"JENKINS_URL": up.URL + "/jenkins", "JENKINS_USER": "reader", "JENKINS_PASSWORD": "secret", "BAKERY_URL": "", "BAKERY_ORG": "",
		"SOUSCHEF_DEV_LOGIN": "1", "DB_URL": test.Database(t), "SOUSCHEF_LISTEN": listen,
	} {
		t.Setenv(k, v)
	}
	status := make(chan int)
	go func() { status <- run([]string{"-pages", t.TempDir()}) }()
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

func TestTheProgramEndsWithItsStatus(t *testing.T) {
	was, args := exit, os.Args
	t.Cleanup(func() { exit, os.Args = was, args })
	t.Setenv("JENKINS_URL", "")
	for name, c := range map[string]struct {
		args []string
		want int
	}{
		"an option it does not know": {[]string{"souschef", "-bogus"}, 2},
		"a setting that is missing":  {[]string{"souschef"}, 1},
	} {
		got := -1
		exit, os.Args = func(status int) { got = status }, c.args

		main()

		same(t, "status after "+name, got, c.want)
	}
}

func TestTheWaysToBothServers(t *testing.T) {
	for name, c := range map[string]struct {
		env map[string]string
		// jenkins and bakery are where people reach them.
		jenkins, bakery string
	}{
		"people reach them elsewhere": {
			map[string]string{"JENKINS_PUBLIC_URL": "https://ci.example/tools/", "BAKERY_PUBLIC_URL": "https://bakery.example"},
			"https://ci.example/tools", "https://bakery.example",
		},
		"people reach them where Souschef does": {
			map[string]string{"JENKINS_URL": "http://reader:secret@upstream.example.com/jenkins", "BAKERY_URL": "http://reader:secret@upstream.example.com/bakery"}, // #nosec G101 -- made up
			"http://upstream.example.com/jenkins", "http://upstream.example.com/bakery",
		},
		"there is no bakery": {
			map[string]string{"BAKERY_URL": "", "BAKERY_PUBLIC_URL": "https://bakery.example"}, "http://upstream.example.com/jenkins", "-",
		},
	} {
		t.Run(name, func(t *testing.T) {
			inHouse(t, func(t *testing.T, h *house) {
				for setting, value := range c.env {
					h.env[setting] = value
				}
				h.mock.Fail("/bakery", mock.Refuses)
				ended := func(job, source, result string) *mock.Run {
					run := h.mock.Run(job, source)
					run.End(result)
					return run
				}
				replaced := fmt.Sprintf("1~%d", time.Now().Unix())
				ended("plum", orchard, "SUCCESS")
				deleted := ended("apple", orchard, "SUCCESS")
				h.start()
				h.wait()
				h.mock.DeleteJob("plum")
				deleted.Delete()
				ended("plum", orchard, "SUCCESS")
				ended("apple", orchard, "SUCCESS")
				ended("fields/clover", meadow, "FAILURE")
				h.mock.Bakes("pear", orchard)
				ways := map[string]string{
					"apple/1": "-", "apple/2": c.jenkins + "/job/apple/2/", "fields/clover/1": c.jenkins + "/job/fields/job/clover/1/",
					"pear/1": c.jenkins + "/job/pear/1/", "plum/1": c.jenkins + "/job/plum/1/", "plum/" + replaced: "-",
				}
				topics := []string{"status"}
				for run := range ways {
					topics = append(topics, "run:"+run)
				}
				h.signIn()
				s := h.watch(topics...)
				h.wait()

				links := shown[boundary.Status](s, "status").Links
				same(t, "the ways to both servers", []string{links.Jenkins, test.OrDash(links.Bakery)}, []string{c.jenkins, c.bakery})
				for run, want := range ways {
					same(t, "the way to run "+run, test.OrDash(shown[boundary.Run](s, "run:"+run).Jenkins), want)
				}
			})
		})
	}
}
