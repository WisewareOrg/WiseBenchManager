package live

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// yard is what Jenkins' machines do, and what waits in its queue.
type yard struct {
	machines []machine
	queue    []waiting
}

// machine is a machine that can be given work.
type machine struct {
	runs.Machine
	// reason is why it is offline, in Jenkins' words.
	reason string
	// on is what its executors work on, in their order.
	on []place
}

// place is a run as an address in Jenkins names it; run is empty when the address is the job's own.
type place struct{ job, run string }

// waiting is an item of the queue: a stage of a run, or a run of a job that has not started, for which run is empty.
type waiting struct {
	runs.Waiting
	place
	since int64
}

// readYard reads the machines and the queue.
func readYard(ctx context.Context, jenkins upstream.Jenkins) (yard, error) {
	var out yard
	var all struct {
		Computers []struct {
			Name    string `json:"displayName"`
			Offline bool   `json:"offline"`
			Reason  string `json:"offlineCauseReason"`
			Labels  []struct {
				Name string `json:"name"`
			} `json:"assignedLabels"`
			Executors []struct {
				On *struct {
					URL string `json:"url"`
				} `json:"currentExecutable"`
			} `json:"executors"`
		} `json:"computer"`
	}
	err := jenkins.JSON(ctx, "/computer/api/json?tree=computer[displayName,offline,offlineCauseReason,assignedLabels[name],executors[currentExecutable[url]]]", &all)
	if err != nil {
		return out, err
	}
	for _, c := range all.Computers {
		// One without executors runs nothing.
		if len(c.Executors) == 0 {
			continue
		}
		m := machine{Machine: runs.Machine{Name: c.Name, Offline: c.Offline, Busy: !c.Offline}, reason: c.Reason}
		for _, l := range c.Labels {
			m.Labels = append(m.Labels, l.Name)
		}
		for _, x := range c.Executors {
			if x.On == nil {
				m.Busy = false
				continue
			}
			if at := placed(x.On.URL); !slices.Contains(m.on, at) {
				m.on = append(m.on, at)
			}
		}
		if len(m.on) > 0 && !c.Offline {
			m.Job, m.Run = m.on[0].job, m.on[0].run
		}
		out.machines = append(out.machines, m)
	}
	var queue struct {
		Items []struct {
			Why   string `json:"why"`
			Since int64  `json:"inQueueSince"`
			Task  struct {
				Name string `json:"name"`
				URL  string `json:"url"`
			} `json:"task"`
		} `json:"items"`
	}
	err = jenkins.JSON(ctx, "/queue/api/json?tree=items[why,inQueueSince,task[name,url]]", &queue)
	for _, i := range queue.Items {
		w := waiting{Waiting: runs.Waiting{Why: i.Why}, since: i.Since}
		w.place = placed(i.Task.URL)
		// A stage is called `<job> #<number> (<label>)`, or `part of <job> #<number>` where nothing names it.
		_, label, _ := strings.Cut(i.Task.Name, " #"+w.run+" (")
		w.Label = strings.TrimSuffix(label, ")")
		out.queue = append(out.queue, w)
	}
	return out, err
}

// placed reads an address in Jenkins, whole or relative.
func placed(address string) place {
	_, at, _ := strings.Cut("/"+address, "/job/")
	parts := strings.Split(strings.Trim(at, "/"), "/job/")
	last := len(parts) - 1
	name, run, _ := strings.Cut(parts[last], "/")
	parts[last] = name
	for i, name := range parts {
		if plain, err := url.PathUnescape(name); err == nil {
			parts[i] = plain
		}
	}
	return place{strings.Join(parts, "/"), run}
}

// machines are those that can be given work, with what goes on there; nil until Jenkins has said once which there are.
func (l *Live) machines() []boundary.Machine {
	if l.listed == nil {
		return nil
	}
	out := []boundary.Machine{}
	for _, m := range l.yard.machines {
		shown := boundary.Machine{Name: m.Name, State: boundary.MachineStateIdle, On: []boundary.MachineWork{}}
		if len(m.on) > 0 {
			shown.State = boundary.MachineStateBusy
		}
		if m.Offline {
			shown.State, shown.Reason = boundary.MachineStateOffline, boundary.Known(m.reason)
		}
		for _, at := range m.on {
			h := l.named(at.job, at.run)
			if h == nil || h.run.EndedAt != 0 {
				continue
			}
			for _, part := range h.on[m.Name] {
				shown.On = append(shown.On, boundary.MachineWork{Job: at.job, Run: at.run, Part: &part})
			}
			if len(h.on[m.Name]) == 0 {
				shown.On = append(shown.On, boundary.MachineWork{Job: at.job, Run: at.run})
			}
		}
		out = append(out, shown)
	}
	return out
}

// around gives the machines, with the part that is on each as far as it is known, and what waits of one run.
func (l *Live) around(run store.Key) ([]runs.Machine, []runs.Waiting) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var machines []runs.Machine
	for _, m := range l.yard.machines {
		if h := l.named(m.Job, m.Run); h != nil && len(h.on[m.Name]) > 0 {
			m.Part = h.on[m.Name][0]
		}
		machines = append(machines, m.Machine)
	}
	var queue []runs.Waiting
	for _, w := range l.yard.queue {
		if w.job == run.Job && w.run == strconv.Itoa(run.Number) {
			queue = append(queue, w.Waiting)
		}
	}
	return machines, queue
}
