package mock

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// job is a job, its runs with the oldest first, and the number of the latest it ever had.
type job struct {
	name string
	// hidden says that the lists miss it.
	hidden bool
	last   int
	runs   []*Run
}

// at is where a job lives under the root of Jenkins.
func (j *job) at() string { return "/job/" + strings.ReplaceAll(j.name, "/", "/job/") }

// Run is a run of a job.
type Run struct {
	// Console is what the run prints.
	Console *Console

	mock           *Mock
	job            *job
	number         int
	source         string
	started, ended time.Time
	// result is what Jenkins gives once the run is over; empty when it gives none.
	result string
	over   bool
	files  []file
	report object
}

type file struct {
	path string
	body []byte
}

// Past starts a run as Run does, but at a given time; each line of its console is a second after the one before, and it
// ends with the last.
func (m *Mock) Past(name, source string, started time.Time) *Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.jobs, func(j *job) bool { return j.name == name })
	if i < 0 {
		i = len(m.jobs)
		m.jobs = append(m.jobs, &job{name: name})
	}
	j := m.jobs[i]
	j.last++
	r := &Run{Console: &Console{at: started}, mock: m, job: j, number: j.last, source: source, started: started}
	j.runs = append(j.runs, r)
	return r
}

// End ends the run now, with a result in Jenkins' words: SUCCESS, FAILURE, UNSTABLE or ABORTED; empty for a run whose
// result Jenkins does not give.
func (r *Run) End(result string) {
	at := r.Console.finish(result)
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	r.result, r.over, r.ended = result, true, at
}

// Keep makes the run keep a file.
func (r *Run) Keep(path string, body []byte) {
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	r.files = append(r.files, file{path, body})
}

// Suite is the tests that one step reported, the ids of the blocks that it is in, the nearest first, and what the suite
// says of itself.
type Suite struct {
	In         []int
	Cases      []Case
	Properties map[string]string
}

// Case is a test of a report, and what the test says of itself. Status is Jenkins' word: PASSED, FIXED, FAILED,
// REGRESSION or SKIPPED.
type Case struct {
	Class, Name, Status string
	Seconds             float64
	Details, Trace      string
	Properties          map[string]string
}

// Report keeps the test report of the run.
func (r *Run) Report(suites ...Suite) {
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	all := []object{}
	for _, s := range suites {
		in := []string{}
		for _, id := range s.In {
			in = append(in, strconv.Itoa(id))
		}
		cases := []object{}
		for _, c := range s.Cases {
			cases = append(cases, object{
				"className": c.Class, "name": c.Name, "status": c.Status, "duration": c.Seconds,
				"errorDetails": orNull(c.Details), "errorStackTrace": orNull(c.Trace),
				"properties": texts(c.Properties),
			})
		}
		all = append(all, object{"name": "pytest", "enclosingBlocks": in, "cases": cases, "properties": texts(s.Properties)})
	}
	r.report = object{"suites": all}
}

// texts are properties as Jenkins gives them: an empty object where there are none.
func texts(properties map[string]string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, properties)
	return out
}

// orNull is a text as Jenkins gives it: null where there is none.
func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// DeleteJob takes a job out of Jenkins with all its runs; one that is made again counts from 1.
func (m *Mock) DeleteJob(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobs = slices.DeleteFunc(m.jobs, func(j *job) bool { return j.name == name })
}

// Hide makes the lists miss a job, as those of a Jenkins that restarts can do for a moment; Show ends that.
func (m *Mock) Hide(name string) { m.hide(name, true) }

// Show makes the lists have a job again.
func (m *Mock) Show(name string) { m.hide(name, false) }

func (m *Mock) hide(name string, hidden bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.name == name {
			j.hidden = hidden
		}
	}
}

// DropFiles takes the files of a run out of Jenkins, and leaves the run.
func (r *Run) DropFiles() {
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	r.files = nil
}

// Delete takes the run out of Jenkins, with all it kept.
func (r *Run) Delete() {
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	r.job.runs = slices.DeleteFunc(r.job.runs, func(o *Run) bool { return o == r })
}

// jenkins answers for a path under the root of Jenkins.
func (m *Mock) jenkins(w http.ResponseWriter, r *http.Request, path string) {
	switch path {
	case "/api/json":
		answer(w, r, object{"jobs": m.below("")})
		return
	case "/computer/api/json":
		answer(w, r, object{"computer": m.computers()})
		return
	case "/queue/api/json":
		answer(w, r, object{"items": m.items()})
		return
	}
	for _, j := range m.jobs {
		for _, run := range j.runs {
			if rest, ok := strings.CutPrefix(path, fmt.Sprintf("%s/%d/", j.at(), run.number)); ok {
				run.serve(w, r, rest)
				return
			}
		}
	}
	http.NotFound(w, r)
}

