package mock

import (
	"cmp"
	"encoding/json"
	"fmt"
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
	last int
	runs []*Run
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
	// result is empty while the run goes on.
	result string
	files  []file
	report object
}

type file struct {
	path string
	body []byte
}

func (m *Mock) begin(name, source string, started time.Time) *Run {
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

// End ends the run now, with a result in Jenkins' words: SUCCESS, FAILURE, UNSTABLE or ABORTED.
func (r *Run) End(result string) { r.end(result, time.Now()) }

func (r *Run) end(result string, at time.Time) {
	r.mock.mu.Lock()
	defer r.mock.mu.Unlock()
	r.result, r.ended = result, at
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
		answer(w, r, object{"computer": m.machines})
		return
	case "/queue/api/json":
		answer(w, r, object{"items": m.queue})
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
		if !in {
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
		actions = append(actions, object{"remoteUrls": []string{r.source}, "lastBuiltRevision": object{"SHA1": Commit}})
	}
	out := object{
		"number": r.number, "result": nil, "building": r.result == "", "timestamp": r.started.UnixMilli(), "duration": 0,
		"artifacts": artifacts, "actions": actions,
	}
	if r.result != "" {
		out["result"], out["duration"] = r.result, r.ended.Sub(r.started).Milliseconds()
	}
	return out
}

func (r *Run) serve(w http.ResponseWriter, req *http.Request, path string) {
	if name, ok := strings.CutPrefix(path, "artifact/"); ok {
		if i := slices.IndexFunc(r.files, func(f file) bool { return f.path == name }); i >= 0 {
			write(w, r.files[i].body)
			return
		}
	}
	switch {
	case path == "api/json":
		answer(w, req, r.view())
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
		w.Header().Set("X-More-Data", strconv.FormatBool(r.result == ""))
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

// pick gives the fields of an answer that were asked for, and no other, as Jenkins does.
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
			if there {
				out[f.name] = pick(value, f.in)
			}
		}
		return out
	}
	return from
}
