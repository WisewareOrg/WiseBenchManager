package mock

import (
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

// Start is when the build of an Output begins.
var Start = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// Output is what a step printed.
type Output []console.Line

// At adds lines at a time given in seconds from the start.
func (o *Output) At(second int, lines ...string) {
	for _, l := range lines {
		*o = append(*o, console.Line{At: console.Time(Start.Add(time.Duration(second) * time.Second).UnixMilli()), Text: l})
	}
}

// Task adds the two lines of a task: its start, and how it ended.
func (o *Output) Task(pf, name string, from, to int, end string) {
	o.At(from, "NOTE: recipe "+pf+": task do_"+name+": Started")
	o.At(to, "NOTE: recipe "+pf+": task do_"+name+": "+end)
}

// KernelBuild is a build that restored a tool, compiled a kernel, packaged a library again and made an image.
func KernelBuild() Output {
	o := Output{}
	o.At(0, "+ just build", "WARNING: Host distribution is not known")
	o.At(10, "2030-01-02 03:04:15 - INFO     - Loading cache...done.", "", "Build Configuration:",
		`BB_VERSION           = "2.8.1"`, `MACHINE              = "board-64"`, "meta                 ", "meta-poky",
		`meta-yocto-bsp       = "main:111"`, `meta-ours            = "HEAD:222"`, `meta-local           = "<unknown>:<unknown>"`, "",
		"Initialising tasks...Sstate summary: Wanted 9 Local 5 Mirrors 1 Missed 3 Current 7 (66% match, 81% complete)")
	o.At(20,
		"NOTE: Running setscene task 1 of 9 (virtual:native:/w/poky/meta/recipes-devtools/tool/tool_1.0.bb:do_package_setscene)",
		"NOTE: Running task 2 of 9 (/w/meta-ours/recipes-kernel/linux/linux-board_6.1.bb:do_compile)",
		"NOTE: Running task 3 of 9 (/w/poky/meta/recipes-core/lib/lib_2-3.bb:do_package)",
		"NOTE: Running noexec task 4 of 9 (/w/poky/meta/recipes-core/images/image.bb:do_rootfs)")
	o.Task("tool-native-1.0-r0", "package_setscene", 20, 30, "Succeeded")
	o.Task("linux-board-1_6.1+git-r0", "compile", 30, 90, "Succeeded")
	o.Task("lib-2-3-r1", "package", 30, 40, "Succeeded")
	o.Task("image-1.0-r0", "rootfs", 90, 100, "Succeeded")
	o.At(100, "WARNING: lib-2-3-r1 do_package: odd file", "WARNING: lib-2-3-r1 do_package: odd file",
		"NOTE: Tasks Summary: Attempted 9 tasks of which 5 didn't need to be rerun and all succeeded.")
	o.At(110, "NOTE: Writing buildhistory took: 1 seconds")
	o.At(200, "copying the image")
	return o
}

// Bitbake is the output of a BitBake call that compiles the kernel; one that goes on stops in the middle of it.
func Bitbake(over bool) []string {
	out := []string{
		"+ bitbake orchard-image", "Loading cache...done.", "Build Configuration:", `BB_VERSION           = "2.8.1"`, `MACHINE              = "apple"`,
		`meta                 = "main:1111111"`, `meta-orchard         = "HEAD:` + Commit + `"`, "",
		"Parsing of 9 .bb files complete (8 cached, 1 parsed). 9 targets, 0 skipped, 0 masked, 0 errors.",
		"Sstate summary: Wanted 4 Local 2 Mirrors 1 Missed 1 Current 0 (75% match, 75% complete)",
		"NOTE: Running setscene task 1 of 3 (/w/meta/recipes-core/lib/lib_1.0.bb:do_package_setscene)",
		"NOTE: recipe lib-1.0-r0: task do_package_setscene: Started",
		"NOTE: recipe lib-1.0-r0: task do_package_setscene: Succeeded",
		"NOTE: Running task 2 of 4 (/w/meta-orchard/recipes-kernel/kernel/kernel_6.1.bb:do_compile)",
		"NOTE: recipe kernel-6.1-r0: task do_compile: Started",
		"WARNING: the oven is <hot>",
	}
	if !over {
		return out
	}
	return append(out, "NOTE: recipe kernel-6.1-r0: task do_compile: Succeeded",
		"NOTE: Tasks Summary: Attempted 4 tasks of which 3 didn't need to be rerun and all succeeded.")
}
