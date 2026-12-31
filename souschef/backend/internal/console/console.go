package console

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// node is one pipeline node: a block that opens, when start is its own id, or a step.
type node struct {
	id, start, parent int
	label, name       string
	lines             []Line
	failed            bool
}

// Revision is what a stage checked out.
type Revision struct{ Commit, Message string }

// Step is one step of a stage and the lines it wrote.
type Step struct {
	// ID is the pipeline node's, stable for the life of the run.
	ID int
	// Command is what a shell step ran, or the step's own name.
	Command string
	Lines   []Line
	Failed  bool
}

// Stage is one stage of a run and the steps in it.
type Stage struct {
	ID   int
	Name string
	// Branch is the parallel branch it ran in, and Agent the machine; empty when there is none.
	Branch, Agent string
	Revision      Revision
	Skipped       bool
	// Ended says that Jenkins closed the stage, whatever its stage summary says.
	Ended       bool
	Steps       []Step
	First, Last Time
}

const (
	branchLabel = "Branch: "
	// leading is how many lines of a shell step can be the echo of its commands.
	leading = 12
)

var (
	planLine   = regexp.MustCompile(`^bench-plan (\{.*\})\s*$`)
	skipLine   = regexp.MustCompile(`^Stage "(.+)" skipped`)
	agentLine  = regexp.MustCompile(`^Running on (\S+)`)
	commitLine = regexp.MustCompile(`^Checking out Revision (\w{7,40}) \(.*\)`)
	wordsLine  = regexp.MustCompile(`^Commit message: "(.*)"$`)
)

// Console is a run's console as far as it has been read.
type Console struct {
	reader  reader
	nodes   map[int]*node
	outside []Line
	ended   map[int]bool
	// skipped are the names of the stages that Jenkins said it skipped; one of the same name can have run.
	skipped map[string]bool
	// agents and revisions are kept with the stage they were named in, or the block around it.
	agents    map[int]string
	revisions map[int]Revision
	// Revision is the first checkout of the run.
	Revision Revision
	// Plan is the JSON of the pipeline's bench-plan line.
	Plan string
}

// New is a console of which nothing has been read.
func New() *Console {
	return &Console{
		nodes: map[int]*node{}, ended: map[int]bool{}, skipped: map[string]bool{}, agents: map[int]string{},
		revisions: map[int]Revision{},
	}
}

// Read takes the next chunk of the annotated console.
func (c *Console) Read(chunk string) {
	for _, e := range c.reader.feed(chunk) {
		if n := e.opens; n != nil {
			if n.start != 0 && n.start != n.id {
				c.ended[n.start] = true
			}
			if c.nodes[n.id] == nil {
				c.nodes[n.id] = n
			}
			continue
		}
		n := c.nodes[e.by]
		if n == nil {
			c.outside = append(c.outside, e.Line)
		} else {
			n.lines = append(n.lines, e.Line)
		}
		c.notice(e.Text, n)
	}
}

// notice keeps what a line says about the run or the stage that wrote it.
func (c *Console) notice(text string, n *node) {
	switch {
	case c.Plan == "" && strings.HasPrefix(text, "bench-plan "):
		if m := planLine.FindStringSubmatch(text); m != nil {
			c.Plan = m[1]
		}
	case strings.HasPrefix(text, "Stage "):
		if m := skipLine.FindStringSubmatch(text); m != nil {
			c.skipped[m[1]] = true
		}
	case n == nil:
	case strings.HasPrefix(text, "Running on "):
		if m := agentLine.FindStringSubmatch(text); m != nil {
			c.agents[c.block(n)] = m[1]
		}
	case strings.HasPrefix(text, "Checking out Revision "):
		if m := commitLine.FindStringSubmatch(text); m != nil {
			c.revisions[c.block(n)] = Revision{Commit: m[1]}
			c.Revision.Commit = cmp.Or(c.Revision.Commit, m[1])
		}
	case strings.HasPrefix(text, "Commit message: "):
		if m := wordsLine.FindStringSubmatch(text); m != nil {
			if own, ok := c.revisions[c.block(n)]; ok {
				c.revisions[c.block(n)] = Revision{own.Commit, m[1]}
			}
			c.Revision.Message = cmp.Or(c.Revision.Message, m[1])
		}
	case strings.HasPrefix(text, "ERROR: script returned exit code "):
		n.failed = true
	}
}

