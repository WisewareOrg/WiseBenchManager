package steps

import (
	"regexp"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/words"
)

const (
	maxWarnings = 3
	maxErrors   = 5
	// brief is how much of one message is shown, in characters.
	brief = 200
)

// View is the step as the pages show it.
func (s *Step) View() boundary.StepView {
	v := boundary.StepView{
		ID: s.ID, Name: words.Command(s.Command), LineCount: s.Lines, StartedAt: s.Started, EndedAt: s.Ended,
		LastAt: s.Last, State: s.State,
	}
	if s.BitBake != nil {
		v.Bitbake = viewOf(s.BitBake)
	}
	if s.Pytest != nil {
		v.Pytest = s.Pytest.view()
	}
	return v
}

func viewOf(c *bitbake.Call) *boundary.BitBake {
	v := &boundary.BitBake{
		Phase: c.Phase, Parse: c.Parse, Sstate: c.Sstate, Setscene: c.Setscene, Tasks: c.Tasks, Summary: c.Summary,
		Running: []boundary.RunningTask{}, FailedTasks: []string{}, Warnings: []string{}, Errors: []string{},
	}
	for _, t := range c.Running {
		v.Running = append(v.Running, boundary.RunningTask{Recipe: t.Recipe, Task: "do_" + t.Name, Since: t.Start})
	}
	for _, t := range c.Ran {
		if t.Failed {
			v.FailedTasks = append(v.FailedTasks, t.Recipe+":do_"+t.Name)
		}
	}
	for _, i := range c.Issues {
		list, count, most := &v.Warnings, &v.WarningCount, maxWarnings
		if i.Level == "ERROR" {
			list, count, most = &v.Errors, &v.ErrorCount, maxErrors
		}
		*count++
		if len(*list) < most {
			*list = append(*list, cut(i.Text))
		}
	}
	return v
}

func cut(text string) string {
	if r := []rune(text); len(r) > brief {
		return string(r[:brief]) + "…"
	}
	return text
}

func (p *Pytest) view() *boundary.Pytest {
	v := &boundary.Pytest{
		Deselected: p.Deselected, Selected: p.Selected, Tests: []boundary.TestRow{}, Files: []boundary.TestFile{},
		Unnamed: []boundary.UnnamedFailure{},
	}
	if p.Counts != nil {
		v.Counts = &p.Counts
	}
	for _, t := range p.Tests {
		suite, name, tag := words.Test(t.ID)
		v.Tests = append(v.Tests, boundary.TestRow{
			ID: t.ID, Suite: suite, Name: name, Tag: tag, State: Cell(t.Outcome), T0: t.Started, Ms: t.Took,
			Message: t.Message, Summary: t.Brief,
		})
	}
	for _, f := range p.Files {
		suite, _, _ := words.Test(f.Name)
		file := boundary.TestFile{File: f.Name, Suite: suite, Results: []boundary.CellState{}}
		for _, r := range f.Results {
			file.Results = append(file.Results, Cell(r))
		}
		v.Files = append(v.Files, file)
	}
	for _, u := range p.Unnamed {
		named := u.Named()
		v.Unnamed = append(v.Unnamed, boundary.UnnamedFailure{
			ID: named.ID, Name: named.Name, Tag: named.Tag, Message: u.Message, Summary: u.Brief,
		})
	}
	return v
}

// Named is the failure under the name of its test: its heading is Class.test, and the class is left out.
func (u Unnamed) Named() boundary.NamedTest {
	head, _, _ := strings.Cut(u.Heading, "[")
	_, name, tag := words.Test(u.Heading[strings.LastIndex(head, ".")+1:])
	return boundary.NamedTest{ID: u.Heading, Name: name, Tag: tag}
}

// Cell is an outcome as the pages draw it.
func Cell(outcome string) boundary.CellState {
	switch outcome {
	case Errored, Failed:
		return boundary.CellStateFailed
	case XFailed, Skipped:
		return boundary.CellStateSkipped
	case Going:
		return boundary.CellStateRunning
	}
	return boundary.CellStatePassed
}

var pushLine = regexp.MustCompile(
	`^sstate push to \S+: scanned (\d+); uploaded (\d+) \([^)]*\); already present (\d+); failed (\d+)`)

func readPush(lines []console.Line) *boundary.CachePush {
	for _, l := range lines {
		if m := pushLine.FindStringSubmatch(l.Text); m != nil {
			n := numbers(m)
			return &boundary.CachePush{Scanned: n[1], Uploaded: n[2], Present: n[3], Failed: n[4]}
		}
	}
	return nil
}
