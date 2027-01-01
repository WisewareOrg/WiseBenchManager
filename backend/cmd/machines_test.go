package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
)

// doing has a line for each machine on a screen: its state, the reason in quotes, and each run and part that is on it.
func doing(s *screen) []string {
	s.t.Helper()
	var out []string
	for _, m := range shown[boundary.Now](s, "now").Machines {
		line := m.Name + " " + string(m.State)
		if m.Reason != nil {
			line += fmt.Sprintf(" %q", *m.Reason)
		}
		var on []string
		for _, w := range m.On {
			on = append(on, w.Job+" "+w.Run+" "+orDash(w.Part))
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
	c.Step(c.Stage(c.Branch("apple"), "compile (apple)", machine), begins()...)
	return run
}

// testsOn lets a run test in the lane pear on a machine, and gives the stage and the step of that.
func testsOn(run *mock.Run, machine string) (stage, session int) {
	c := run.Console
	stage = c.Stage(c.Branch("pear"), "check (pear)", machine)
	return stage, c.Step(stage, "+ pytest -v checks", "===== test session starts =====", "collected 2 items", "checks/test_a.py::test_1 ")
}

func TestWhatEachMachineDoes(t *testing.T) {
	inHouse(t, func(h *house) {
		bigbox, rig1, oven := h.mock.Machine("bigbox"), h.mock.Machine("rig1"), h.mock.Machine("oven")
		shed, rig2, rig3 := h.mock.Machine("shed"), h.mock.Machine("rig2"), h.mock.Machine("rig3")
		var barn *mock.Machine
		var apple, pear, plum, fig, quince *mock.Run
		var check, session int
		h.start()
		s := h.watch("now")
		for _, moment := range []struct {
			name    string
			happens func()
			want    []string
		}{
			{"nothing runs", func() {}, []string{"bigbox idle", "rig1 idle", "oven idle", "shed idle", "rig2 idle", "rig3 idle"}},
			{"each is taken up with something else", func() {
				apple, plum, fig = buildsOn(h.mock.Run("apple", orchard), "bigbox"), buildsOn(h.mock.Run("plum", orchard), "oven"), buildsOn(h.mock.Run("fig", orchard), "oven")
				pear = h.mock.Run("pear", orchard)
				testsOn(pear, "rig1")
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
				testsOn(lime, "shed")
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
				check, session = testsOn(quince, "barn")
				for _, l := range begins() {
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

			same(t, "the machines: "+moment.name, doing(s), moment.want)
		}
	})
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
			inHouse(t, func(h *house) {
				for setting, value := range c.env {
					h.env[setting] = value
				}
				h.mock.Fail("/bakery", mock.Refuses)
				replaced := fmt.Sprintf("1~%d", time.Now().Unix())
				h.ended("plum", orchard, "SUCCESS")
				deleted := h.ended("apple", orchard, "SUCCESS")
				h.start()
				h.wait()
				h.mock.DeleteJob("plum")
				deleted.Delete()
				h.ended("plum", orchard, "SUCCESS")
				h.ended("apple", orchard, "SUCCESS")
				h.ended("fields/clover", meadow, "FAILURE")
				h.bakes("pear", orchard)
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
				same(t, "the ways to both servers", []string{links.Jenkins, orDash(links.Bakery)}, []string{c.jenkins, c.bakery})
				for run, want := range ways {
					same(t, "the way to run "+run, orDash(shown[boundary.Run](s, "run:"+run).Jenkins), want)
				}
			})
		})
	}
}
