package records

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// kept is the archive of some files, read again.
func kept(t *testing.T, files map[string]string) Files {
	t.Helper()
	got, err := ReadArchive(mock.Packed(files))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// buildFiles are the kept files of the KernelBuild, and of a build before it.
func buildFiles(t *testing.T) Files {
	t.Helper()
	epoch := mock.Start.Unix()
	return kept(t, map[string]string{
		"tmp/buildstats/old/build_stats":                            fmt.Sprintf("Build Started: %d.00 \n", epoch-5000),
		"tmp/buildstats/old/lib-2-3-r1/do_package":                  fmt.Sprintf("Started: %d.00\nEnded: %d.00\n", epoch-4000, epoch-3000),
		"tmp/buildstats/now/build_stats":                            fmt.Sprintf("Build Started: %d.50 \n", epoch+15),
		"tmp/buildstats/now/tool-native-1.0-r0/do_package_setscene": fmt.Sprintf("Started: %d.50\nEnded: %d.50\n", epoch+20, epoch+29),
		"tmp/buildstats/now/linux-board-1_6.1+git-r0/do_compile":    fmt.Sprintf("Started: %d.25\nStatus: PASSED \nEnded: %d.75\n", epoch+30, epoch+89),
	})
}

var same = test.Same

// at is a time some seconds after the start of an Output.
func at(second float64) console.Time {
	return console.Time(mock.Start.UnixMilli() + int64(second*1000))
}

// lasted is a build that passed, from one second to another; zero stands for a time that is not known.
func lasted(from, to console.Time) boundary.Build {
	return boundary.Build{Part: boundary.Part{State: boundary.PartStatePassed, StartedAt: from, EndedAt: to}}
}

// timeline has a line for each step of a build: what it was, when it started and how long it took, in seconds, and how it
// stands; nil where nothing was recorded.
func timeline(of boundary.BuildDetail) []string {
	if of.Steps == nil {
		return nil
	}
	out := []string{}
	for _, s := range of.Steps {
		out = append(out, fmt.Sprintf("%s %s %s: %g for %g, %s", s.Software, s.Version, s.Step,
			float64(int64(s.Start)-mock.Start.UnixMilli())/1000, float64(s.Ms)/1000, s.State))
	}
	return out
}

func TestTheTimelineOfABuild(t *testing.T) {
	const closes = "NOTE: Tasks Summary: Attempted 4 tasks of which 2 didn't need to be rerun and all succeeded."
	failed, stopped, again, restored, idle, untimed := mock.Output{}, mock.Output{}, mock.Output{}, mock.Output{}, mock.Output{}, mock.Output{}
	for _, o := range []*mock.Output{&failed, &stopped, &again, &restored, &idle} {
		o.At(0, "Loading cache...done.")
	}
	failed.At(0, "NOTE: Running task 1 of 9 (/w/meta/recipes-x/app/app_1.bb:do_fetch)")
	failed.Task("lib-1-r0", "unpack", 1, 2, "Succeeded")
	failed.Task("lib-1-r0", "compile", 2, 6, "Failed")
	stopped.Task("lib-1-r0", "compile", 1, 6, "Succeeded")
	stopped.At(4, "NOTE: recipe app-2-r0: task do_compile: Started")
	again.At(5, "NOTE: recipe lib-1-r0: task do_compile: Started")
	restored.Task("lib-1-r0", "package_setscene", 1, 2, "Succeeded")
	restored.Task("app-2-r0", "package_setscene", 1, 3, "Failed")
	restored.Task("app-2-r0", "package", 3, 5, "Succeeded")
	idle.At(9, closes)
	untimed = append(untimed, slices.Clone(failed)...)
	for i := range untimed {
		untimed[i].At = 0
	}

	for name, c := range map[string]struct {
		calls []mock.Output
		files Files
		want  []string
	}{
		"steps in turn and at once": {[]mock.Output{mock.KernelBuild()}, nil, []string{
			"tool-native 1.0 package_setscene: 20 for 10, passed", "lib 2-3 package: 30 for 10, passed",
			"linux-board 6.1+git compile: 30 for 60, passed", "image 1.0 rootfs: 90 for 10, passed",
		}},
		"the same, with exact times for two of them": {[]mock.Output{mock.KernelBuild()}, buildFiles(t), []string{
			"tool-native 1.0 package_setscene: 20.5 for 9, passed", "lib 2-3 package: 30 for 10, passed",
			"linux-board 6.1+git compile: 30.25 for 59.5, passed", "image 1.0 rootfs: 90 for 10, passed",
		}},
		"times that are no numbers": {[]mock.Output{stopped}, kept(t, map[string]string{
			"tmp/buildstats/now/build_stats":         fmt.Sprintf("Build Started: %d.50 \n", mock.Start.Unix()),
			"tmp/buildstats/now/lib-1-r0/do_compile": "Started: NaN\nEnded: Inf\n",
		}), []string{"lib 1 compile: 1 for 5, passed", "app 2 compile: 4 for 26, stopped"}},
		"a step failed, and others never ran": {[]mock.Output{failed}, nil, []string{"lib 1 unpack: 1 for 1, passed", "lib 1 compile: 2 for 4, failed"}},
		"cut off in the middle of a step":     {[]mock.Output{stopped}, nil, []string{"lib 1 compile: 1 for 5, passed", "app 2 compile: 4 for 26, stopped"}},
		"cut off, and then called again": {[]mock.Output{again, mock.KernelBuild()[2:]}, nil, []string{
			"lib 1 compile: 5 for 5, stopped", "tool-native 1.0 package_setscene: 20 for 10, passed", "lib 2-3 package: 30 for 10, passed",
			"linux-board 6.1+git compile: 30 for 60, passed", "image 1.0 rootfs: 90 for 10, passed",
		}},
		"an output that could not be taken from the caches": {[]mock.Output{restored}, nil, []string{"lib 1 package_setscene: 1 for 1, passed", "app 2 package: 3 for 2, passed"}},
		"BitBake had nothing to run":                        {[]mock.Output{idle}, nil, []string{}},
		"no times anywhere":                                 {[]mock.Output{untimed}, nil, nil},
		"BitBake was never called":                          {nil, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []*bitbake.Call
			for _, printed := range c.calls {
				calls = append(calls, bitbake.Read(printed))
			}

			got := timeline(Detail(lasted(at(0), at(30)), calls, c.files))

			same(t, "timeline", got, c.want)
		})
	}
}