func (n *node) isStage() bool {
	return n.label != "" && n.start == n.id && strings.HasPrefix(n.name, "{ (") && !strings.HasPrefix(n.label, branchLabel)
}

// around walks from a node outwards, the node itself first.
func (c *Console) around(id int) func(yield func(*node) bool) {
	return func(yield func(*node) bool) {
		for n := c.nodes[id]; n != nil && yield(n) && n.parent != n.id; n = c.nodes[n.parent] {
		}
	}
}

func (c *Console) stageOf(id int) int {
	for n := range c.around(id) {
		if n.isStage() {
			return n.id
		}
	}
	return 0
}

// block is the stage a node is in, or else the nearest block, such as `node`, that it is or is in.
func (c *Console) block(n *node) int {
	if stage := c.stageOf(n.id); stage != 0 {
		return stage
	}
	at := n.id
	for up := range c.around(n.id) {
		at = up.id
		if up.start != 0 {
			break
		}
	}
	return at
}

// stage is a stage with what the blocks around it say of it.
func (c *Console) stage(n *node, over bool) Stage {
	s := Stage{ID: n.id, Name: n.label, Ended: over || c.ended[n.id]}
	for up := range c.around(n.id) {
		s.Agent = cmp.Or(s.Agent, c.agents[up.id])
		if s.Revision.Commit == "" {
			s.Revision = c.revisions[up.id]
		}
		if branch, ok := strings.CutPrefix(up.label, branchLabel); ok && s.Branch == "" {
			s.Branch = branch
		}
	}
	return s
}

// Stages are the run's stages in the order they opened. In a run that is over every stage has ended.
func (c *Console) Stages(over bool) []Stage {
	var stages []Stage
	at := map[int]int{}
	nodes := slices.SortedFunc(maps.Values(c.nodes), func(a, b *node) int { return cmp.Compare(a.id, b.id) })
	for _, n := range nodes {
		if !n.isStage() {
			continue
		}
		at[n.id] = len(stages)
		stages = append(stages, c.stage(n, over))
	}
	for _, n := range nodes {
		i, in := at[c.stageOf(n.id)]
		if !in {
			continue
		}
		s := &stages[i]
		for _, l := range n.lines {
			if l.At != 0 {
				s.First, s.Last = min(cmp.Or(s.First, l.At), l.At), max(s.Last, l.At)
			}
		}
		if n.name == "getContext" {
			s.Skipped = c.skipped[s.Name]
		} else if n.start == 0 {
			s.Steps = append(s.Steps, c.Step(n.id))
		}
	}
	// The line about a skipped stage is in no node, so it tells only the name; the stage itself has a getContext and no step.
	for i := range stages {
		stages[i].Skipped = stages[i].Skipped && len(stages[i].Steps) == 0
	}
	return stages
}

// node is a node of the console, or one that wrote nothing.
func (c *Console) node(id int) *node { return cmp.Or(c.nodes[id], &node{id: id}) }

// Step is one step by its id.
func (c *Console) Step(id int) Step {
	n := c.node(id)
	return Step{ID: n.id, Command: n.command(), Lines: n.lines, Failed: n.failed}
}

// command is what a step ran: a shell step echoes its commands, substitutions first and the command itself last.
func (n *node) command() string {
	command := n.name
	if n.name != "sh" {
		return command
	}
	for _, l := range n.lines[:min(leading, len(n.lines))] {
		text, echoed := strings.CutPrefix(l.Text, "+ ")
		if !echoed {
			break
		}
		command = text
	}
	return command
}

// Text is what one step wrote, or the whole console when step is zero.
func (c *Console) Text(step int) []string {
	var out []string
	add := func(lines []Line) {
		for _, l := range lines {
			out = append(out, l.Text)
		}
	}
	if step != 0 {
		add(c.node(step).lines)
		return out
	}
	add(c.outside)
	for _, id := range slices.Sorted(maps.Keys(c.nodes)) {
		add(c.nodes[id].lines)
	}
	return out
}
