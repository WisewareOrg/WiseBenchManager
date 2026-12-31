package records

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// start is when the build in these tests begins.
var start = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// console writes a step's output as Jenkins hands it over: each line with its time, given in seconds from the start.
type console struct{ strings.Builder }

func (c *console) at(second int, lines ...string) {
	for _, l := range lines {
		stamp := start.Add(time.Duration(second) * time.Second).Format("2006-01-02T15:04:05.000Z")
		if _, err := fmt.Fprintf(c, "[%s] %s\n", stamp, l); err != nil {
			panic(err)
		}
	}
}

func (c *console) task(pf, name string, from, to int, end string) {
	c.at(from, "NOTE: recipe "+pf+": task do_"+name+": Started")
	c.at(to, "NOTE: recipe "+pf+": task do_"+name+": "+end)
}

func kernelBuild() string {
	c := &console{}
	c.at(0, "+ just build", "WARNING: Host distribution is not known")
	c.at(10, "2030-01-02 03:04:15 - INFO     - Loading cache...done.", "", "Build Configuration:",
		`BB_VERSION           = "2.8.1"`, `MACHINE              = "board-64"`, "meta                 ", "meta-poky",
		`meta-yocto-bsp       = "main:111"`, `meta-ours            = "HEAD:222"`, "",
		"Initialising tasks...Sstate summary: Wanted 9 Local 5 Mirrors 1 Missed 3 Current 7 (66% match, 81% complete)")
	c.at(20,
		"NOTE: Running setscene task 1 of 9 (virtual:native:/w/poky/meta/recipes-devtools/tool/tool_1.0.bb:do_package_setscene)",
		"NOTE: Running task 2 of 9 (/w/meta-ours/recipes-kernel/linux/linux-board_6.1.bb:do_compile)",
		"NOTE: Running task 3 of 9 (/w/poky/meta/recipes-core/lib/lib_2-3.bb:do_package)",
		"NOTE: Running noexec task 4 of 9 (/w/poky/meta/recipes-core/images/image.bb:do_rootfs)")
	c.task("tool-native-1.0-r0", "package_setscene", 20, 30, "Succeeded")
	c.task("linux-board-1_6.1+git-r0", "compile", 30, 90, "Succeeded")
	c.task("lib-2-3-r1", "package", 30, 40, "Succeeded")
	c.task("image-1.0-r0", "rootfs", 90, 100, "Succeeded")
	c.at(100, "WARNING: lib-2-3-r1 do_package: odd file", "WARNING: lib-2-3-r1 do_package: odd file",
		"NOTE: Tasks Summary: Attempted 9 tasks of which 5 didn't need to be rerun and all succeeded.")
	c.at(110, "NOTE: Writing buildhistory took: 1 seconds")
	c.at(200, "copying the image")
	return c.String()
}

func TestParseConsoleReadsWhatBitBakePrinted(t *testing.T) {
	c := ParseConsole("7", kernelBuild())

	if c.Started != start.Add(10*time.Second).UnixMilli() || c.Duration != 100_000 || c.Outcome != "succeeded" {
		t.Errorf("start %d, duration %d, outcome %s", c.Started, c.Duration, c.Outcome)
	}
	if want := map[string]string{"meta": "main:111", "meta-poky": "main:111", "meta-yocto-bsp": "main:111", "meta-ours": "HEAD:222"}; !maps.Equal(c.Layers, want) {
		t.Errorf("layers %v", c.Layers)
	}
	if want := (Sstate{Wanted: 9, Local: 5, Mirrors: 1, Missed: 3, Current: 7}); *c.Sstate != want {
		t.Errorf("sstate %+v", *c.Sstate)
	}
	got := []string{}
	for _, x := range c.Tasks {
		got = append(got, strings.Join([]string{x.Recipe, x.Version, x.Name, c.RecipeLayers[x.Recipe]}, " "))
	}
	if want := []string{"linux-board 6.1+git compile meta-ours", "lib 2-3 package meta", "image 1.0 rootfs meta"}; !slices.Equal(got, want) {
		t.Errorf("tasks %q", got)
	}
	if want := map[string]int{"tool-native": 1}; !maps.Equal(c.Restored, want) {
		t.Errorf("restored %v", c.Restored)
	}
	if len(c.Issues) != 2 || c.Issues[1].Count != 2 || *c.Issues[1].Recipe != "lib" || c.Issues[0].Recipe != nil {
		t.Errorf("issues %+v", c.Issues)
	}
}

