package mock

import (
	"cmp"
	"fmt"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Console writes a console as Jenkins annotates it, and tells what Jenkins says of the stages in it. A line of a Run has
// the time it is written at; on any other console every line is a second after the one before. Whatever is opened gets
// the next free id, and gives it.
type Console struct {
	// Untimed leaves the times out, as a pipeline does that does not ask for them.
	Untimed bool

	mu   sync.Mutex
	text strings.Builder
	// plain is the same without the annotation.
	plain strings.Builder
	at    time.Time
	now   func() time.Time
	// last is the highest id of a node so far, and exit the status that ends the pipeline.
	last, exit int
	// parallel is the block that holds the branches; zero until there is one.
	parallel int
	// commit is what was checked out last.
	commit string
	blocks []*block
}

// block is a branch or a stage.
type block struct {
	id, in int
	branch string
	stage  string
	// node is the block of the machine that a stage runs on, or the stage itself.
	node int
	// status is Jenkins' word for how it ended; empty while nothing in it failed.
	status string
	over   bool
	// omitted says that Jenkins' summary lacks the stage.
	omitted       bool
	opened, ended time.Time
	steps         []*step
}

type step struct {
	id     int
	status string
}

const (
	failed  = "FAILED"
	aborted = "ABORTED"
	success = "SUCCESS"
)

// String is what was written.
func (c *Console) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.text.String()
}

// Plain is what was written, as Jenkins gives it to whoever wants the text alone.
func (c *Console) Plain() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plain.String()
}

// Node writes a pipeline node of a given id.
func (c *Console) Node(id, in int, name, more string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.node(id, in, name, more)
}

func (c *Console) node(id, in int, name, more string) {
	if in != 0 {
		more += fmt.Sprintf(` enclosingId="%d"`, in)
	}
	c.last = max(c.last, id)
	fmt.Fprintf(&c.plain, "[Pipeline] %s\n", name)
	fmt.Fprintf(&c.text, "<span class=\"pipeline-new-node\" nodeId=\"%d\" %s>[Pipeline] %s\n</span>", id, more, name)
}

// Block writes a node of a given id that opens a block.
func (c *Console) Block(id, in int, name, label string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open(id, in, name, label)
}

func (c *Console) open(id, in int, name, label string) int {
	more := fmt.Sprintf(`startId="%d"`, id)
	if label != "" {
		more += ` label="` + label + `"`
	}
	c.node(id, in, name, more)
	return id
}

// Line writes a line of a step, or of no node when by is zero.
func (c *Console) Line(by int, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.line(by, text)
}

// Same writes a line of a step with the time of the line before it, as the lines of one burst have.
func (c *Console) Same(by int, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write(by, text)
}

func (c *Console) line(by int, text string) {
	c.at = c.at.Add(time.Second)
	if c.now != nil {
		c.at = c.now()
	}
	c.write(by, text)
}

func (c *Console) write(by int, text string) {
	if by == 0 {
		fmt.Fprintln(&c.text, html.EscapeString(text))
		fmt.Fprintln(&c.plain, text)
		return
	}
	if c.Untimed {
		fmt.Fprintln(&c.plain, text)
		fmt.Fprintf(&c.text, "<span class=\"pipeline-node-%d\">%s\n</span>", by, html.EscapeString(text))
		return
	}
	stamp := c.at.UTC().Format("2006-01-02T15:04:05.000Z")
	fmt.Fprintf(&c.plain, "[%s] %s\n", stamp, text)
	fmt.Fprintf(&c.text, "<span class=\"pipeline-node-%d\"><span class=\"timestamp\"><b>%s</b> </span>"+
		"<span style=\"display: none\">[%s]</span> %s\n</span>", by, c.at.Format(time.TimeOnly),
		stamp, html.EscapeString(text))
}

// Plan prints the line that declares what the pipeline runs.
func (c *Console) Plan(plan string) { c.Step(0, "souschef-plan "+plan) }

