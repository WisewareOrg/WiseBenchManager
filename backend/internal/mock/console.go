package mock

import (
	"fmt"
	"html"
	"strings"
	"sync"
	"time"
)

// Console writes a console as Jenkins annotates it. A line of a Run has the time it is written at; on a console of its
// own every line is a second after the one before.
type Console struct {
	mu   sync.Mutex
	text strings.Builder
	at   time.Time
	now  func() time.Time
}

// String is what was written.
func (c *Console) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.text.String()
}

// Node opens a step.
func (c *Console) Node(id, in int, name, more string) {
	if in != 0 {
		more += fmt.Sprintf(` enclosingId="%d"`, in)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(&c.text, "<span class=\"pipeline-new-node\" nodeId=\"%d\" %s>[Pipeline] %s\n</span>", id, more, name)
}

// Block opens a block, such as a branch.
func (c *Console) Block(id, in int, name, label string) {
	more := fmt.Sprintf(`startId="%d"`, id)
	if label != "" {
		more += ` label="` + label + `"`
	}
	c.Node(id, in, name, more)
}

// Line writes a line of a step.
func (c *Console) Line(by int, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(time.Second)
	if c.now != nil {
		c.at = c.now()
	}
	fmt.Fprintf(&c.text, "<span class=\"pipeline-node-%d\"><span class=\"timestamp\"><b>%s</b> </span>"+
		"<span style=\"display: none\">[%s]</span> %s\n</span>", by, c.at.Format(time.TimeOnly),
		c.at.UTC().Format("2006-01-02T15:04:05.000Z"), html.EscapeString(text))
}

// Stage opens a stage on a machine and gives the id its steps start after.
func (c *Console) Stage(id, in int, name, agent string) int {
	c.Block(id, in, "{ ("+name+")", name)
	c.Block(id+1, id, "node", "")
	c.Line(id+1, "Running on "+agent+" in /w")
	return id + 1
}

// Checkout checks the commit out.
func (c *Console) Checkout(id, in int) {
	c.Node(id, in, "checkout", "")
	c.Line(id, "Checking out Revision "+Commit+" (refs/remotes/origin/main)")
	c.Line(id, `Commit message: "feat: riper"`)
}

// Step runs a shell step that prints the lines.
func (c *Console) Step(id, in int, lines ...string) {
	c.Node(id, in, "sh", "")
	for _, l := range lines {
		c.Line(id, l)
	}
}