// sampled are the files of a call that began with the Output, which recorded a line at each of some seconds.
func sampled(t *testing.T, processor, memory map[int]string) Files {
	t.Helper()
	const root = "tmp/buildstats/now/"
	out := map[string]string{root + "build_stats": fmt.Sprintf("Build Started: %d.50 \n", mock.Start.Unix())}
	for name, lines := range map[string]map[int]string{"reduced_proc_stat.log": processor, "reduced_proc_meminfo.log": memory} {
		for _, second := range slices.Sorted(maps.Keys(lines)) {
			out[root+name] += fmt.Sprintf("%d\n%s\n\n", mock.Start.Unix()+int64(second), lines[second])
		}
	}
	return kept(t, out)
}

func TestTheLoadOfABuild(t *testing.T) {
	// The lines are those of Yocto's buildstats: shares of user, system and waiting time; and in kB the whole memory, what
	// is free, buffers, cached files, and the swap's size and free part.
	processor := map[int]string{1: "0.75 0.25 0", 3: "0.9 0.1 0", 6: "0.3 0.2 0.5", 11: "0 0 1"}
	memory := map[int]string{1: "1000 10 20 20 500 500", 6: "1000 300 100 100 500 0", 8: "1000 500 50 50 500 0", 11: "1000 600 100 200 500 500"}
	full, gap, none := []string{"1", "0.5", "0", "-"}, []string{"0.95", "0.45", "0.1", "-"}, []string{"-", "-", "-", "-"}
	for name, c := range map[string]struct {
		files             Files
		processor, memory []string
	}{
		"both recorded":              {sampled(t, processor, memory), full, gap},
		"no record of the processor": {sampled(t, nil, memory), none, gap},
		"no record of the memory":    {sampled(t, processor, nil), full, none},
		"nothing in the middle":      {sampled(t, map[int]string{1: "1 0 0", 11: "0.5 0 0"}, nil), []string{"1", "-", "0.5", "-"}, none},
		"damaged lines": {sampled(t,
			map[int]string{1: "0.5 0 0", 6: "NaN 0 0", 11: "Inf 0 0", 16: "0.5"},
			map[int]string{1: "1000 300 100 100 500 500", 6: "1000 10 20", 11: "0 0 0 0 0 0", 16: "1000 x 20 20 500 500"},
		), []string{"0.5", "-", "-", "-"}, []string{"0.5", "-", "-", "-"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := mock.Output{}
			o.At(0, "Loading cache...done.")
			o.Task("lib-1-r0", "compile", 1, 14, "Succeeded")

			got := Detail(lasted(at(0), at(20)), []*bitbake.Call{bitbake.Read(o)}, c.files).Load

			if got == nil {
				t.Fatal("there is no load")
			}
			same(t, "width of a bucket", int64(got.BucketMs), int64(5000))
			same(t, "processor", shares(got.Processor), c.processor)
			same(t, "memory", shares(got.Memory), c.memory)
		})
	}
}

