package records

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
)

// maxUnpacked bounds the memory one archive may take.
const maxUnpacked = 256 << 20

// Files is what a run kept of buildstats and buildhistory, by path.
type Files map[string]string

// ReadArchive reads the gzipped tar a pipeline keeps of a build.
func ReadArchive(r io.Reader) (Files, error) {
	unzipped, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("the kept files are not a gzipped tar: %w", err)
	}
	files, archive := Files{}, tar.NewReader(io.LimitReader(unzipped, maxUnpacked))
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("the kept files cannot be read: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		text, err := io.ReadAll(archive)
		if err != nil {
			return nil, fmt.Errorf("the kept files cannot be read: %w", err)
		}
		files[path.Clean(h.Name)] = string(text)
	}
}

// measure replaces a call's times with buildstats' own, adds what each task cost, and returns how busy the processor
// was by epoch second. Buildstats names a call by a time of its own, so it is the one that started within the call.
func (f Files) measure(c *Call) map[int64]float64 {
	root := ""
	for name, text := range f {
		if path.Base(name) != "build_stats" {
			continue
		}
		at := seconds(fields(text)["Build Started"])
		if at >= c.Started && at <= c.Started+c.Duration {
			root = path.Dir(name)
		}
	}
	if root == "" {
		return nil
	}
	for i := range c.Tasks {
		measured(&c.Tasks[i], f[path.Join(root, c.Tasks[i].pf, "do_"+c.Tasks[i].Name)])
	}
	for i := range c.restores {
		measured(&c.restores[i], f[path.Join(root, c.restores[i].pf, "do_"+c.restores[i].Name+"_setscene")])
	}
	return processor(f[path.Join(root, "reduced_proc_stat.log")])
}

func measured(t *Task, text string) {
	v := fields(text)
	start, end := seconds(v["Started"]), seconds(v["Ended"])
	if start == 0 || end == 0 {
		return
	}
	// Processor time is in hundredths of a second.
	cpu := 10 * (whole(v["utime"]) + whole(v["stime"]) + whole(v["cutime"]) + whole(v["cstime"]))
	rss := max(whole(v["rusage ru_maxrss"]), whole(v["Child rusage ru_maxrss"]))
	written := whole(v["IO write_bytes"])
	t.Start, t.End, t.CPU, t.RSS, t.Written = start, end, &cpu, &rss, &written
}

// processor reads pairs of lines: an epoch second, then the shares of user, system and input-output time.
func processor(text string) map[int64]float64 {
	out := map[int64]float64{}
	lines := strings.Split(text, "\n")
	for i := 0; i+1 < len(lines); i++ {
		at, err := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
		shares := strings.Fields(lines[i+1])
		if err == nil && len(shares) > 1 {
			out[at] = number(shares[0]) + number(shares[1])
		}
	}
	return out
}

// Image is what a build's image holds.
type Image struct {
	RootfsKiB int64             `json:"rootfs_kib"`
	Packages  []Package         `json:"packages"`
	Needs     [][2]int          `json:"needs"`
	Licences  map[string]string `json:"licences"`
}

// Package is one installed package.
type Package struct {
	Name    string `json:"name"`
	Recipe  string `json:"recipe"`
	Version string `json:"version"`
	KiB     int64  `json:"kib"`
}

// image reads one image from buildhistory; nil when it was not kept. A build that had nothing to do names no recipe: its
// image is the one already there.
func (f Files) image(machine, recipe string) *Image {
	dir := f.imageDir(machine, recipe)
	if dir == "" {
		return nil
	}
	i := &Image{
		RootfsKiB: whole(fields(f[path.Join(dir, "image-info.txt")])["IMAGESIZE"]),
		Packages:  []Package{}, Needs: [][2]int{}, Licences: map[string]string{},
	}
	index := map[string]int{}
	for line := range strings.Lines(f[path.Join(dir, "installed-package-info.txt")]) {
		if v := strings.Fields(line); len(v) >= 5 {
			index[v[0]] = len(i.Packages)
			i.Packages = append(i.Packages, Package{Name: v[0], Recipe: v[2], Version: v[3], KiB: whole(v[4])})
		}
	}
	for line := range strings.Lines(f[path.Join(dir, "depends.dot")]) {
		from, to, found := strings.Cut(line, " -> ")
		needer, known := index[strings.Trim(from, `" `)]
		needed, held := index[firstQuoted(to)]
		if found && known && held {
			i.Needs = append(i.Needs, [2]int{needer, needed})
		}
	}
	f.licences(i)
	return i
}

// imageDir is where buildhistory keeps an image: images/<machine>/<libc>/<image recipe>.
func (f Files) imageDir(machine, recipe string) string {
	dir := ""
	for name := range f {
		at := strings.Split(name, "/")
		n := len(at)
		if n >= 5 && at[n-1] == "installed-package-info.txt" && (recipe == "" || at[n-2] == recipe) &&
			at[n-4] == strings.ReplaceAll(machine, "-", "_") && (dir == "" || path.Dir(name) < dir) {
			dir = path.Dir(name)
		}
	}
	return dir
}

func (f Files) licences(i *Image) {
	for name, text := range f {
		recipe := path.Base(path.Dir(name))
		if path.Base(name) == "latest" && slices.ContainsFunc(i.Packages, func(p Package) bool { return p.Recipe == recipe }) {
			if l := strings.Trim(fields(text)["LICENSE"], `"`); l != "" {
				i.Licences[recipe] = l
			}
		}
	}
}

func firstQuoted(s string) string {
	if parts := strings.Split(s, `"`); len(parts) > 1 {
		return parts[1]
	}
	return ""
}

// fields reads lines of "name: value" or "name = value".
func fields(text string) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(text) {
		at := strings.IndexAny(line, ":=")
		if at > 0 {
			out[strings.TrimSpace(line[:at])] = strings.TrimSpace(line[at+1:])
		}
	}
	return out
}

func number(s string) float64 {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return n
}

func whole(s string) int64 { return int64(number(s)) }

// seconds is an epoch time in seconds as milliseconds; zero when it is missing.
func seconds(s string) int64 { return int64(number(s) * 1000) }
