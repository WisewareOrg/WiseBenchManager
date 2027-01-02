package mock

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Machine is a machine that Jenkins runs stages on. It has as many executors as were ever in use at once, and at least one.
type Machine struct {
	mock   *Mock
	name   string
	labels []string
	// on are the addresses of what its executors work on, one for each of them; empty for one that works on nothing.
	on      []string
	offline bool
	// why is what Jenkins says of a machine that is offline; empty when it gives no reason.
	why string
}

// Machine adds a machine, which also has its own name as a label.
func (m *Mock) Machine(name string, labels ...string) *Machine {
	m.mu.Lock()
	defer m.mu.Unlock()
	added := &Machine{mock: m, name: name, labels: append([]string{name}, labels...), on: []string{""}}
	m.machines = append(m.machines, added)
	return added
}

// DropMachine takes a machine out of Jenkins.
func (m *Mock) DropMachine(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.machines = slices.DeleteFunc(m.machines, func(x *Machine) bool { return x.name == name })
}

// Use lets some runs use the machine, each on an executor of its own, in the place of whatever used it.
func (x *Machine) Use(by ...*Run) {
	at := []string{}
	for _, r := range by {
		at = append(at, fmt.Sprintf("http://jenkins%s/%d/", r.job.at(), r.number))
	}
	x.works(at)
}

// Other lets something use the machine that belongs to no run in Jenkins' lists.
func (x *Machine) Other() { x.works([]string{"http://jenkins/job/elsewhere/3/"}) }

// Free ends the use of the machine.
func (x *Machine) Free() { x.works(nil) }

func (x *Machine) works(at []string) {
	x.mock.mu.Lock()
	defer x.mock.mu.Unlock()
	clear(x.on)
	x.on = append(at, x.on[min(len(at), len(x.on)):]...)
}

// Offline takes the machine off, for a reason in Jenkins' words; empty when it gives none.
func (x *Machine) Offline(why string) { x.turns(true, why) }

// Online brings the machine back.
func (x *Machine) Online() { x.turns(false, "") }

func (x *Machine) turns(offline bool, why string) {
	x.mock.mu.Lock()
	defer x.mock.mu.Unlock()
	x.offline, x.why = offline, why
}

// queued is a run that has not started, or a stage of a run that has none of its machines yet.
type queued struct {
	job   string
	run   *Run
	stage int
	why   string
	since time.Time
}

// Queue makes a run of a job wait to start, for a reason in Jenkins' words; calling starts ends that. Of a run that waits
// already it changes the reason.
func (m *Mock) Queue(job, why string) (starts func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	same := func(q *queued) bool { return q.run == nil && q.job == job }
	if i := slices.IndexFunc(m.queue, same); i >= 0 {
		m.queue[i].why = why
	} else {
		m.queue = append(m.queue, &queued{job: job, why: why, since: time.Now()})
	}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.queue = slices.DeleteFunc(m.queue, same)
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
		executors := []object{}
		for _, at := range x.on {
			var on any
			if at != "" {
				on = object{"url": at}
			}
			executors = append(executors, object{"currentExecutable": on})
		}
		out = append(out, object{
			"displayName": x.name, "numExecutors": len(x.on), "offline": x.offline, "offlineCauseReason": x.why,
			"assignedLabels": labels, "executors": executors,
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
