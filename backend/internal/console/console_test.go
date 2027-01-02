package console_test

import (
	"fmt"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// written is each step of each stage, with the lines it wrote.
func written(c *console.Console) []string {
	var out []string
	for _, stage := range c.Stages(true) {
		for _, step := range stage.Steps {
			said := stage.Name + ", " + step.Command + ":"
			for _, line := range step.Lines {
				said += " " + line.Text
			}
			out = append(out, said)
		}
	}
	return out
}

func TestAStageThatJenkinsSaysItSkippedIsSkipped(t *testing.T) {
	c := &mock.Console{}
	c.Block(2, 0, "node", "")
	c.Line(2, "Running on bigbox in /w")
	c.Block(4, 2, "{ (deploy)", "deploy")
	c.Line(0, `Stage "deploy" skipped due to when conditional`)
	c.Node(6, 4, "getContext", "")
	c.Node(5, 2, "// stage", `startId="4"`)
	read := console.New()

	read.Read(c.String())

	var got []string
	for _, s := range read.Stages(false) {
		got = append(got, fmt.Sprintf("%s on %s, skipped: %t, ended: %t", s.Name, s.Agent, s.Skipped, s.Ended))
	}
	test.Same(t, "the stages", got, []string{"deploy on bigbox, skipped: true, ended: true"})
}

func TestAMachineKeepsItsWholeName(t *testing.T) {
	for says, want := range map[string]string{
		"Running on bigbox in /w":                   "bigbox",
		"Running on Built-In Node in /var/jenkins":  "Built-In Node",
		"Running on board 3 in /w":                  "board 3",
		"Running on board in lab in /w":             "board in lab",
		"Running on bigbox in /w/apples in a field": "bigbox",
		`Running on oven 2 in C:\w`:                 "oven 2",
	} {
		c := &mock.Console{}
		c.Block(2, 0, "{ (compile)", "compile")
		c.Line(2, says)
		read := console.New()

		read.Read(c.String())

		test.Same(t, says, read.Stages(false)[0].Agent, want)
	}
}

func TestAStepIsInTheNearestBlockOpenAroundIt(t *testing.T) {
	c := &mock.Console{}
	c.Block(2, 0, "{ (compile)", "compile")
	c.Block(3, 2, "node", "")
	c.Node(4, 3, "sh", "")
	c.Line(4, "+ one")
	read := console.New()

	read.Read(c.String())

	test.Same(t, "the steps", written(read), []string{"compile, one: + one"})
}

func TestMarkupThatIsNoNodeAndNoOutputIsPassedOver(t *testing.T) {
	c := &mock.Console{}
	c.Block(2, 0, "{ (compile)", "compile")
	c.Node(3, 2, "sh", "")
	read := console.New()

	read.Read(c.String() + `<span class="pipeline-node-3"><span class="other">bold</span> text` + "\n</span>")

	test.Same(t, "the steps", written(read), []string{"compile, sh: bold text"})
}

// The text comes from outside, so a tag that closes nothing must not stop the reader.
func TestATagThatClosesNothingIsPassedOver(t *testing.T) {
	c := &mock.Console{}
	c.Step(c.Stage(0, "compile", "bigbox"), "+ one", "two")
	read := console.New()

	read.Read("</span>" + c.String())

	test.Same(t, "the steps", written(read), []string{"compile, one: + one two"})
}