func shares(list []*float64) []string {
	out := []string{}
	for _, x := range list {
		if x == nil {
			out = append(out, "-")
			continue
		}
		out = append(out, fmt.Sprintf("%.3g", *x))
	}
	return out
}

func TestTheLoadOfABuildHasAtMost600Points(t *testing.T) {
	files := sampled(t, map[int]string{1: "1 0 0"}, nil)
	o := mock.Output{}
	o.At(0, "Loading cache...done.")
	o.At(2, "NOTE: Executing Tasks")
	calls := []*bitbake.Call{bitbake.Read(o)}
	for seconds, want := range map[float64]string{
		7: "2 of 5000 ms", 3000: "600 of 5000 ms", 3001: "501 of 6000 ms", 7200: "600 of 12000 ms",
	} {
		got := Detail(lasted(at(0), at(seconds)), calls, files).Load
		if got == nil {
			t.Fatalf("a build of %g s has no load", seconds)
		}
		same(t, fmt.Sprintf("points of a build of %g s", seconds), fmt.Sprintf("%d of %d ms", len(got.Processor), got.BucketMs), want)
	}
}

func TestABuildWithoutALoad(t *testing.T) {
	recorded := sampled(t, map[int]string{1: "1 0 0"}, map[int]string{1: "1000 10 20 20 500 500"})
	o := mock.Output{}
	o.At(0, "Loading cache...done.")
	o.At(2, "NOTE: Executing Tasks")
	for name, c := range map[string]struct {
		files          Files
		started, ended console.Time
	}{
		"nothing was kept":         {nil, at(0), at(20)},
		"its start is not known":   {recorded, 0, at(20)},
		"its end is not known":     {recorded, at(0), 0},
		"neither use was recorded": {sampled(t, nil, nil), at(0), at(20)},
	} {
		if got := Detail(lasted(c.started, c.ended), []*bitbake.Call{bitbake.Read(o)}, c.files).Load; got != nil {
			t.Errorf("%s: load %+v, want none", name, got)
		}
	}
}

const (
	infoFile  = "image-info.txt"
	sizesFile = "installed-package-sizes.txt"
)

// contents are the files in which Yocto's buildhistory keeps what is in an image of 5000 KiB: a line for each package, with
// the name it is installed under, its own, that of its recipe, its version and its size in KiB. The folder has the name of
// the machine.
func contents(machine, image string, lines ...string) map[string]string {
	sizes := ""
	for _, line := range lines {
		if words := strings.Fields(line); len(words) == 5 {
			sizes += words[4] + "\tKiB\t" + words[0] + "\n"
		}
	}
	folder := "buildhistory/images/" + machine + "/glibc/" + image + "/"
	return map[string]string{
		folder + infoFile: "DISTRO = poky\nIMAGESIZE = 5000\n", folder + sizesFile: sizes,
		folder + "installed-package-info.txt": strings.Join(lines, "\n") + "\n",
	}
}

// with is a set of files in which one of a name has another text, or is missing where that is empty.
func with(files map[string]string, name, text string) map[string]string {
	out := map[string]string{}
	for path, was := range files {
		switch {
		case !strings.HasSuffix(path, "/"+name):
			out[path] = was
		case text != "":
			out[path] = text
		}
	}
	return out
}

var notRecorded = []string{"- bytes", "not recorded"}

// software lists for each image of a build its size, and what is in it with the size of each package.
func software(of boundary.BuildDetail) map[string][]string {
	bytes := func(n *int64) string {
		if n == nil {
			return "- bytes"
		}
		return fmt.Sprintf("%d bytes", *n)
	}
	out := map[string][]string{}
	for _, image := range of.Images {
		out[image.Name] = []string{bytes(image.Bytes)}
		if image.Software == nil {
			out[image.Name] = append(out[image.Name], "not recorded")
		}
		for _, s := range image.Software {
			out[image.Name] = append(out[image.Name], s.Name+" from "+s.Software+" "+s.Version+", "+bytes(s.Bytes))
		}
	}
	return out
}