// below lists the jobs and folders in a folder, whose name ends in a slash; the root has none.
func (m *Mock) below(folder string) []object {
	out := []object{}
	seen := map[string]bool{}
	for _, j := range m.jobs {
		name, in := strings.CutPrefix(j.name, folder)
		if !in || j.hidden {
			continue
		}
		if sub, _, deeper := strings.Cut(name, "/"); deeper {
			if !seen[sub] {
				seen[sub] = true
				out = append(out, object{"fullName": folder + sub, "jobs": m.below(folder + sub + "/")})
			}
			continue
		}
		all := []object{}
		for _, r := range slices.Backward(j.runs) {
			all = append(all, r.view())
		}
		// Jenkins gives only the newest hundred under this name.
		out = append(out, object{"fullName": j.name, "allBuilds": all, "builds": all[:min(len(all), 100)]})
	}
	return out
}

// view is a run as Jenkins' lists and its own address give it.
func (r *Run) view() object {
	artifacts := []object{}
	for _, f := range r.files {
		artifacts = append(artifacts, object{"relativePath": f.path})
	}
	actions := []object{{}}
	if r.source != "" {
		actions = append(actions, object{"remoteUrls": []string{r.source}, "lastBuiltRevision": object{"SHA1": r.Console.checkedOut()}})
	}
	out := object{
		"number": r.number, "result": nil, "building": !r.over, "timestamp": r.started.UnixMilli(), "duration": 0,
		"artifacts": artifacts, "actions": actions,
	}
	if r.result != "" {
		out["result"] = r.result
	}
	if r.over {
		out["duration"] = r.ended.Sub(r.started).Milliseconds()
	}
	return out
}

func (r *Run) serve(w http.ResponseWriter, req *http.Request, path string) {
	if name, ok := strings.CutPrefix(path, "artifact/"); ok {
		if i := slices.IndexFunc(r.files, func(f file) bool { return f.path == name }); i >= 0 {
			w.Header().Set("Content-Length", strconv.Itoa(len(r.files[i].body)))
			write(w, r.files[i].body)
			return
		}
	}
	if rest, ok := strings.CutPrefix(path, "execution/node/"); ok {
		if stage := r.Console.summary(strings.TrimSuffix(rest, "/wfapi/describe")); stage != nil {
			answer(w, req, stage)
			return
		}
	}
	switch {
	case path == "api/json":
		answer(w, req, r.view())
	case path == "consoleText":
		w.Header().Set("Content-Type", "text/plain;charset=utf-8")
		write(w, []byte(r.Console.Plain()))
	case path == "wfapi/describe":
		answer(w, req, object{"id": "1", "stages": r.Console.stages()})
	case path == "wfapi/artifacts":
		files := []object{}
		for _, f := range r.files {
			files = append(files, object{"name": f.path[strings.LastIndex(f.path, "/")+1:], "path": f.path, "size": len(f.body)})
		}
		answer(w, req, files)
	case path == "testReport/api/json" && r.report != nil:
		answer(w, req, r.report)
	case path == "logText/progressiveHtml":
		text := r.Console.String()
		start, err := strconv.Atoi(cmp.Or(req.FormValue("start"), "0"))
		if err != nil || start > len(text) {
			start = len(text)
		}
		w.Header().Set("X-Text-Size", strconv.Itoa(len(text)))
		w.Header().Set("X-More-Data", strconv.FormatBool(!r.over))
		write(w, []byte(text[start:]))
	default:
		http.NotFound(w, req)
	}
}

// answer gives a body in JSON, or what a `tree` asks for of it.
func answer(w http.ResponseWriter, r *http.Request, body any) {
	out, err := json.Marshal(body)
	must(err)
	if tree := r.FormValue("tree"); tree != "" {
		var whole any
		must(json.Unmarshal(out, &whole))
		fields, _ := parse(tree)
		out, err = json.Marshal(pick(whole, fields))
		must(err)
	}
	write(w, out)
}

// field is a field a `tree` asks for, those it asks for in it, and the range of a list.
type field struct {
	name     string
	in       []field
	from, to int
}

// parse reads a `tree` up to the bracket that closes it, and gives what follows.
func parse(tree string) (fields []field, rest string) {
	for more := true; more; {
		end := strings.IndexAny(tree+"]", "[]{,")
		f := field{name: tree[:end], to: math.MaxInt}
		tree = tree[end:]
		if in, ok := strings.CutPrefix(tree, "["); ok {
			f.in, tree = parse(in)
		}
		if strings.HasPrefix(tree, "{") {
			_, err := fmt.Sscanf(tree, "{%d,%d}", &f.from, &f.to)
			must(err)
			_, tree, _ = strings.Cut(tree, "}")
		}
		fields = append(fields, f)
		tree, more = strings.CutPrefix(tree, ",")
	}
	return fields, strings.TrimPrefix(tree, "]")
}

// pick gives the fields of an answer that were asked for, and no other, as Jenkins does. Of properties it gives all that
// there are, whichever were asked for.
func pick(from any, fields []field) any {
	switch from := from.(type) {
	case []any:
		out := []any{}
		for _, item := range from {
			out = append(out, pick(item, fields))
		}
		return out
	case object:
		out := object{}
		for _, f := range fields {
			value, there := from[f.name]
			if list, ok := value.([]any); ok {
				value = list[min(f.from, len(list)):min(f.to, len(list))]
			}
			if there && f.name != "properties" {
				value = pick(value, f.in)
			}
			if there {
				out[f.name] = value
			}
		}
		return out
	}
	return from
}