// Branch opens a parallel branch.
func (c *Console) Branch(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.parallel == 0 {
		c.parallel = c.open(c.last+1, 0, "parallel", "")
	}
	id := c.open(c.last+1, c.parallel, "{ (Branch: "+name+")", "Branch: "+name)
	c.blocks = append(c.blocks, &block{id: id, node: id, branch: name})
	return id
}

// Stage opens a stage in a branch, or in none when in is zero, once the stage before it there has ended. It runs on a
// machine; when that is empty it has the machine of its branch, or still waits for one.
func (c *Console) Stage(in int, name, machine string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stage(in, name)
	if machine != "" {
		c.on(s, machine)
	}
	return s.id
}

// On gives a stage, or a branch outside its stages, the machine that it waited for.
func (c *Console) On(stage int, machine string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.on(c.block(stage), machine)
}

func (c *Console) on(s *block, machine string) {
	s.node = c.open(c.last+1, s.id, "node", "")
	c.line(s.node, "Running on "+machine+" in /w")
}

func (c *Console) stage(in int, name string) *block {
	c.closeIn(in)
	around := in
	if b := c.block(in); b != nil {
		around = b.node
	}
	id := c.open(c.last+1, around, "{ ("+name+")", name)
	s := &block{id: id, in: in, node: id, stage: name, opened: c.at}
	if c.now != nil {
		s.opened = c.now()
	}
	c.blocks = append(c.blocks, s)
	return s
}

// Skip opens and closes a stage that Jenkins skips, for a reason in its words: "earlier failure(s)" or "when
// conditional".
func (c *Console) Skip(in int, name, why string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stage(in, name)
	c.line(0, `Stage "`+name+`" skipped due to `+why)
	c.node(c.last+1, s.id, "getContext", "")
	if why == "earlier failure(s)" {
		s.status = failed
	}
	c.close(s)
}

// Step runs a shell step in a stage, or in none when in is zero; it prints the lines.
func (c *Console) Step(in int, lines ...string) int { return c.step(in, "sh", lines) }

// Archive runs a step that archives files. It prints the lines: "Archiving artifacts", and what more it has to say.
func (c *Console) Archive(in int, lines ...string) int { return c.step(in, "archiveArtifacts", lines) }

