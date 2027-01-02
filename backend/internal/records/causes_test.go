package records

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// task is a step of a piece of software as a build recorded it, `cake:compile`: the steps it needs, and what else it is
// made from, each with its content, `SRC_URI=1`.
type task struct{ name, needs, inputs string }

// signed are the signatures of some tasks, as BitBake makes them: the hash of a task comes from its inputs and from what the
// tasks it needs gave. The result of a task is its hash, unless same says what it gave.
func signed(t *testing.T, same map[string]string, tasks ...task) Signatures {
	t.Helper()
	byName, files := map[string]task{}, map[string]mock.Signature{}
	for _, x := range tasks {
		byName[x.name] = x
	}
	full := func(name string) string { return strings.Replace(name, ":", ":do_", 1) }
	var gives func(name string) string
	gives = func(name string) string {
		x, known := byName[name]
		if !known {
			return "unknown"
		}
		inputs, needs := map[string]string{}, []string{}
		for _, input := range strings.Fields(x.inputs) {
			of, content, _ := strings.Cut(input, "=")
			inputs[of] = content
		}
		hash := fmt.Sprint(slices.Sorted(slices.Values(strings.Fields(x.inputs))))
		for _, need := range slices.Sorted(slices.Values(strings.Fields(x.needs))) {
			needs = append(needs, full(need))
			hash += "(" + need + gives(need) + ")"
		}
		result := hash
		if given, fixed := same[name]; fixed {
			result = given
		}
		software, step, _ := strings.Cut(name, ":")
		files[mock.Stamp(software, step)] = mock.Signature{Task: "do_" + step, Hash: hash, Out: result, Needs: needs, Variables: inputs}
		return result
	}
	for name := range byName {
		gives(name)
	}
	out, err := kept(t, mock.Signed(files)).Signatures()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// ran is a call of BitBake that carried out some steps in turn, each for a second.
func ran(steps ...string) *bitbake.Call {
	o := mock.Output{}
	o.At(0, "Loading cache...done.")
	for i, step := range steps {
		software, name, _ := strings.Cut(step, ":")
		o.Task(software+"-1-r0", name, i+1, i+2, "Succeeded")
	}
	return bitbake.Read(o)
}

func because(of boundary.Rebuilt) string {
	var all []string
	for _, c := range of.Causes {
		all = append(all, fmt.Sprintf("%s %s: %s", c.Software, c.Step, strings.Join(c.Inputs, " ")))
	}
	if of.NotHeld {
		all = append(all, "gone from the caches")
	}
	if of.Causes == nil {
		all = append(all, "not known")
	}
	return strings.Join(all, ", ")
}

// bakery is a cake made from flour and milk, and flour made from wheat. Each can be changed.
func bakery(change map[string]string) []task {
	out := []task{
		{"wheat:fetch", "", "SRC_URI=1"},
		{"wheat:compile", "wheat:fetch", "do_compile=1"},
		{"flour:compile", "wheat:compile", "do_compile=1"},
		{"milk:compile", "", "do_compile=1 CFLAGS=1"},
		{"cake:configure", "", "do_configure=1"},
		{"cake:compile", "cake:configure flour:compile milk:compile", "do_compile=1 CFLAGS=1"},
		{"cake:package", "cake:compile", "do_package=1"},
		{"plate:compile", "", "do_compile=1"},
	}
	for i := range out {
		if inputs, changed := change[out[i].name]; changed {
			out[i].inputs = inputs
		}
	}
	return out
}

func TestWhyACakeWasMadeAgain(t *testing.T) {
	type changes = map[string]string
	all := []string{"cake:configure", "cake:compile", "cake:package"}
	before := signed(t, nil, bakery(nil)...)
	needing := func(needs string) []task {
		out := bakery(nil)
		out[5].needs = needs
		return out
	}
	for name, c := range map[string]struct {
		before, now Signatures
		steps       []string
		want        string
	}{
		"it changed itself":                  {before, signed(t, nil, bakery(changes{"cake:compile": "do_compile=1 CFLAGS=2"})...), all, "cake compile: CFLAGS"},
		"several of its own inputs changed":  {before, signed(t, nil, bakery(changes{"cake:compile": "do_compile=2 TASTE=1"})...), all, "cake compile: CFLAGS TASTE do_compile"},
		"two of its own steps changed":       {before, signed(t, nil, bakery(changes{"cake:configure": "do_configure=2", "cake:package": "do_package=2"})...), all, "cake configure: do_configure, cake package: do_package"},
		"what it is made from changed":       {before, signed(t, nil, bakery(changes{"milk:compile": "do_compile=1 CFLAGS=2"})...), all, "milk compile: CFLAGS"},
		"something three steps back changed": {before, signed(t, nil, bakery(changes{"wheat:fetch": "SRC_URI=2"})...), all, "wheat fetch: SRC_URI"},
		"three of these at once": {before, signed(t, nil, bakery(changes{"cake:compile": "do_compile=1 CFLAGS=2", "milk:compile": "do_compile=2 CFLAGS=1", "wheat:fetch": "SRC_URI=2"})...), all,
			"cake compile: CFLAGS, milk compile: do_compile, wheat fetch: SRC_URI"},
		"a change along the way to another": {before, signed(t, nil, bakery(changes{"flour:compile": "do_compile=2", "wheat:fetch": "SRC_URI=2"})...), all,
			"flour compile: do_compile, wheat fetch: SRC_URI"},
		"something changed that it is not made from": {before, signed(t, nil, bakery(changes{"plate:compile": "do_compile=2"})...), all, "gone from the caches"},
		"it needs one thing more": {before, signed(t, nil, append(needing("cake:configure flour:compile milk:compile sugar:compile"), task{"sugar:compile", "", "do_compile=1"})...), all,
			"cake compile: dependencies"},
		"it needs one thing less": {before, signed(t, nil, needing("cake:configure flour:compile")...), all, "cake compile: dependencies"},
		"it needs something else, and what it kept changed": {before, signed(t, nil, func() []task {
			out := needing("cake:configure flour:compile")
			out[2].inputs = "do_compile=2"
			return out
		}()...), all, "cake compile: dependencies, flour compile: do_compile"},
		"nothing changed, and it made an output again":        {before, signed(t, nil, bakery(nil)...), all, "gone from the caches"},
		"nothing changed, and it only came near to an output": {before, signed(t, nil, bakery(nil)...), all[:2], "not known"},
		"what it is made from changed, and came out the same": {signed(t, changes{"milk:compile": "whole"}, bakery(nil)...),
			signed(t, changes{"milk:compile": "whole"}, bakery(changes{"milk:compile": "do_compile=2"})...), all, "gone from the caches"},
		"what it is made from came out otherwise, though nothing changed": {signed(t, changes{"milk:compile": "whole"}, bakery(nil)...),
			signed(t, changes{"milk:compile": "sour"}, bakery(nil)...), all, "not known"},
		"this build kept no record":            {before, nil, all, "not known"},
		"no build before it kept a record":     {nil, before, all, "not known"},
		"the record before it did not know it": {signed(t, nil, task{"plate:compile", "", "do_compile=1"}), before, all, "not known"},
	} {
		t.Run(name, func(t *testing.T) {
			asked := []string{}
			calls := []*bitbake.Call{ran(c.steps...)}
			did := Detail(lasted(at(0), at(20)), calls, nil)
			took := int64(len(c.steps)) * 1000

			got := Explain(did, calls, c.now, func(software string) (int, Signatures) {
				asked = append(asked, software)
				return 0, c.before
			})

			if len(got) != 1 || got[0].Software != "cake" || got[0].Ms == nil || *got[0].Ms != took {
				t.Fatalf("made again: %+v, want the cake alone, which took %d ms", got, took)
			}
			same(t, "why", because(got[0]), c.want)
			for _, software := range asked {
				same(t, "software that an earlier build is looked for", software, "cake")
			}
		})
	}
}

func TestTwoPiecesAreEachComparedWithABuildOfTheirOwn(t *testing.T) {
	of := func(flour string) Signatures {
		return signed(t, nil, task{"flour:compile", "", flour}, task{"bread:package", "flour:compile", ""}, task{"cake:package", "flour:compile", ""})
	}
	before := []Signatures{of("CFLAGS=1 SRC_URI=2"), of("CFLAGS=2 SRC_URI=1")}
	calls := []*bitbake.Call{ran("bread:package", "cake:package")}

	got := Explain(Detail(lasted(at(0), at(20)), calls, nil), calls, of("CFLAGS=2 SRC_URI=2"), func(software string) (int, Signatures) {
		build := slices.Index([]string{"bread", "cake"}, software)
		return build, before[build]
	})

	why := map[string]string{}
	for _, r := range got {
		why[r.Software] = because(r)
	}
	same(t, "why each was made again", why, map[string]string{"bread": "flour compile: CFLAGS", "cake": "flour compile: SRC_URI"})
}

func TestWhatABuildLeftUnmade(t *testing.T) {
	// steps are those of a build in turn, each with how it ended.
	steps := func(text string) []boundary.BuildStep {
		out := []boundary.BuildStep{}
		for step := range strings.SplitSeq(text, ", ") {
			words := strings.Fields(step)
			out = append(out, boundary.BuildStep{Software: words[0], Step: words[1], State: boundary.StepState(words[2])})
		}
		return out
	}
	const passed, failed, stopped = boundary.PartStatePassed, boundary.PartStateFailed, boundary.PartStateStopped
	const both = "cake package passed, cake populate_sysroot passed"
	now := boundary.BuildDetail{Outputs: []boundary.Output{
		{Software: "cake", Step: "package"}, {Software: "cake", Step: "populate_sysroot"}, {Software: "plate", Step: "package"},
	}}
	early := boundary.BuildDetail{Outputs: []boundary.Output{{Software: "plate", Step: "package"}}}
	for name, c := range map[string]struct {
		state boundary.PartState
		did   []boundary.BuildStep
		now   boundary.BuildDetail
		want  bool
	}{
		"it passed, and never came to the cake":               {passed, steps("plate package passed"), now, false},
		"it failed, and never came to the cake":               {failed, steps("plate package failed"), now, true},
		"it was stopped, and never came to the cake":          {stopped, steps("plate package stopped"), now, true},
		"it finished both":                                    {failed, steps(both + ", plate package failed"), now, false},
		"it finished one and failed at the other":             {failed, steps("cake package passed, cake populate_sysroot failed"), now, true},
		"it finished one and was stopped at the other":        {stopped, steps("cake package passed, cake populate_sysroot stopped"), now, true},
		"it took one from the caches and finished the other":  {failed, steps("cake package_setscene passed, cake populate_sysroot passed, plate package failed"), now, false},
		"it took both from the caches":                        {stopped, steps("cake package_setscene passed, cake populate_sysroot_setscene passed"), now, false},
		"it finished only another output of the cake":         {failed, steps("cake deploy passed, plate package failed"), now, true},
		"it finished both of something else":                  {failed, steps("bread package passed, bread populate_sysroot passed"), now, true},
		"the times of its steps are not known":                {failed, nil, now, true},
		"this build fails before it comes to an output of it": {failed, steps(both + ", plate package failed"), early, true},
	} {
		if got := Unmade(c.state, boundary.BuildDetail{Steps: c.did}, c.now, "cake"); got != c.want {
			t.Errorf("%s: left the cake unmade: %t, want %t", name, got, c.want)
		}
	}
}

func TestWhatABuildMadeAgain(t *testing.T) {
	output := func(at func(o *mock.Output)) *bitbake.Call {
		o := mock.Output{}
		o.At(0, "Loading cache...done.")
		at(&o)
		return bitbake.Read(o)
	}
	first := output(func(o *mock.Output) {
		o.Task("slow-1-r0", "fetch", 1, 2, "Succeeded")
		o.Task("slow-1-r0", "compile", 2, 50, "Succeeded")
		o.Task("slow-1-r0", "package_setscene", 50, 60, "Succeeded")
		o.Task("failed-1-r0", "compile", 2, 12, "Failed")
		o.Task("packed-1-r0", "package_write_ipk", 2, 3, "Succeeded")
		o.Task("restored-1-r0", "populate_sysroot_setscene", 2, 9, "Succeeded")
		o.Task("restored-1-r0", "prepare_recipe_sysroot", 9, 10, "Succeeded")
		o.Task("image-1-r0", "rootfs", 9, 90, "Succeeded")
		o.Task("vex-1-r0", "generate_vex", 9, 10, "Succeeded")
	})
	second := output(func(o *mock.Output) {
		o.Task("packed-1-r0", "rootfs", 101, 103, "Succeeded")
		o.Task("also-1-r0", "install", 101, 104, "Succeeded")
		o.At(105, "NOTE: recipe cut-1-r0: task do_unpack: Started")
	})
	untimed := output(func(o *mock.Output) {
		o.Task("lib-1-r0", "compile", 1, 2, "Succeeded")
		for i := range *o {
			(*o)[i].At = 0
		}
	})
	together := output(func(o *mock.Output) {
		o.Task("lib-1-r0", "package_write_ipk", 1, 11, "Succeeded")
		o.Task("lib-1-r0", "populate_sysroot", 1, 11, "Succeeded")
	})
	for name, c := range map[string]struct {
		calls []*bitbake.Call
		want  []string
	}{
		"in two calls":                           {[]*bitbake.Call{first, second}, []string{"cut 95 s", "slow 49 s", "failed 10 s", "also 3 s", "packed 3 s"}},
		"in a log without times":                 {[]*bitbake.Call{untimed}, []string{"lib -"}},
		"in two steps at the same time":          {[]*bitbake.Call{together}, []string{"lib 20 s"}},
		"nothing":                                {[]*bitbake.Call{ran("vex:generate_vex")}, []string{}},
		"BitBake had nothing to do":              {[]*bitbake.Call{ran()}, []string{}},
		"it broke down before it called BitBake": {[]*bitbake.Call{}, []string{}},
		"the log does not show the build":        {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			list := Detail(lasted(at(0), at(200)), c.calls, nil).Rebuilt

			var got []string
			if list != nil {
				got = []string{}
			}
			for _, r := range list {
				took := "-"
				if r.Ms != nil {
					took = fmt.Sprintf("%d s", *r.Ms/1000)
				}
				got = append(got, r.Software+" "+took)
				same(t, "why "+r.Software+" was made again, before that is worked out", because(r), "not known")
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("made again:\n got %#v\nwant %#v", got, c.want)
			}
		})
	}
}