func TestTheSoftwareInEachImage(t *testing.T) {
	const passed, failed, stopped = boundary.PartStatePassed, boundary.PartStateFailed, boundary.PartStateStopped
	first := contents("board_64", "orchard-image", "libfruit74 libfruit fruit 74-2 900", "app app app 1.0+git 30")
	second := contents("board_64", "debug-image", "debugger debugger debugger 14 70")
	kernel := contents("board_64", "orchard-image",
		"kernel-module-wet-6.1.2-v8 kernel-module-wet-6.1.2-v8 linux-orchard 6.1.2+git 90", "kernel-6.1.2-v8 kernel-base linux-orchard 6.1.2+git 117",
		"kernel-module-dry-7.0~rc1 kernel-module-dry-7.0 linux-next 1:7.0~rc1 9",
		"libpip-2.0-0 pip-2.0 pip-2.0 2.78.6 3", "seed-1.0.1 seed-1.0.1 seed 1.0 3")
	elsewhere := contents("board_32", "orchard-image", "far far far 3 3")
	all := map[string]string{}
	for _, files := range []map[string]string{first, second, elsewhere} {
		maps.Copy(all, files)
	}
	const whole = "5120000 bytes"
	inFirst := []string{whole, "app from app 1.0+git, 30720 bytes", "libfruit from fruit 74-2, 921600 bytes"}
	inSecond := []string{whole, "debugger from debugger 14, 71680 bytes"}
	unsized := []string{whole, "app from app 1.0+git, - bytes", "libfruit from fruit 74-2, - bytes"}
	orchard, debug := boundary.Product{Name: "orchard-image", Image: true}, boundary.Product{Name: "debug-image", Image: true}
	for name, c := range map[string]struct {
		state    boundary.PartState
		ran      string // the last step of the first image, and how it ended
		products []boundary.Product
		files    map[string]string
		want     map[string][]string
	}{
		"one image":                          {passed, "image_complete Succeeded", []boundary.Product{orchard}, all, map[string][]string{"orchard-image": inFirst}},
		"two images, and something else":     {passed, "image_complete Succeeded", []boundary.Product{debug, {Name: "sdk"}, orchard}, all, map[string][]string{"orchard-image": inFirst, "debug-image": inSecond}},
		"an image that needed no step":       {passed, "", []boundary.Product{orchard}, all, map[string][]string{"orchard-image": inFirst}},
		"one of two images without a record": {passed, "", []boundary.Product{orchard, debug}, first, map[string][]string{"orchard-image": inFirst, "debug-image": notRecorded}},
		"a record of another machine alone":  {passed, "", []boundary.Product{orchard}, elsewhere, map[string][]string{"orchard-image": notRecorded}},
		"a record with a damaged line": {passed, "", []boundary.Product{orchard},
			contents("board_64", "orchard-image", "libfruit74 libfruit fruit 74-2 900", "app app"), map[string][]string{"orchard-image": {whole, "not recorded"}}},
		"no size of the image": {passed, "", []boundary.Product{orchard}, with(first, infoFile, ""),
			map[string][]string{"orchard-image": {"- bytes", inFirst[1], inFirst[2]}}},
		"a size of the image that is no number": {passed, "", []boundary.Product{orchard}, with(first, infoFile, "IMAGESIZE = big\n"),
			map[string][]string{"orchard-image": {"- bytes", inFirst[1], inFirst[2]}}},
		"no list of sizes": {passed, "", []boundary.Product{orchard}, with(first, sizesFile, ""), map[string][]string{"orchard-image": unsized}},
		"one package without a size": {passed, "", []boundary.Product{orchard}, with(first, sizesFile, "900\tKiB\tlibfruit74\n"),
			map[string][]string{"orchard-image": unsized}},
		"a size that is no number": {passed, "", []boundary.Product{orchard}, with(first, sizesFile, "900\tKiB\tlibfruit74\nbig\tKiB\tapp\n"),
			map[string][]string{"orchard-image": unsized}},
		"packages that have the version of their recipe in their name": {passed, "", []boundary.Product{orchard}, kernel, map[string][]string{"orchard-image": {
			whole, "kernel-base from linux-orchard 6.1.2+git, 119808 bytes", "kernel-module-dry from linux-next 1:7.0~rc1, 9216 bytes",
			"kernel-module-wet-v8 from linux-orchard 6.1.2+git, 92160 bytes", "pip-2.0 from pip-2.0 2.78.6, 3072 bytes", "seed-1.0.1 from seed 1.0, 3072 bytes",
		}}},
		"no files at all": {passed, "", []boundary.Product{orchard}, nil, map[string][]string{"orchard-image": notRecorded}},
		"a build that failed once its first image was made":      {failed, "image_complete Succeeded", []boundary.Product{orchard, debug}, all, map[string][]string{"orchard-image": inFirst}},
		"a build that was stopped before its image was whole":    {stopped, "image Succeeded", []boundary.Product{orchard}, all, map[string][]string{}},
		"a build that failed as it put its image together":       {failed, "image_complete Failed", []boundary.Product{orchard}, all, map[string][]string{}},
		"a build that failed, with the record of an older one's": {failed, "", []boundary.Product{orchard}, all, map[string][]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			build := lasted(at(0), at(200))
			build.State, build.Products = c.state, c.products
			printed := mock.KernelBuild()
			if step, end, ran := strings.Cut(c.ran, " "); ran {
				printed.Task("orchard-image-1.0-r0", step, 100, 110, end)
			}
			var files Files
			if c.files != nil {
				files = kept(t, c.files)
			}

			got := Detail(build, []*bitbake.Call{bitbake.Read(printed)}, files)

			same(t, "software", software(got), c.want)
		})
	}
}

