package live

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/runs"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

// yard is what Jenkins' machines do, and what waits in its queue.
type yard struct {
	machines []runs.Machine
	queue    []waiting
}

// waiting is an item of the queue: a stage of a run, or a run of a job that has not started, for which run is empty.
type waiting struct {
	runs.Waiting
	job, run string
	since    int64
}

// look reads the machines and the queue.
func look(ctx context.Context, jenkins upstream.Jenkins) (yard, error) {
	var out yard
	var all struct {
		Computers []struct {
			Name    string `json:"displayName"`
			Offline bool   `json:"offline"`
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
	err := jenkins.JSON(ctx, "/computer/api/json?tree=computer[displayName,offline,assignedLabels[name],executors[currentExecutable[url]]]", &all)
	if err != nil {
		return out, err
	}
	for _, c := range all.Computers {
		// One without executors runs nothing.
		if len(c.Executors) == 0 {
			continue
		}
		m := runs.Machine{Name: c.Name, Offline: c.Offline, Busy: !c.Offline}
		for _, l := range c.Labels {
			m.Labels = append(m.Labels, l.Name)
		}
		for _, x := range c.Executors {
			if x.On == nil {
				m.Busy = false
			} else if m.Job == "" && !c.Offline {
				m.Job, m.Run = place(x.On.URL)
			}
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
		w.job, w.run = place(i.Task.URL)
		// A stage is called `<job> #<number> (<label>)`, or `part of <job> #<number>` where nothing names it.
		_, label, _ := strings.Cut(i.Task.Name, " #"+w.run+" (")
		w.Label = strings.TrimSuffix(label, ")")
		out.queue = append(out.queue, w)
	}
	return out, err
}

// place reads from an address in Jenkins, whole or relative, the job, and the number of the run; that is empty when the
// address is the job's own.
func place(address string) (job, run string) {
	_, at, _ := strings.Cut("/"+address, "/job/")
	parts := strings.Split(strings.Trim(at, "/"), "/job/")
	last := len(parts) - 1
	parts[last], run, _ = strings.Cut(parts[last], "/")
	for i, name := range parts {
		if plain, err := url.PathUnescape(name); err == nil {
			parts[i] = plain
		}
	}
	return strings.Join(parts, "/"), run
}

// around gives the machines, with the part that is on each as far as it is known, and what waits of one run.
func (l *Live) around(run store.Key) ([]runs.Machine, []runs.Waiting) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var machines []runs.Machine
	for _, m := range l.yard.machines {
		for k, h := range l.held {
			if k.Job == m.Job && strconv.Itoa(k.Number) == m.Run {
				m.Part = h.on[m.Name]
			}
		}
		machines = append(machines, m)
	}
	var queue []runs.Waiting
	for _, w := range l.yard.queue {
		if w.job == run.Job && w.run == strconv.Itoa(run.Number) {
			queue = append(queue, w.Waiting)
		}
	}
	return machines, queue
}