func TestEveryStepThatTheCachesCanHoldMakesSoftwareAgain(t *testing.T) {
	for _, step := range append([]string{"build"}, makes...) {
		again, outputs := []string{"lib"}, []boundary.Output{}
		if step == "build" {
			again = nil
		}
		if slices.Contains(caches, step) {
			outputs = append(outputs, boundary.Output{Software: "lib", Step: step})
		}

		got := Detail(lasted(at(0), at(20)), []*bitbake.Call{ran("lib:" + step)}, nil)

		var made []string
		for _, r := range got.Rebuilt {
			made = append(made, r.Software)
		}
		same(t, "software made again by "+step, made, again)
		same(t, "outputs made again by "+step, got.Outputs, outputs)
	}
}

func TestTheDependenciesBetweenTheSoftwareOfABuild(t *testing.T) {
	for name, c := range map[string]struct {
		of   Signatures
		want []string
	}{
		"on nothing, on one, through several and one that two share": {
			signed(t, nil, append(bakery(nil), task{"bread:compile", "flour:compile", ""}, task{"bread:package", "flour:compile bread:compile", ""})...),
			[]string{"bread: flour", "cake: flour milk", "flour: wheat", "milk:", "plate:", "wheat:"},
		},
		"on something that recorded no step of its own": {signed(t, nil, task{"cake:compile", "egg:compile", ""}), []string{"cake: egg", "egg:"}},
		"no record": {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			graph := c.of.Graph()

			var got []string
			if graph.Software != nil && graph.Needs != nil {
				got = []string{}
				needs := map[int][]string{}
				for _, pair := range graph.Needs {
					needs[pair[0]] = append(needs[pair[0]], graph.Software[pair[1]])
				}
				for i, software := range graph.Software {
					got = append(got, strings.TrimSpace(software+": "+strings.Join(needs[i], " ")))
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("dependencies:\n got %#v\nwant %#v", got, c.want)
			}
			same(t, "whether both lists are null", []bool{graph.Software == nil, graph.Needs == nil}, []bool{c.of == nil, c.of == nil})
		})
	}
}

