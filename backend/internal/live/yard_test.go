package live_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// doing has a line for each machine: its state, the reason in quotes, and each run and part that is on it.
func (h *reader) doing() []string {
	h.t.Helper()
	var out []string
	for _, m := range h.now().Machines {
		line := m.Name + " " + string(m.State)
		if m.Reason != nil {
			line += fmt.Sprintf(" %q", *m.Reason)
		}
		var on []string
		for _, w := range m.On {
			on = append(on, w.Job+" "+w.Run+" "+test.OrDash(w.Part))
		}
		if len(on) > 0 {
			line += ": " + strings.Join(on, ", ")
		}
		out = append(out, line)
	}
	return out
}

// buildsOn lets a run build in the lane apple on a machine.
func buildsOn(run *mock.Run, machine string) *mock.Run {
	c := run.Console
	c.Step(c.Stage(c.Branch("apple"), "compile (apple)", machine), mock.Begins()...)
	return run
}

func TestWhatEachMachineDoes(t *testing.T) {
	onMockClock(t, func(t *testing.T, h *reader) {
		bigbox, rig1, oven := h.mock.Machine("bigbox"), h.mock.Machine("rig1"), h.mock.Machine("oven")
		shed, rig2, rig3 := h.mock.Machine("shed"), h.mock.Machine("rig2"), h.mock.Machine("rig3")
		var barn *mock.Machine
		var apple, pear, plum, fig, quince *mock.Run
		var check, session int
		h.start()
		for _, moment := range []struct {
			name    string
			happens func()
			want    []string
		}{
			{"nothing runs", func() {}, []string{"bigbox idle", "rig1 idle", "oven idle", "shed idle", "rig2 idle", "rig3 idle"}},
			{"each is taken up with something else", func() {
				apple, plum, fig = buildsOn(h.mock.Run("apple", orchard), "bigbox"), buildsOn(h.mock.Run("plum", orchard), "oven"), buildsOn(h.mock.Run("fig", orchard), "oven")
				pear = h.mock.Run("pear", orchard)
				pear.TestsOn("rig1")
				bigbox.Use(apple)
				rig1.Use(pear)
				oven.Use(plum, fig)
				shed.Other()
				rig2.Offline("Unplugged by hand")
				rig3.Offline("")
			}, []string{
				"bigbox busy: apple 1 apple.compile", "rig1 busy: pear 1 pear.check", "oven busy: plum 1 apple.compile, fig 1 apple.compile",
				"shed busy", `rig2 offline "Unplugged by hand"`, "rig3 offline",
			}},
			{"one goes offline while its build goes on, and the reason of another changes", func() {
				bigbox.Offline("Too hot")
				rig2.Offline("In repair")
			}, []string{
				`bigbox offline "Too hot": apple 1 apple.compile`, "rig1 busy: pear 1 pear.check", "oven busy: plum 1 apple.compile, fig 1 apple.compile",
				"shed busy", `rig2 offline "In repair"`, "rig3 offline",
			}},
			{"each becomes what another was", func() {
				apple.End("ABORTED")
				bigbox.Free()
				bigbox.Online()
				pear.End("ABORTED")
				rig1.Free()
				rig1.Offline("")
				plum.End("ABORTED")
				oven.Use(fig)
				lime := buildsOn(h.mock.Run("lime", orchard), "rig2")
				lime.TestsOn("shed")
				shed.Use(lime)
				rig2.Online()
				rig2.Use(lime, buildsOn(h.mock.Run("plum", orchard), "rig2"))
				rig3.Online()
				rig3.Other()
			}, []string{
				"bigbox idle", "rig1 offline", "oven busy: fig 1 apple.compile", "shed busy: lime 1 pear.check",
				"rig2 busy: lime 1 apple.compile, plum 2 apple.compile", "rig3 busy",
			}},
			{"an idle one goes offline, one is added and one goes", func() {
				bigbox.Offline("Out of coal")
				barn = h.mock.Machine("barn")
				h.mock.DropMachine("rig2")
			}, []string{
				`bigbox offline "Out of coal"`, "rig1 offline", "oven busy: fig 1 apple.compile", "shed busy: lime 1 pear.check", "rig3 busy", "barn idle",
			}},
			{"a run has the new one and has begun nothing there", func() {
				quince = h.mock.Run("quince", orchard)
				barn.Use(quince)
				h.mock.DropMachine("bigbox")
				h.mock.DropMachine("rig1")
				h.mock.DropMachine("oven")
			}, []string{"shed busy: lime 1 pear.check", "rig3 busy", "barn busy: quince 1 -"}},
			{"a test of that run builds", func() {
				check, session = quince.TestsOn("barn")
				for _, l := range mock.Begins() {
					quince.Console.Line(session, l)
				}
			}, []string{"shed busy: lime 1 pear.check", "rig3 busy", "barn busy: quince 1 pear.check, quince 1 pear.check.build"}},
			{"its test run is over and it keeps the machine", func() {
				quince.Console.Abort(session)
				quince.Console.End(check)
			}, []string{"shed busy: lime 1 pear.check", "rig3 busy", "barn busy: quince 1 -"}},
			{"Jenkins is lost", func() { h.mock.Fail("/jenkins", mock.Refuses) },
				[]string{"shed busy: lime 1 pear.check", "rig3 busy", "barn busy: quince 1 -"}},
		} {
			moment.happens()
			h.wait()

			same(t, "the machines: "+moment.name, h.doing(), moment.want)
		}
	})
}