// Checkout checks a commit out. Of its message Jenkins prints what stands before the first empty line, in one line. In no
// stage and no branch it is the checkout that reads the pipeline, whose lines are in no node.
func (c *Console) Checkout(in int, commit, message string) {
	paragraph, _, _ := strings.Cut(message, "\n\n")
	lines := []string{
		"Checking out Revision " + commit + " (refs/remotes/origin/main)",
		`Commit message: "` + strings.ReplaceAll(paragraph, "\n", " ") + `"`,
	}
	if in != 0 {
		c.step(in, "checkout", lines)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.commit = commit
	if in == 0 {
		for _, l := range lines {
			c.line(0, l)
		}
	}
}

func (c *Console) step(in int, name string, lines []string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.last + 1
	if s := c.block(in); s != nil {
		s.steps = append(s.steps, &step{id: id, status: success})
		in = s.node
	}
	c.node(id, in, name, "")
	for _, l := range lines {
		c.line(id, l)
	}
	return id
}

func (c *Console) block(id int) *block {
	if i := slices.IndexFunc(c.blocks, func(b *block) bool { return b.id == id }); i >= 0 {
		return c.blocks[i]
	}
	return nil
}

// Fail makes a step fail with an exit status, and its stage with it. The step prints nothing of that. Given a stage, no
// step of it is named.
func (c *Console) Fail(id, status int) {
	c.breaks(id, failed)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.exit = cmp.Or(c.exit, status)
}

// Omit leaves a stage out of Jenkins' summary from now on. Jenkins does that for a moment when a run ends.
func (c *Console) Omit(stage int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.block(stage).omitted = true
}

// Abort stops a step, and its stage with it. Given a stage, no step of it is named.
func (c *Console) Abort(id int) { c.breaks(id, aborted) }

// Catch makes a step fail in a way that the pipeline catches, so that its stage goes on.
func (c *Console) Catch(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, s := c.find(id)
	s.status = failed
}

func (c *Console) breaks(id int, status string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, s := c.find(id)
	if s != nil {
		s.status = status
	}
	b.status = cmp.Or(b.status, status)
}

// find gives the step of an id with the stage it is in, or the stage of that id.
func (c *Console) find(id int) (*block, *step) {
	for _, b := range c.blocks {
		if b.id == id {
			return b, nil
		}
		for _, s := range b.steps {
			if s.id == id {
				return b, s
			}
		}
	}
	panic(fmt.Sprintf("the mock console has no stage or step %d", id))
}

// waits says whether a stage, or a branch that takes a machine before its first stage, still has no machine. It gives the
// name of the stage; that of a branch is empty, as Jenkins does not tell it.
func (c *Console) waits(stage int) (name string, waits bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.block(stage)
	return b.stage, !b.over && b.node == b.id
}

// End closes a branch or a stage, with what is open in it, while the run goes on.
func (c *Console) End(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.close(c.block(id))
}

func (c *Console) closeIn(in int) {
	for _, b := range c.blocks {
		if b.stage != "" && b.in == in && !b.over {
			c.close(b)
		}
	}
}

func (c *Console) close(b *block) {
	if b.over {
		return
	}
	c.closeIn(b.id)
	b.over, b.ended = true, c.at
	id := c.last + 1
	c.node(id, 0, "}", fmt.Sprintf(`startId="%d"`, b.id))
	broken := func(o *block) bool { return o.in == b.id && o.status != "" }
	if b.branch != "" && slices.ContainsFunc(c.blocks, broken) {
		c.line(id, "Failed in branch "+b.branch)
	}
}

// finish closes all that is open and writes the end of the console for a result in Jenkins' words.
func (c *Console) finish(result string) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range c.blocks {
		if b.in == 0 {
			c.close(b)
		}
	}
	c.node(c.last+1, 0, "End of Pipeline", `startId="0"`)
	if result == "FAILURE" {
		c.line(0, fmt.Sprintf("ERROR: script returned exit code %d", cmp.Or(c.exit, 1)))
	}
	c.line(0, "Finished: "+result)
	return c.at
}

// checkedOut is the commit that the run checked out last.
func (c *Console) checkedOut() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cmp.Or(c.commit, Commit)
}

// stages are the stages as Jenkins' summary of the run has them.
func (c *Console) stages() []object {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []object{}
	for _, b := range c.blocks {
		if b.stage != "" && !b.omitted {
			out = append(out, c.view(b))
		}
	}
	return out
}

// summary is one stage with its steps; nil when there is none of that id.
func (c *Console) summary(id string) object {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.blocks, func(b *block) bool { return b.stage != "" && strconv.Itoa(b.id) == id })
	if i < 0 {
		return nil
	}
	b := c.blocks[i]
	steps := []object{}
	for _, s := range b.steps {
		steps = append(steps, object{"id": strconv.Itoa(s.id), "status": s.status})
	}
	out := c.view(b)
	out["stageFlowNodes"] = steps
	return out
}

// view is a stage in Jenkins' summary. Of the stages that are open at once, in branches beside each other, only the one
// that started last is said to go on; each other one reads as if it had ended well.
func (c *Console) view(b *block) object {
	status, ended := cmp.Or(b.status, success), b.ended
	if !b.over {
		status, ended = success, c.at
		if last := slices.IndexFunc(c.blocks, func(o *block) bool { return o.stage != "" && o.id > b.id }); last < 0 {
			status = "IN_PROGRESS"
		}
	}
	return object{
		"id": strconv.Itoa(b.id), "name": b.stage, "status": status,
		"startTimeMillis": b.opened.UnixMilli(), "durationMillis": ended.Sub(b.opened).Milliseconds(),
	}
}