func TestTheSignaturesOfABuild(t *testing.T) {
	type digests = map[string]string
	// The digests are the first 8 digits that `printf '"thick"' | sha256sum` gives, with the quotes of JSON.
	const thick, thin, abc, tainted = "957d2abf", "a33d36a7", "6cc43f85", "c99e9abd"
	cake := Task{Software: "cake", Step: "compile"}
	// compiled is the cake with one thing about it changed.
	compiled := func(change func(s *mock.Signature)) map[string]string {
		s := mock.Signature{Task: "do_compile", Hash: "h1", Out: "o1", Needs: []string{"flour:do_package"},
			Variables: map[string]string{"CFLAGS": "thick"}, Files: [][2]string{{"fix.patch", "abc"}}}
		change(&s)
		return mock.Signed(map[string]mock.Signature{mock.Stamp("cake", "compile"): s, mock.Stamp("flour", "package"): {
			Task: "do_package", Hash: "h2", Out: "o2", Needs: []string{"wheat:do_fetch"}, Variables: map[string]string{"CFLAGS": "thin"}}})
	}
	for name, c := range map[string]struct {
		change func(s *mock.Signature)
		inputs digests
	}{
		"as it is":           {func(*mock.Signature) {}, digests{"CFLAGS": thick, "fix.patch": abc}},
		"a variable changed": {func(s *mock.Signature) { s.Variables["CFLAGS"] = "thin" }, digests{"CFLAGS": thin, "fix.patch": abc}},
		"a file changed":     {func(s *mock.Signature) { s.Files[0][1] = "thin" }, digests{"CFLAGS": thick, "fix.patch": thin}},
		"it was tainted":     {func(s *mock.Signature) { s.Taint = "nostamp:1" }, digests{"CFLAGS": thick, "fix.patch": abc, "taint": tainted}},
	} {
		got, err := kept(t, compiled(c.change)).Signatures()

		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		same(t, name, got, Signatures{
			cake:                                 {Hash: "h1", Out: "o1", Needs: []Task{{Software: "flour", Step: "package"}}, Inputs: c.inputs},
			{Software: "flour", Step: "package"}: {Hash: "h2", Out: "o2", Needs: []Task{{Software: "wheat", Step: "fetch"}}, Inputs: digests{"CFLAGS": thin}},
		})
	}
}