func TestParseConsoleOfABuildThatFailedOrNeverRan(t *testing.T) {
	c := &console{}
	c.at(0, "Parsing recipes...done.")
	c.task("lib-1-r0", "compile", 1, 5, "Failed")
	c.at(1, "NOTE: recipe other-1-r0: task do_compile: Started")
	c.at(9, "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and 1 failed.")
	got := ParseConsole("1", c.String())
	if got.Outcome != "failed" || len(got.Tasks) != 1 || !got.Tasks[0].Failed || got.Tasks[0].Recipe != "lib" {
		t.Errorf("got %+v", got)
	}
	if other := ParseConsole("1", "[2030-01-02T03:04:05Z] + cp image out\n"); other != nil {
		t.Errorf("a step without BitBake gave %+v", other)
	}
}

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
	got, err := ReadArchive(&packed)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func buildFiles(t *testing.T) Files {
	t.Helper()
	epoch := start.Unix()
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
	r := New([]*Call{ParseConsole("7", kernelBuild())}, buildFiles(t), nil)
	c := r.Calls[0]

	kernel, err := json.Marshal(c.Tasks[1])
	if err != nil {
		t.Fatal(err)
	}
	if want := `["linux-board","6.1+git","compile",20250,79750,0,1230,900,4096]`; string(kernel) != want {
		t.Errorf("measured %s, want %s", kernel, want)
	}
	if lib := c.Tasks[0]; lib.Start != 20_000 || lib.CPU != nil {
		t.Errorf("a task without a figure of this call took one: %+v", lib)
	}
	if p := c.Load.Processor[0]; p == nil || *p != 0.875 || c.Load.Processor[1] != nil {
		t.Errorf("processor %v", c.Load.Processor[:2])
	}
	if got := c.Load.Tasks[4]; got != 1.95 {
		t.Errorf("tasks at once from 20 s to 25 s: %v", got)
	}
	want := &Image{
		RootfsKiB: 5000, Needs: [][2]int{{0, 1}}, Licences: map[string]string{"lib": "MIT & Zlib"},
		Packages: []Package{{"kernel-image", "linux-board", "6.1", 3000}, {"lib", "lib", "2-3", 500}},
	}
	if !reflect.DeepEqual(r.Image(), want) {
		t.Errorf("image %+v", r.Image())
	}
}

func TestBuiltCountsRecipesTheCacheDidNotHold(t *testing.T) {
	r := New([]*Call{ParseConsole("7", kernelBuild())}, nil, nil)
	if got, want := r.Built(), map[string]Rebuild{"linux-board": {"compiled", 60_000}, "lib": {"packaged", 10_000}}; !maps.Equal(got, want) {
		t.Errorf("built %v, want %v", got, want)
	}
	if r.Image() != nil {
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
		if _, err := ReadArchive(strings.NewReader(text)); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

func TestPackagesListsTheLargestDifferenceFirst(t *testing.T) {
	was := &Image{Packages: []Package{{"same", "a", "1", 9}, {"grown", "b", "1", 10}, {"gone", "c", "1", 300}, {"bumped", "d", "1", 5}}}
	now := &Image{Packages: []Package{{"same", "a", "1", 9}, {"grown", "b", "1", 50}, {"new", "e", "2", 70}, {"bumped", "d", "2", 5}}}
	want := []Change{
		{Name: "gone", Recipe: "c", Was: "1", WasKiB: 300},
		{Name: "new", Recipe: "e", Now: "2", NowKiB: 70},
		{Name: "grown", Recipe: "b", Was: "1", Now: "1", WasKiB: 10, NowKiB: 50},
		{Name: "bumped", Recipe: "d", Was: "1", Now: "2", WasKiB: 5, NowKiB: 5},
	}
	if got := Packages(was, now); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestLayersListsWhatMoved(t *testing.T) {
	of := func(layers map[string]string) *Record { return &Record{Calls: []*Call{{Layers: layers}, {}}} }
	got := Layers(of(map[string]string{"a": "1", "b": "1", "gone": "1"}), of(map[string]string{"a": "1", "b": "2", "new": "1"}))
	want := []Change{{Name: "b", Was: "1", Now: "2"}, {Name: "gone", Was: "1"}, {Name: "new", Now: "1"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}
