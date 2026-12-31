package records

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
)

// kept writes the files a pipeline keeps, packed as it packs them.
func kept(t *testing.T, files map[string]string) Files {
	t.Helper()
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	w := tar.NewWriter(zipped)
	for name, text := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(text)), Mode: 0o600, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := ReadArchive(packed.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func buildFiles(t *testing.T) Files {
	t.Helper()
	epoch := mock.Start.Unix()
	image := "buildhistory/images/board_64/glibc/image/"
	return kept(t, map[string]string{
		"tmp/buildstats/old/build_stats":           fmt.Sprintf("Build Started: %d.00 \n", epoch-5000),
		"tmp/buildstats/old/lib-2-3-r1/do_package": fmt.Sprintf("Started: %d.00\nEnded: %d.00\n", epoch-4000, epoch-3000),
		"tmp/buildstats/now/build_stats":           fmt.Sprintf("Build Started: %d.50 \n", epoch+15),
		"tmp/buildstats/now/linux-board-1_6.1+git-r0/do_compile": fmt.Sprintf("Started: %d.25\nutime: 100\nstime: 20\ncutime: 3\n"+
			"cstime: 0\nIO write_bytes: 4096\nrusage ru_maxrss: 10\nChild rusage ru_maxrss: 900\nStatus: PASSED \nEnded: %d.75\n", epoch+30, epoch+89),
		"tmp/buildstats/now/reduced_proc_stat.log": fmt.Sprintf("%d\n0.5 0.25 0.1\n\n%d\n1.0 0.0 0.0\n", epoch+11, epoch+13),
		image + "image-info.txt":                   "DISTRO = x\nIMAGESIZE = 5000\n",
		image + "installed-package-info.txt":       "kernel-image kernel-image linux-board 6.1 3000\nlib lib lib 2-3 500\n",
		image + "depends.dot":                      "digraph depends {\n\"kernel-image\" -> \"lib\" [style=dotted]\n\"lib\" -> \"gone\"\n}\n",
		"buildhistory/packages/arch/lib/latest":    "PV = 2-3\nLICENSE = MIT & Zlib\n",
	})
}

func TestKeptFilesGiveMeasuredTimesAndTheImage(t *testing.T) {
	r := New([]Call{{Step: 7, Call: bitbake.Read(mock.KernelBuild())}}, buildFiles(t), nil)
	c := r.Calls[0]

	kernel := boundary.Task{
		Recipe: "linux-board", Version: "6.1+git", Task: "compile", Start: 20_250, End: 79_750,
		CPUMs: new(int64(1230)), RssKib: new(int64(900)), Written: new(int64(4096)),
	}
	if !reflect.DeepEqual(c.Tasks[1], kernel) {
		t.Errorf("measured %+v", c.Tasks[1])
	}
	if c.Outcome != boundary.CallOutcomeSucceeded || !maps.Equal(c.Restored, map[string]int{"tool-native": 1}) {
		t.Errorf("%s, restored %v", c.Outcome, c.Restored)
	}
	if lib := c.Tasks[0]; lib.Start != 20_000 || lib.CPUMs != nil {
		t.Errorf("a task without a figure of this call took one: %+v", lib)
	}
	if p := c.Load.Processor[0]; p == nil || *p != 0.875 || c.Load.Processor[1] != nil {
		t.Errorf("processor %v", c.Load.Processor[:2])
	}
	if got := c.Load.Tasks[4]; got != 1.95 {
		t.Errorf("tasks at once from 20 s to 25 s: %v", got)
	}
	want := &boundary.ImageRecord{
		RootfsKib: 5000, Needs: []boundary.Need{{Package: 0, Needs: 1}}, Licences: map[string]string{"lib": "MIT & Zlib"},
		Packages: []boundary.Package{pack("kernel-image", "linux-board", "6.1", 3000), pack("lib", "lib", "2-3", 500)},
	}
	if !reflect.DeepEqual(Image(r), want) {
		t.Errorf("image %+v", Image(r))
	}
}

func TestBuiltCountsRecipesTheCacheDidNotHold(t *testing.T) {
	r := New([]Call{{Step: 7, Call: bitbake.Read(mock.KernelBuild())}}, nil, nil)
	if got, want := Built(r), map[string]Rebuild{"linux-board": {"compiled", 60_000}, "lib": {"packaged", 10_000}}; !maps.Equal(got, want) {
		t.Errorf("built %v, want %v", got, want)
	}
	if Image(r) != nil {
		t.Error("an image without its files")
	}
}

func TestReadArchiveRefusesWhatIsNotOne(t *testing.T) {
	var cut bytes.Buffer
	zipped := gzip.NewWriter(&cut)
	if _, err := zipped.Write([]byte(strings.Repeat("x", 600))); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"not gzip": "hello", "not a tar": cut.String()} {
		if _, err := ReadArchive([]byte(text)); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

func pack(name, recipe, version string, kib int64) boundary.Package {
	return boundary.Package{Name: name, Recipe: recipe, Version: version, Kib: kib}
}

func TestPackagesListsTheLargestDifferenceFirst(t *testing.T) {
	was := &boundary.ImageRecord{Packages: []boundary.Package{pack("same", "a", "1", 9), pack("grown", "b", "1", 10), pack("gone", "c", "1", 300), pack("bumped", "d", "1", 5)}}
	now := &boundary.ImageRecord{Packages: []boundary.Package{pack("same", "a", "1", 9), pack("grown", "b", "1", 50), pack("new", "e", "2", 70), pack("bumped", "d", "2", 5)}}
	want := []boundary.Change{
		{Name: "gone", Recipe: "c", Was: "1", WasKib: 300},
		{Name: "new", Recipe: "e", Now: "2", NowKib: 70},
		{Name: "grown", Recipe: "b", Was: "1", Now: "1", WasKib: 10, NowKib: 50},
		{Name: "bumped", Recipe: "d", Was: "1", Now: "2", WasKib: 5, NowKib: 5},
	}
	if got := Packages(was, now); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestLayersListsWhatMoved(t *testing.T) {
	of := func(layers map[string]string) *boundary.BuildRecord {
		return &boundary.BuildRecord{Calls: []boundary.CallRecord{{Layers: layers}, {}}}
	}
	got := Layers(of(map[string]string{"a": "1", "b": "1", "gone": "1"}), of(map[string]string{"a": "1", "b": "2", "new": "1"}))
	want := []boundary.Change{{Name: "b", Was: "1", Now: "2"}, {Name: "gone", Was: "1"}, {Name: "new", Now: "1"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestACallThatReportedFailedTasksFailed(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.", "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and 1 failed.")
	r := New([]Call{{Step: 7, Call: bitbake.Read(o)}}, nil, nil)
	if got := r.Calls[0].Outcome; got != boundary.CallOutcomeFailed {
		t.Errorf("outcome %s", got)
	}
}

func TestACallThatTookNoTimeHasNoLoad(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	if r := New([]Call{{Step: 7, Call: bitbake.Read(o)}}, nil, nil); r.Calls[0].Load != nil {
		t.Errorf("load %+v", r.Calls[0].Load)
	}
}

func TestARecipeIsBuiltWhenOnlyItsSourceWasUnpacked(t *testing.T) {
	o := mock.Output{}
	o.At(0, "Parsing recipes...done.")
	o.Task("lib-1-r0", "unpack", 0, 2, "Succeeded")
	o.Task("app-1-r0", "unpack", 0, 2, "Succeeded")
	o.Task("app-1-r0", "compile", 2, 6, "Succeeded")
	o.Task("app-1-r0", "unpack", 6, 7, "Succeeded")
	got := Built(New([]Call{{Step: 7, Call: bitbake.Read(o)}}, nil, nil))
	want := map[string]Rebuild{"lib": {boundary.HowBuilt, 2000}, "app": {boundary.HowCompiled, 7000}}
	if !maps.Equal(got, want) {
		t.Errorf("built %v, want %v", got, want)
	}
}

func TestReadArchiveSkipsWhatIsNoFileAndRefusesABodyCutShort(t *testing.T) {
	pack := func(cut int, entries ...tar.Header) []byte {
		var raw bytes.Buffer
		w := tar.NewWriter(&raw)
		for _, h := range entries {
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(bytes.Repeat([]byte("x"), int(h.Size))); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		body := raw.Bytes()
		if cut > 0 {
			body = body[:cut]
		}
		var packed bytes.Buffer
		zipped := gzip.NewWriter(&packed)
		if _, err := zipped.Write(body); err != nil {
			t.Fatal(err)
		}
		if err := zipped.Close(); err != nil {
			t.Fatal(err)
		}
		return packed.Bytes()
	}
	files, err := ReadArchive(pack(0, tar.Header{Name: "dir/", Typeflag: tar.TypeDir}, tar.Header{Name: "dir/a", Size: 3, Typeflag: tar.TypeReg}))
	if err != nil || len(files) != 1 || files["dir/a"] != "xxx" {
		t.Errorf("got %v, %v", files, err)
	}
	if _, err := ReadArchive(pack(512+3, tar.Header{Name: "a", Size: 10, Typeflag: tar.TypeReg})); err == nil {
		t.Error("a file cut short was read")
	}
}
