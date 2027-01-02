package console_test

import (
	"reflect"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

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
	stages := read.Stages(false)
	if len(stages) != 1 || !stages[0].Skipped || !stages[0].Ended || stages[0].Agent != "bigbox" {
		t.Errorf("stages %+v", stages)
	}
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
	stages := read.Stages(true)
	if len(stages) != 1 || len(stages[0].Steps) != 1 || stages[0].Steps[0].Command != "one" {
		t.Errorf("stages %+v", stages)
	}
}

func TestMarkupThatIsNoNodeAndNoOutputIsPassedOver(t *testing.T) {
	c := &mock.Console{}
	c.Block(2, 0, "{ (compile)", "compile")
	c.Node(3, 2, "sh", "")
	read := console.New()
	read.Read(c.String() + `<span class="pipeline-node-3"><span class="other">bold</span> text` + "\n</span>")
	if got := read.Stages(true)[0].Steps[0].Lines; len(got) != 1 {
		t.Errorf("lines %+v", got)
	}
}

// The text comes from outside, so a tag that closes nothing must not stop the reader.
func TestATagThatClosesNothingIsPassedOver(t *testing.T) {
	c := &mock.Console{}
	c.Step(c.Stage(0, "compile", "bigbox"), "+ one", "two")
	whole, stray := console.New(), console.New()

	whole.Read(c.String())
	stray.Read("</span>" + c.String())

	got, want := stray.Stages(true), whole.Stages(true)
	if len(want) != 1 || len(want[0].Steps) != 1 || !reflect.DeepEqual(got, want) {
		t.Errorf("stages with the stray tag %+v, want %+v", got, want)
	}
}
