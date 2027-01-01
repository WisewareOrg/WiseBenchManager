package records

import (
	"cmp"
	"reflect"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// leads are the tasks that lead to an output which a build cache can hold, and caches those that make one: Yocto lists them
// in SSTATETASKS.
var (
	leads  = []string{"fetch", "unpack", "patch", "configure", "compile", "install"}
	caches = []string{
		"collect_packagedata", "create_image_sbom_spdx", "create_image_spdx", "create_package_spdx", "create_rootfs_spdx",
		"create_runtime_spdx", "create_spdx", "deploy", "deploy_archives", "deploy_source_date_epoch", "gcc_stash_builddir",
		"image_complete", "image_qa", "locked_sigs", "package", "package_qa", "package_write_deb", "package_write_ipk",
		"package_write_rpm", "packagedata", "populate_lic", "populate_sdk", "populate_sdk_ext", "populate_sysroot", "recipe_qa",
		"sign_images", "stash_locale",
	}
	makes = slices.Concat(leads, caches)
)

// Signature is what a task was made from. Hash is BitBake's own of all of that, and Out its unified one, which stays when
// the output is the same as before. Inputs has a digest of each variable and file, and Needs the tasks whose output it takes.
type Signature struct {
	Hash   string            `json:"hash"`
	Out    string            `json:"out"`
	Needs  []Task            `json:"needs"`
	Inputs map[string]string `json:"inputs"`
}

// Signatures are those of the tasks of a build; nil when they were not recorded.
type Signatures map[Task]Signature

// Signatures are those that a run kept of a build; nil when it kept none. Damaged ones give an error.
func (f Files) Signatures() (Signatures, error) { return f.distilled().Tasks, nil }

// Graph is what the pieces of software need of each other.
func (s Signatures) Graph() boundary.Graph {
	if s == nil {
		return boundary.Graph{}
	}
	out := boundary.Graph{Software: []string{}, Needs: [][]int{}}
	places := map[string]int{}
	for t, of := range s {
		places[t.Software] = 0
		for _, need := range of.Needs {
			places[need.Software] = 0
		}
	}
	for name := range places {
		out.Software = append(out.Software, name)
	}
	slices.Sort(out.Software)
	for i, name := range out.Software {
		places[name] = i
	}
	known := map[[2]int]bool{}
	for t, of := range s {
		for _, need := range of.Needs {
			pair := [2]int{places[t.Software], places[need.Software]}
			if t.Software != need.Software && !known[pair] {
				known[pair] = true
				out.Needs = append(out.Needs, pair[:])
			}
		}
	}
	slices.SortFunc(out.Needs, slices.Compare)
	return out
}

// Has says whether there are signatures of a piece of software.
func (s Signatures) Has(software string) bool {
	for t := range s {
		if t.Software == software {
			return true
		}
	}
	return false
}

// rebuilt is what the calls made again, the longest first, with the time of its steps. Without a call it is empty, and it is
// nil where the calls are, since the log does not show such a build.
func rebuilt(calls []*bitbake.Call, steps []boundary.BuildStep) []boundary.Rebuilt {
	if calls == nil {
		return nil
	}
	took := map[string]int64{}
	for _, s := range steps {
		if !strings.HasSuffix(s.Step, "_setscene") {
			took[s.Software] += s.Ms
		}
	}
	out := []boundary.Rebuilt{}
	for _, t := range tasks(calls) {
		if !slices.Contains(makes, t.Step) || slices.ContainsFunc(out, func(r boundary.Rebuilt) bool { return r.Software == t.Software }) {
			continue
		}
		piece := boundary.Rebuilt{Software: t.Software}
		if steps != nil {
			piece.Ms = new(took[t.Software])
		}
		out = append(out, piece)
	}
	slices.SortFunc(out, func(a, b boundary.Rebuilt) int {
		return cmp.Or(cmp.Compare(took[b.Software], took[a.Software]), cmp.Compare(a.Software, b.Software))
	})
	return out
}

// outputs are those that the calls made again and that a build cache can hold, by name, also where the step failed. Like what
// was made again they are empty without a call, and nil where the calls are.
func outputs(calls []*bitbake.Call) []boundary.Output {
	if calls == nil {
		return nil
	}
	out := []boundary.Output{}
	for _, t := range tasks(calls) {
		if slices.Contains(caches, t.Step) && !slices.Contains(out, boundary.Output(t)) {
			out = append(out, boundary.Output(t))
		}
	}
	slices.SortFunc(out, func(a, b boundary.Output) int {
		return cmp.Or(cmp.Compare(a.Software, b.Software), cmp.Compare(a.Step, b.Step))
	})
	return out
}

// tasks are those that the calls started, but for those that take an output from the caches.
func tasks(calls []*bitbake.Call) []Task {
	var out []Task
	for _, c := range calls {
		for _, t := range slices.Concat(c.Ran, c.Running) {
			if !strings.HasSuffix(t.Name, "_setscene") {
				out = append(out, Task{Software: t.Recipe, Step: t.Name})
			}
		}
	}
	return out
}

// Unmade says whether a build that did not pass may have left a piece of software unmade. It did not when it finished every
// output of the piece that the build now made again, or took it from the caches. Where the build now came to no output of the
// piece, nothing tells.
func Unmade(state boundary.PartState, did, now boundary.BuildDetail, software string) bool {
	if state == boundary.PartStatePassed {
		return false
	}
	again := 0
	for _, o := range now.Outputs {
		if o.Software != software {
			continue
		}
		again++
		if !slices.ContainsFunc(did.Steps, func(s boundary.BuildStep) bool {
			return s.Software == software && strings.TrimSuffix(s.Step, "_setscene") == o.Step && s.State == boundary.StepStatePassed
		}) {
			return true
		}
	}
	return again == 0
}

// Explain gives what a build made again, with every change that set each piece off. Before gives the signatures of the build
// that a piece is compared with, which are nil when there is none. A piece that is explained already stays as it is.
func Explain(of boundary.BuildDetail, calls []*bitbake.Call, now Signatures, before func(software string) Signatures) []boundary.Rebuilt {
	steps := tasks(calls)
	// Most pieces are compared with the same build, and then share what was found out about its tasks.
	known := map[uintptr]map[Task][]string{}
	out := slices.Clone(of.Rebuilt)
	for i := range out {
		r := &out[i]
		if r.Causes != nil {
			continue
		}
		was := before(r.Software)
		build := reflect.ValueOf(was).Pointer()
		if known[build] == nil {
			known[build] = map[Task][]string{}
		}
		s := search{now: now, was: was, seen: map[Task]bool{}, inputs: known[build]}
		for _, t := range steps {
			if t.Software == r.Software {
				s.follow(t)
			}
		}
		slices.SortFunc(s.causes, func(a, b boundary.Cause) int {
			return cmp.Or(cmp.Compare(a.Software, b.Software), cmp.Compare(a.Step, b.Step))
		})
		r.Causes = s.causes
		if !s.changed && slices.ContainsFunc(of.Outputs, func(o boundary.Output) bool { return o.Software == r.Software }) {
			r.Causes, r.NotHeld = []boundary.Cause{}, true
		}
	}
	return out
}

// search looks for the changes behind a task, between two builds.
type search struct {
	now, was Signatures
	seen     map[Task]bool
	// inputs are the changed inputs of each task that was looked at, also for another piece.
	inputs map[Task][]string
	// changed says that a task changed, or that one of the builds does not tell of it.
	changed bool
	causes  []boundary.Cause
}

func (s *search) follow(t Task) {
	if s.seen[t] {
		return
	}
	s.seen[t] = true
	now, here := s.now[t]
	was, there := s.was[t]
	if here && there && now.Hash == was.Hash {
		return
	}
	s.changed = true
	if !here || !there {
		return
	}
	if _, looked := s.inputs[t]; !looked {
		s.inputs[t] = differing(now, was)
	}
	if inputs := s.inputs[t]; len(inputs) > 0 {
		s.causes = append(s.causes, boundary.Cause{Software: t.Software, Step: t.Step, Inputs: inputs})
	}
	for _, need := range now.Needs {
		if s.now[need].Out != s.was[need].Out {
			s.follow(need)
		}
	}
}

// differing are the names of a task's own inputs that were added, went or changed, where `dependencies` stands for the tasks
// it needs.
func differing(now, was Signature) []string {
	var out []string
	for name, digest := range now.Inputs {
		if before, there := was.Inputs[name]; !there || before != digest {
			out = append(out, name)
		}
	}
	for name := range was.Inputs {
		if _, there := now.Inputs[name]; !there {
			out = append(out, name)
		}
	}
	lacks := func(needs, among []Task) bool {
		return slices.ContainsFunc(needs, func(t Task) bool { return !slices.Contains(among, t) })
	}
	if lacks(now.Needs, was.Needs) || lacks(was.Needs, now.Needs) {
		out = append(out, "dependencies")
	}
	slices.Sort(out)
	return out
}