func TestWhichOutputsABuildMadeAgain(t *testing.T) {
	// call is a BitBake call that did not find two of the nine outputs it looked for, whatever it did then.
	call := func(steps ...string) mock.Output {
		o := mock.Output{}
		o.At(0, "Loading cache...done.", "Sstate summary: Wanted 9 Local 6 Mirrors 1 Missed 2 Current 7 (77% match, 87% complete)")
		for i, step := range steps {
			words := strings.Fields(step)
			o.Task(words[0]+"-1-r0", words[1], i+1, i+2, words[2])
		}
		return o
	}
	cut := call("lib package Succeeded")
	cut.At(9, "NOTE: recipe app-1-r0: task do_package: Started")
	untimed := call("lib package Succeeded")
	for i := range untimed {
		untimed[i].At = 0
	}
	for name, c := range map[string]struct {
		calls []mock.Output
		want  []string
	}{
		"all came from the caches": {[]mock.Output{call("lib package_setscene Succeeded", "app populate_sysroot_setscene Succeeded")}, []string{}},
		"some did": {[]mock.Output{call("lib package_setscene Succeeded", "lib populate_sysroot Succeeded", "app package Succeeded")},
			[]string{"app package", "lib populate_sysroot"}},
		"none did, and the step of one failed": {[]mock.Output{call("lib populate_sysroot Succeeded", "lib package Succeeded", "app package Failed")},
			[]string{"app package", "lib package", "lib populate_sysroot"}},
		"one was not found and not made either": {[]mock.Output{call("lib package Succeeded")}, []string{"lib package"}},
		"steps ran whose output no cache can hold": {[]mock.Output{call("lib fetch Succeeded", "lib unpack Succeeded", "lib patch Succeeded", "lib configure Succeeded",
			"lib compile Succeeded", "lib install Succeeded", "lib package Succeeded", "image rootfs Succeeded", "app compile Failed")}, []string{"lib package"}},
		"in two calls, one of them in both": {[]mock.Output{call("lib package Succeeded", "lib deploy Failed"), call("lib deploy Succeeded", "app package Succeeded")},
			[]string{"app package", "lib deploy", "lib package"}},
		"the build was stopped in the middle of one": {[]mock.Output{cut}, []string{"app package", "lib package"}},
		"the log has no times":                       {[]mock.Output{untimed}, []string{"lib package"}},
		"it did not call BitBake":                    {[]mock.Output{}, []string{}},
		"the log does not show the build":            {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []*bitbake.Call
			if c.calls != nil {
				calls = []*bitbake.Call{}
			}
			for _, printed := range c.calls {
				calls = append(calls, bitbake.Read(printed))
			}

			list := Detail(lasted(at(0), at(20)), calls, nil).Outputs

			var got []string
			if list != nil {
				got = []string{}
			}
			for _, o := range list {
				got = append(got, o.Software+" "+o.Step)
			}
			same(t, "outputs made again", got, c.want)
		})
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

// Two cuts of an archive that is too large look whole: one behind its last file, and one between two files.
func TestReadArchiveRefusesOneThatIsTooLarge(t *testing.T) {
	const header, closing = 512, 1024
	for name, c := range map[string]struct {
		files, size int
		refused     bool
	}{
		"as large as it may be":               {2, (maxUnpacked-closing)/2 - header, false},
		"larger, with a file after the limit": {5, maxUnpacked/4 - header, true},
	} {
		t.Run(name, func(t *testing.T) {
			files, body := map[string]string{}, strings.Repeat("x", c.size)
			for n := range c.files {
				files[fmt.Sprint(n)] = body
			}

			got, err := ReadArchive(mock.Packed(files))

			if (err != nil) != c.refused {
				t.Errorf("%d of %d files were read, with the error %v; want it refused: %t", len(got), c.files, err, c.refused)
			}
		})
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
