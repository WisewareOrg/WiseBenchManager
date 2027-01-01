package mock

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Machine is a machine that Jenkins runs stages on, one at a time.
type Machine struct {
	mock    *Mock
	name    string
	labels  []string
	by      *Run
	offline string
}

// Machine adds a machine, which also has its own name as a label.
func (m *Mock) Machine(name string, labels ...string) *Machine {
	m.mu.Lock()
	defer m.mu.Unlock()
	added := &Machine{mock: m, name: name, labels: append([]string{name}, labels...)}
	m.machines = append(m.machines, added)
	return added
}

// Use lets a run use the machine.
func (x *Machine) Use(by *Run) {
	x.mock.mu.Lock()
	defer x.mock.mu.Unlock()
	x.by = by
}

// Free ends the use of the machine.
func (x *Machine) Free() { x.Use(nil) }

// Offline takes the machine off, for a reason; an empty one brings it back.
func (x *Machine) Offline(why string) {
	x.mock.mu.Lock()
	defer x.mock.mu.Unlock()
	x.offline = why
}

// queued is a run that has not started, or a stage of a run that has none of its machines yet.
type queued struct {
	job   string
	run   *Run
	stage int
	why   string
	since time.Time
}

// Queue makes a run of a job wait to start, for a reason in Jenkins' words; calling starts ends that.
func (m *Mock) Queue(job, why string) (starts func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item := &queued{job: job, why: why, since: time.Now()}
	m.queue = append(m.queue, item)
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.queue = slices.DeleteFunc(m.queue, func(q *queued) bool { return q == item })
	}
}

// Queue says in Jenkins' words why a stage has no machine yet, or a branch that takes one before its first stage. It
// holds until that gets one or is over; an empty reason takes the item out of the queue.
func (r *Run) Queue(stage int, why string) {
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	same := func(q *queued) bool { return q.run == r && q.stage == stage }
	if why == "" {
		r.mock.queue = slices.DeleteFunc(r.mock.queue, same)
		return
	}
	if i := slices.IndexFunc(r.mock.queue, same); i >= 0 {
		r.mock.queue[i].why = why
		return
	}
	r.mock.queue = append(r.mock.queue, &queued{job: r.job.name, run: r, stage: stage, why: why, since: time.Now()})
}

func (m *Mock) computers() []object {
	out := []object{{"displayName": "main", "numExecutors": 0, "offline": false, "offlineCauseReason": "", "assignedLabels": []object{{"name": "main"}}, "executors": []object{}}}
	for _, x := range m.machines {
		labels := []object{}
		for _, l := range x.labels {
			labels = append(labels, object{"name": l})
		}
		var on any
		if x.by != nil {
			on = object{"url": fmt.Sprintf("http://jenkins%s/%d/", x.by.job.at(), x.by.number)}
		}
		out = append(out, object{
			"displayName": x.name, "numExecutors": 1, "offline": x.offline != "", "offlineCauseReason": x.offline,
			"assignedLabels": labels, "executors": []object{{"currentExecutable": on}},
		})
	}
	return out
}

// items are the queue as Jenkins gives it. The address of a task lacks the one of Jenkins; that of a stage is its run's.
func (m *Mock) items() []object {
	out := []object{}
	for i, q := range m.queue {
		at := strings.TrimPrefix((&job{name: q.job}).at(), "/") + "/"
		name := q.job[strings.LastIndex(q.job, "/")+1:]
		if q.run != nil {
			label, waits := q.run.Console.waits(q.stage)
			if !waits {
				continue
			}
			at += fmt.Sprintf("%d/", q.run.number)
			name = fmt.Sprintf("%s #%d", strings.ReplaceAll(q.job, "/", " » "), q.run.number)
			if label == "" {
				name = "part of " + name
			} else {
				name += " (" + label + ")"
			}
		}
		out = append(out, object{
			"id": i + 1, "why": q.why, "inQueueSince": q.since.UnixMilli(), "stuck": false, "task": object{"name": name, "url": at},
		})
	}
	return out
}
