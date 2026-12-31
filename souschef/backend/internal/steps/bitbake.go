package steps

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
)

// Count is how far something has got.
type Count struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// Parse is what reading the recipes took.
type Parse struct {
	Files  int `json:"files"`
	Cached int `json:"cached"`
	Parsed int `json:"parsed"`
}

// Sstate is what a call wanted from the cache and where it found it.
type Sstate struct {
	Wanted  int `json:"wanted"`
	Local   int `json:"local"`
	Mirrors int `json:"mirrors"`
	Missed  int `json:"missed"`
	Current int `json:"current"`
}

// Summary is BitBake's closing count of its tasks.
type Summary struct {
	Attempted int `json:"attempted"`
	NotRerun  int `json:"notRerun"`
	Failed    int `json:"failed"`
}

// Running is a task that has started and not ended.
type Running struct {
	Recipe string       `json:"recipe"`
	Task   string       `json:"task"`
	Since  console.Time `json:"since"`
}

// Push is what a push of new objects to the cache reported.
type Push struct {
	Scanned  int `json:"scanned"`
	Uploaded int `json:"uploaded"`
	Present  int `json:"present"`
	Failed   int `json:"failed"`
}

// BitBake is where a BitBake call stands, as far as its console says.
type BitBake struct {
	Phase    string    `json:"phase"`
	Parse    *Parse    `json:"parse"`
	Sstate   *Sstate   `json:"sstate"`
	Setscene *Count    `json:"setscene"`
	Tasks    *Count    `json:"tasks"`
	Summary  *Summary  `json:"summary"`
	Running  []Running `json:"running"`
	Failed   []string  `json:"failedTasks"`
	// Warnings and Errors hold the first few, each once; the counts are of all.
	Warnings     []string `json:"warnings"`
	Errors       []string `json:"errors"`
	WarningCount int      `json:"warningCount"`
	ErrorCount   int      `json:"errorCount"`

	machine string
}

const (
	phaseStarting = "starting"
	phaseParsing  = "parsing recipes"
	phaseInit     = "initialising tasks"
	phaseSetscene = "setscene"
	phaseTasks    = "running tasks"
	phaseFinished = "finished"

	maxWarnings = 3
	maxErrors   = 5
	// brief is how much of one message is kept, in characters.
	brief = 200
)

var (
	kasPrefix   = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d - (\w+)\s+- `)
	parsedLine  = regexp.MustCompile(`Parsing of (\d+) .bb files complete \((\d+) cached, (\d+) parsed\)`)
	machineLine = regexp.MustCompile(`^MACHINE\s+= "(.+)"`)
	sstateLine  = regexp.MustCompile(`Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+) Current (\d+) `)
	countLine   = regexp.MustCompile(`NOTE: Running (setscene |noexec )?task (\d+) of (\d+)`)
	taskLine    = regexp.MustCompile(`NOTE: recipe (\S+): task (\S+): (Started|Succeeded|Failed|Skipped)`)
	summaryLine = regexp.MustCompile(
		`NOTE: Tasks Summary: Attempted (\d+) tasks of which (\d+) didn't need to be rerun and (?:all succeeded|(\d+) tasks? failed)`)
	pushLine = regexp.MustCompile(
		`sstate push to \S+: scanned (\d+); uploaded (\d+) \([^)]*\); already present (\d+); failed (\d+)`)
)

// numbers are a match's groups as numbers; a group that is absent or no number is zero.
func numbers(m []string) []int {
	out := make([]int, len(m))
	for i := range m {
		if n, err := strconv.Atoi(m[i]); err == nil {
			out[i] = n
		}
	}
	return out
}

// recipeOf is the recipe of a name-version-revision.
func recipeOf(full string) string {
	parts := strings.Split(full, "-")
	if len(parts) < 3 {
		return full
	}
	return strings.Join(parts[:len(parts)-2], "-")
}