func TestTwoFilesOfOneNameAreOneInput(t *testing.T) {
	// digest is that of the two files together, which are all that the cake is made from.
	digest := func(first, second string) string {
		got, err := kept(t, mock.Signed(map[string]mock.Signature{mock.Stamp("cake", "fetch"): {
			Task: "do_fetch", Hash: "h", Files: [][2]string{{"defconfig", first}, {"defconfig", second}},
		}})).Signatures()
		if err != nil {
			t.Fatal(err)
		}
		inputs := got[Task{Software: "cake", Step: "fetch"}].Inputs
		if len(inputs) != 1 || inputs["defconfig"] == "" {
			t.Fatalf("inputs %v, want the one file name", inputs)
		}
		return inputs["defconfig"]
	}

	before := digest("a", "b")

	same(t, "digest of the same two in another order", digest("b", "a"), before)
	if digest("a", "c") == before || digest("c", "b") == before {
		t.Error("the digest stays although one of the two files changed")
	}
}

func TestTheSourceThatTheCompilersShare(t *testing.T) {
	got, err := kept(t, mock.Signed(map[string]mock.Signature{"tmp/stamps/work-shared/gcc-13.5.0-r0.do_fetch.sigdata": {Task: "do_fetch", Hash: "h"}})).Signatures()

	if err != nil {
		t.Fatal(err)
	}
	same(t, "tasks", slices.Collect(maps.Keys(got)), []Task{{Software: "gcc-source-13.5.0", Step: "fetch"}})
}

