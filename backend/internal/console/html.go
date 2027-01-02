// Package console reads a pipeline's console as Jenkins annotates it: which step wrote each line, and which stage and
// branch each step is in.
package console

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Time is a moment in milliseconds since 1970; zero, when it is not known, is null in JSON.
type Time int64

// MarshalJSON writes an unknown time as null.
func (t Time) MarshalJSON() ([]byte, error) {
	if t == 0 {
		return []byte("null"), nil
	}
	return strconv.AppendInt(nil, int64(t), 10), nil
}

// Line is one line of output.
type Line struct {
	At   Time
	Text string
	// Heard is its time, or when it arrived on a console that is watched; zero when neither is known.
	Heard Time
}

// event is a pipeline node opening, or a line; opens is nil for a line.
type event struct {
	opens *node
	// by is the node that wrote the line; zero for none.
	by int
	Line
}

var (
	tag       = regexp.MustCompile(`<(/?)(\w+)([^>]*)>`)
	attribute = regexp.MustCompile(`\b(\w+)="([^"]*)"`)
	ansi      = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

// frame is an open span.
type frame struct {
	kind  frameKind
	node  int
	opens *node
}

type frameKind int

const (
	other frameKind = iota
	output
	opening
	stamp
	hidden
)

// reader turns the annotated console into events. A chunk may end within a line; the next one resumes it.
type reader struct {
	stack []frame
	// current is the node whose output was last seen: a later chunk names none until the node changes.
	current int
	// closed says that a node's output ended in this chunk, so plain text after it does not continue it.
	closed bool
	at     Time
	line   strings.Builder
	hidden strings.Builder
	name   strings.Builder
	// stamped says that the space Jenkins puts between the time and the text comes next.
	stamped bool
}

func (r *reader) feed(chunk string) []event {
	var out []event
	r.closed = false
	from := 0
	for _, m := range tag.FindAllStringSubmatchIndex(chunk, -1) {
		out = r.text(chunk[from:m[0]], out)
		from = m[1]
		switch {
		case chunk[m[4]:m[5]] != "span":
		case m[3] > m[2]:
			out = r.close(out)
		default:
			r.open(chunk[m[6]:m[7]])
		}
	}
	return r.text(chunk[from:], out)
}

func (r *reader) open(text string) {
	is := map[string]string{}
	for _, m := range attribute.FindAllStringSubmatch(text, -1) {
		is[m[1]] = html.UnescapeString(m[2])
	}
	classes := strings.Fields(is["class"])
	number := func(name string) int {
		n, err := strconv.Atoi(is[name])
		if err != nil {
			return 0
		}
		return n
	}
	for _, c := range classes {
		if id, err := strconv.Atoi(strings.TrimPrefix(c, "pipeline-node-")); err == nil {
			r.current = id
			r.stack = append(r.stack, frame{kind: output, node: id})
			return
		}
	}
	switch {
	case slices.Contains(classes, "pipeline-new-node"):
		r.name.Reset()
		r.stack = append(r.stack, frame{kind: opening, opens: &node{
			id: number("nodeId"), start: number("startId"), parent: number("enclosingId"), label: is["label"],
		}})
	case slices.Contains(classes, "timestamp"):
		r.stack = append(r.stack, frame{kind: stamp})
	case strings.Contains(strings.ReplaceAll(is["style"], " ", ""), "display:none"):
		r.hidden.Reset()
		r.stack = append(r.stack, frame{kind: hidden})
	default:
		r.stack = append(r.stack, frame{})
	}
}

func (r *reader) close(out []event) []event {
	if len(r.stack) == 0 {
		return out
	}
	f := r.stack[len(r.stack)-1]
	r.stack = r.stack[:len(r.stack)-1]
	switch f.kind {
	case output:
		r.closed = true
	case hidden:
		r.at = 0
		if t, err := time.Parse(time.RFC3339Nano, strings.Trim(r.hidden.String(), "[] ")); err == nil {
			r.at = Time(t.UnixMilli())
		}
		r.stamped = true
	case opening:
		f.opens.name = strings.TrimSpace(strings.TrimPrefix(r.name.String(), "[Pipeline]"))
		out = append(out, event{opens: f.opens})
	case other, stamp:
	}
	return out
}

func (r *reader) text(raw string, out []event) []event {
	if raw == "" {
		return out
	}
	by := r.current
	if r.closed {
		by = 0
	}
	inside := false
	for i, f := range slices.Backward(r.stack) {
		top := i == len(r.stack)-1
		switch {
		case top && f.kind == stamp:
			return out
		case top && f.kind == hidden:
			r.hidden.WriteString(html.UnescapeString(raw))
			return out
		case f.kind == opening:
			r.name.WriteString(html.UnescapeString(raw))
			return out
		case f.kind == output && !inside:
			by, inside = f.node, true
		}
	}
	text := ansi.ReplaceAllString(html.UnescapeString(raw), "")
	if r.stamped {
		r.stamped = false
		text = strings.TrimPrefix(text, " ")
	}
	for {
		line, rest, whole := strings.Cut(text, "\n")
		r.line.WriteString(line)
		if !whole {
			return out
		}
		out = append(out, event{by: by, Line: Line{At: r.at, Text: strings.TrimSuffix(r.line.String(), "\r")}})
		r.line.Reset()
		r.at = 0
		text = rest
	}
}

// Numbers are a match's groups as numbers; a group that is absent or no number is zero.
func Numbers(m []string) []int {
	out := make([]int, len(m))
	for i := range m {
		if n, err := strconv.Atoi(m[i]); err == nil {
			out[i] = n
		}
	}
	return out
}
