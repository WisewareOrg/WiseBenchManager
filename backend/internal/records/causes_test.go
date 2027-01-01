package records

import (
	"encoding/json"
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
	byName, out := map[string]task{}, map[string]map[string]any{}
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
		out[full(name)] = map[string]any{"hash": hash, "out": result, "needs": needs, "inputs": inputs}
		return result
	}
	for name := range byName {
		gives(name)
	}
	text, err := json.Marshal(map[string]any{"v": 1, "tasks": out})
	if err != nil {
		t.Fatal(err)
	}
	return kept(t, map[string]string{"build.json": string(text)}).Signatures()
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

			got := Explain(did, calls, c.now, func(software string) Signatures {
				asked = append(asked, software)
				return c.before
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
	leading := strings.Fields("fetch unpack patch configure compile install")
	outputs := strings.Fields(`package packagedata package_qa package_write_ipk package_write_deb package_write_rpm populate_sysroot populate_lic recipe_qa
		deploy deploy_archives deploy_source_date_epoch image_complete image_qa sign_images populate_sdk populate_sdk_ext
		create_spdx create_runtime_spdx create_package_spdx create_rootfs_spdx create_image_spdx create_image_sbom_spdx`)
	for _, step := range slices.Concat(leading, outputs) {
		got := Detail(lasted(at(0), at(20)), []*bitbake.Call{ran("lib:" + step)}, nil)

		if len(got.Rebuilt) != 1 {
			t.Errorf("%s: made again %+v, want lib", step, got.Rebuilt)
		}
		want := []boundary.Output{}
		if slices.Contains(outputs, step) {
			want = append(want, boundary.Output{Software: "lib", Step: step})
		}
		same(t, "outputs made again by "+step, got.Outputs, want)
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
		"nothing in it": {signed(t, nil), []string{}},
		"no record":     {nil, nil},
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

func TestARecordOfSignaturesThatIsDamaged(t *testing.T) {
	const good = `{"v": 1, "tasks": {"cake:do_compile": {"hash": "1", "out": "2", "needs": [], "inputs": {}}}}`
	same(t, "signatures that are whole", slices.Collect(maps.Keys(kept(t, map[string]string{"build.json": good}).Signatures())), []Task{{Software: "cake", Step: "compile"}})
	for name, text := range map[string]string{
		"of a later kind": strings.Replace(good, `"v": 1`, `"v": 2`, 1), "broken off": good[:len(good)/2], "without the steps": `{"v": 1}`,
		"with a name that is none": strings.Replace(good, "cake:do_compile", "cake", 1),
	} {
		if got := kept(t, map[string]string{"build.json": text}).Signatures(); got != nil {
			t.Errorf("%s: %v, want none", name, got)
		}
	}
	if got := (Files)(nil).Signatures(); got != nil {
		t.Errorf("without a file: %v, want none", got)
	}
}