func TestSignaturesThatAreNotRecorded(t *testing.T) {
	cake, flour := mock.Stamp("cake", "compile"), mock.Stamp("flour", "compile")
	compiled := mock.Signature{Task: "do_compile", Hash: "h"}
	// both are the files of two tasks, with some more or others in their place.
	both := func(more map[string]mock.Signature) map[string]string {
		files := map[string]mock.Signature{cake: compiled, flour: compiled}
		maps.Copy(files, more)
		return mock.Signed(files)
	}
	// with is those files with one of them changed.
	with := func(file string, change func(text string) string) map[string]string {
		out := both(nil)
		out[file] = change(out[file])
		return out
	}
	without := func(file string) map[string]string {
		out := both(nil)
		delete(out, file)
		return out
	}
	const paths, bodies = "signatures.txt", "signatures.zst"
	// again are signatures packed in a window of their own.
	again := func(window int) map[string]string {
		body := `{"task":"do_compile","taskhash":"h","unihash":"o","varvals":{},"file_checksum_values":[],"runtaskdeps":[]}`
		return map[string]string{paths: cake + ".1\n", bodies: mock.Squeezed(body, window)}
	}
	for name, files := range map[string]map[string]string{"two tasks": both(nil), "a window of 32 MB": again(32 << 20)} {
		if got, err := kept(t, files).Signatures(); err != nil || len(got) == 0 {
			t.Errorf("%s: %v, %v, want that they are read", name, got, err)
		}
	}
	for name, files := range map[string]map[string]string{"neither file": {"readme": "x"}, "nothing in either": mock.Signed(nil)} {
		if got, err := kept(t, files).Signatures(); got != nil || err != nil {
			t.Errorf("%s: %v, %v, want none and nothing wrong", name, got, err)
		}
	}
	for name, files := range map[string]map[string]string{
		"the paths alone":             without(bodies),
		"the signatures alone":        without(paths),
		"a path too many":             with(paths, func(text string) string { return text + mock.Stamp("plate", "compile") + ".1\n" }),
		"a signature too many":        with(paths, func(text string) string { return text[:strings.Index(text, "\n")+1] }),
		"a path of another step":      both(map[string]mock.Signature{cake: {Task: "do_package", Hash: "h"}}),
		"another shared source":       both(map[string]mock.Signature{"tmp/stamps/work-shared/llvm-18.1-r0.do_compile.sigdata": compiled}),
		"one task twice":              both(map[string]mock.Signature{strings.Replace(cake, "1.0", "1.1", 1): compiled}),
		"one without its hash":        both(map[string]mock.Signature{flour: {Task: "do_compile"}}),
		"one that needs no task":      both(map[string]mock.Signature{flour: {Task: "do_compile", Hash: "h", Needs: []string{"sugar"}}}),
		"they break off":              with(bodies, func(text string) string { return text[:len(text)/2] }),
		"a window of more than 32 MB": again(64 << 20),
	} {
		if got, err := kept(t, files).Signatures(); got != nil || err == nil {
			t.Errorf("%s: %v, %v, want none and an error", name, got, err)
		}
	}
}