func isBitBake(lines []console.Line) bool {
	return slices.ContainsFunc(lines, func(l console.Line) bool {
		return strings.Contains(l.Text, "Sstate summary:") || strings.HasPrefix(l.Text, "BB_VERSION ") ||
			strings.Contains(l.Text, "NOTE: Running ") && countLine.MatchString(l.Text)
	})
}

func readPush(lines []console.Line) *Push {
	for _, l := range lines {
		if !strings.Contains(l.Text, "sstate push to ") {
			continue
		}
		if m := pushLine.FindStringSubmatch(l.Text); m != nil {
			n := numbers(m)
			return &Push{n[1], n[2], n[3], n[4]}
		}
	}
	return nil
}

func readBitBake(lines []console.Line) *BitBake {
	b := &BitBake{Phase: phaseStarting, Running: []Running{}, Failed: []string{}, Warnings: []string{}, Errors: []string{}}
	seen := map[string]bool{}
	for _, l := range lines {
		text, level := l.Text, ""
		if m := kasPrefix.FindStringSubmatch(text); m != nil {
			text, level = text[len(m[0]):], m[1]
		}
		b.setup(text)
		b.work(text, l.At)
		b.problem(text, level, seen)
	}
	return b
}

// setup reads what comes before the tasks.
func (b *BitBake) setup(text string) {
	switch {
	case strings.Contains(text, "Loading cache...done.") && b.Phase == phaseStarting:
		b.Phase = phaseParsing
	case strings.Contains(text, "Parsing recipes...done.") && b.Phase == phaseParsing:
		b.Phase = phaseInit
	case strings.HasPrefix(text, "MACHINE "):
		if m := machineLine.FindStringSubmatch(text); m != nil {
			b.machine = m[1]
		}
	case strings.Contains(text, ".bb files complete"):
		if m := parsedLine.FindStringSubmatch(text); m != nil {
			n := numbers(m)
			b.Parse, b.Phase = &Parse{n[1], n[2], n[3]}, phaseInit
		}
	}
	if m := sstateLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		b.Sstate, b.Phase = &Sstate{n[1], n[2], n[3], n[4], n[5]}, phaseInit
	}
}

// work reads the tasks and the closing count.
func (b *BitBake) work(text string, at console.Time) {
	if !strings.Contains(text, "NOTE: ") {
		return
	}
	if m := countLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		if m[1] == "setscene " {
			b.Setscene, b.Phase = &Count{n[2], n[3]}, phaseSetscene
		} else {
			b.Tasks, b.Phase = &Count{n[2], n[3]}, phaseTasks
		}
	} else if m := taskLine.FindStringSubmatch(text); m != nil {
		recipe, task := recipeOf(m[1]), m[2]
		b.Running = slices.DeleteFunc(b.Running, func(r Running) bool { return r.Recipe == recipe && r.Task == task })
		switch m[3] {
		case "Started":
			b.Running = append(b.Running, Running{recipe, task, at})
		case "Failed":
			b.Failed = append(b.Failed, recipe+":"+task)
		}
	} else if m := summaryLine.FindStringSubmatch(text); m != nil {
		n := numbers(m)
		b.Summary, b.Phase = &Summary{n[1], n[2], n[3]}, phaseFinished
	}
}

// problem counts a warning or an error once however often it repeats.
func (b *BitBake) problem(text, level string, seen map[string]bool) {
	isError := strings.HasPrefix(text, "ERROR:") || level == "ERROR" || level == "CRITICAL"
	if !isError && !strings.HasPrefix(text, "WARNING:") && level != "WARNING" || seen[text] {
		return
	}
	seen[text] = true
	list, count, most := &b.Warnings, &b.WarningCount, maxWarnings
	if isError {
		list, count, most = &b.Errors, &b.ErrorCount, maxErrors
	}
	*count++
	if len(*list) < most {
		*list = append(*list, cut(text))
	}
}

func cut(text string) string {
	if r := []rune(text); len(r) > brief {
		return string(r[:brief]) + "…"
	}
	return text
}
