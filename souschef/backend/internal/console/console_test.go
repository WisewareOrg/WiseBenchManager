package console_test

import (
	"slices"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/mock"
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

func TestAStepIsInTheNearestBlockOpenAroundIt(t *testing.T) {
	c := &mock.Console{}
	c.Block(2, 0, "node", "")
	c.Node(3, 2, "sh", "")
	c.Line(3, "+ one")
	read := console.New()
	read.Read(c.String())
	if got := read.Step(3).Lines; len(got) != 1 || got[0].Text != "+ one" {
		t.Errorf("step %+v", got)
	}
}

func TestTextIsWhatOneStepWroteOrTheWholeConsoleInOrder(t *testing.T) {
	c := &mock.Console{}
	c.Node(1, 0, "echo", "")
	c.Line(1, "first")
	c.Node(2, 0, "sh", "")
	c.Line(2, "second")
	read := console.New()
	read.Read(c.String())
	if got := read.Text(0); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("whole: %q", got)
	}
	if got := read.Text(2); !slices.Equal(got, []string{"second"}) {
		t.Errorf("step: %q", got)
	}
}

func TestMarkupThatIsNoNodeAndNoOutputIsPassedOver(t *testing.T) {
	read := console.New()
	read.Read(`<span class="pipeline-new-node" nodeId="1">[Pipeline] sh` + "\n</span>" +
		`<span class="pipeline-node-1"><span class="other">bold</span> text` + "\n</span>")
	if got := read.Text(1); len(got) != 1 {
		t.Errorf("text %q", got)
	}
}
