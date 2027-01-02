package console

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// node is one pipeline node: a block that opens, when start is its own id, or a step.
type node struct {
	id, start, parent int
	label, name       string
	lines             []Line
}

// Step is one step of a stage and the lines it wrote.
type Step struct {
	// ID is the pipeline node's, stable for the life of the run.
	ID int
	// Command is what a shell step ran, or the step's own name.
	Command string
	Lines   []Line
}

// Stage is one stage of a run and the steps in it.
type Stage struct {
	ID   int
	Name string
	// Branch is the parallel branch it ran in, and Agent the machine; empty when there is none.
	Branch, Agent string
	// Commit is what it checked out, or what was checked out around it; empty when there is none.
	Commit  string
	Skipped bool
	// Ended says that Jenkins closed the stage, whatever its stage summary says.
	Ended bool
	// Lost says that the log went before Jenkins closed the stage in it, so that nobody can read what else it wrote.
	Lost  bool
	Steps []Step
	// First is when it wrote its first line, or got its machine when it had to ask for one, and Last its latest line.
	First, Last Time
}

const (
	branchLabel = "Branch: "
	// leading is how many lines of a shell step can be the echo of its commands.
	leading = 12
)

var (
	planLine = regexp.MustCompile(`^souschef-plan (\{.*\})\s*$`)
	skipLine = regexp.MustCompile(`^Stage "(.+)" skipped`)
	// A machine's name can have spaces, and even an `in`; what follows it is the path of a folder.
	agentLine   = regexp.MustCompile(`^Running on (.+?) in \S*[/\\]`)
	commitLine  = regexp.MustCompile(`^Checking out Revision (\w{7,40}) \(.*\)`)
	messageLine = regexp.MustCompile(`^Commit message: "(.*)"$`)
)

// Console is a run's console as far as it has been read.
type Console struct {
	// Watched says that it is read while the run goes on, so that a line without a time has the time it arrived at.
	Watched bool
	// Lost says that Jenkins no longer has the log, and that it went before all of it was read.
	Lost bool

	reader reader
	nodes  map[int]*node
	ended  map[int]bool
	// skipped are the names of the stages that Jenkins said it skipped; one of the same name can have run.
	skipped map[string]bool
	// agents and commits are kept with the stage they were named in, or the block around it, and got is when an agent was.
	agents, commits map[int]string
	got             map[int]Time
	// Commits is all that the run checked out, the first one first.
	Commits []string
	// Messages has the first line of the message of each of them, as far as Jenkins printed it.
	Messages map[string]string
	// unsaid is the commit that a node checked out last, until its message comes; zero stands for no node.
	unsaid map[int]string
	// Plan is the JSON of the pipeline's souschef-plan line.
	Plan string
}

// New is a console of which nothing has been read.
func New() *Console {
	return &Console{
		nodes: map[int]*node{}, ended: map[int]bool{}, skipped: map[string]bool{}, agents: map[int]string{},
		commits: map[int]string{}, got: map[int]Time{}, Messages: map[string]string{}, unsaid: map[int]string{},
	}
}

// Read takes the next chunk of the annotated console.
func (c *Console) Read(chunk string) {
	arrived := Time(0)
	if c.Watched {
		arrived = Time(time.Now().UnixMilli())
	}
	for _, e := range c.reader.feed(chunk) {
		e.Heard = cmp.Or(e.At, arrived)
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
		if n != nil {
			n.lines = append(n.lines, e.Line)
		}
		c.notice(e.Line, n)
	}
}

// notice keeps what a line says about the run or the stage that wrote it.
func (c *Console) notice(l Line, n *node) {
	text := l.Text
	switch {
	case c.Plan == "" && strings.HasPrefix(text, "souschef-plan "):
		if m := planLine.FindStringSubmatch(text); m != nil {
			c.Plan = m[1]
		}
	case strings.HasPrefix(text, "Stage "):
		if m := skipLine.FindStringSubmatch(text); m != nil {
			c.skipped[m[1]] = true
		}
	case strings.HasPrefix(text, "Running on ") && n != nil:
		if m := agentLine.FindStringSubmatch(text); m != nil {
			at := c.block(n)
			c.agents[at], c.got[at] = m[1], l.At
		}
	case strings.HasPrefix(text, "Checking out Revision "):
		if m := commitLine.FindStringSubmatch(text); m != nil {
			c.Commits = append(c.Commits, m[1])
			c.unsaid[n.key()] = m[1]
			// What Jenkins checks out to read the pipeline is in no node.
			if n != nil {
				c.commits[c.block(n)] = m[1]
			}
		}
	case strings.HasPrefix(text, "Commit message: "):
		if m := messageLine.FindStringSubmatch(text); m != nil && c.unsaid[n.key()] != "" {
			c.Messages[c.unsaid[n.key()]] = m[1]
			delete(c.unsaid, n.key())
		}
	}
}

// key is the id of a node, and zero for none.
func (n *node) key() int {
	if n == nil {
		return 0
	}
	return n.id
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
	s := Stage{ID: n.id, Name: n.label, Ended: over || c.ended[n.id], Lost: c.Lost && !c.ended[n.id]}
	for up := range c.around(n.id) {
		s.Agent = cmp.Or(s.Agent, c.agents[up.id])
		s.Commit = cmp.Or(s.Commit, c.commits[up.id])
		if branch, ok := strings.CutPrefix(up.label, branchLabel); ok && s.Branch == "" {
			s.Branch = branch
		}
	}
	return s
}

// Closed says whether Jenkins has closed a parallel branch, however often the run opened one of that name.
func (c *Console) Closed(branch string) bool {
	opened, closed := 0, 0
	for _, n := range c.nodes {
		if n.label == branchLabel+branch {
			opened++
			if c.ended[n.id] {
				closed++
			}
		}
	}
	return opened > 0 && opened == closed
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
			s.Steps = append(s.Steps, Step{ID: n.id, Command: n.command(), Lines: n.lines})
		}
	}
	// The line about a skipped stage is in no node, so it tells only the name; the stage itself has a getContext and no step.
	for i := range stages {
		s := &stages[i]
		s.Skipped, s.First = s.Skipped && len(s.Steps) == 0, cmp.Or(c.got[s.ID], s.First)
	}
	return stages
}

// Steps are all the steps of the run, also those in no stage, in no order.
func (c *Console) Steps() []Step {
	var steps []Step
	for _, n := range c.nodes {
		if n.start == 0 {
			steps = append(steps, Step{ID: n.id, Command: n.command(), Lines: n.lines})
		}
	}
	return steps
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
