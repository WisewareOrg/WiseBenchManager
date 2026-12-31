package steps

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/souschef/backend/internal/console"
)

// How a test ended; Going while it has not.
const (
	Passed  = "passed"
	Failed  = "failed"
	Skipped = "skipped"
	Errored = "error"
	XFailed = "xfailed"
	XPassed = "xpassed"
	Going   = "running"
)

// Test is one test of a run that names its tests.
type Test struct {
	ID      string       `json:"id"`
	Outcome string       `json:"outcome"`
	Started console.Time `json:"t0"`
	// Took is in milliseconds; null when neither the console nor the test report says.
	Took    *int64   `json:"ms"`
	Message *string  `json:"message"`
	Brief   *Failure `json:"summary"`
	// Earlier is the last run of the same suite on the same board before this one that ran the test.
	Earlier *Earlier `json:"earlier"`

	output, failure []string
}

// Earlier is how a test went in an earlier run.
type Earlier struct {
	Job    string `json:"job"`
	Number int    `json:"number"`
	Failed bool   `json:"failed"`
}

// Failure is a failure in brief: the test's docstring, the line that failed and where.
type Failure struct {
	Doc   *string `json:"doc"`
	Call  *string `json:"call"`
	At    *string `json:"at"`
	Lines int     `json:"lines"`
}

// File is a test file and its results, from a run that names only files.
type File struct {
	File    string   `json:"file"`
	Results []string `json:"results"`
}

// Unnamed is a failure that no listed test claims.
type Unnamed struct {
	Name    string   `json:"name"`
	Message *string  `json:"message"`
	Brief   *Failure `json:"summary"`

	lines []string
}

// Pytest is what a pytest session has shown so far.
type Pytest struct {
	Deselected int `json:"deselected"`
	// Selected is how many tests the session will run; zero until it says.
	Selected int       `json:"selected"`
	Tests    []Test    `json:"tests"`
	Files    []File    `json:"files"`
	Unnamed  []Unnamed `json:"unnamed"`
	// Counts are the closing line's; null while there is none.
	Counts map[string]int `json:"counts"`
}

const maxFailureLines = 200

var (
	testID     = regexp.MustCompile(`^[^\s:\[]+\.py::[^\s\[]+`)
	resultLine = regexp.MustCompile(
		`^(PASSED|FAILED|SKIPPED|ERROR|XFAIL|XPASS)\b(?: \((.*?)\))?\s*(?:\[\s*\d+%\])?\s*$`)
	collectedLine = regexp.MustCompile(
		`^(?:collecting \.\.\. )?collected (\d+) items?(?: / (\d+) deselected)?(?: / (\d+) selected)?`)
	shortLine   = regexp.MustCompile(`^(?:FAILED|ERROR) (\S+\.py::\S+?(?:\[.*\])?) - (.*)$`)
	dotsLine    = regexp.MustCompile(`^(\S+\.py) ([.FsExX]+)\s*(?:\[\s*\d+%\])?$`)
	bannerLine  = regexp.MustCompile(`^=+ (.+?) =+$`)
	headingLine = regexp.MustCompile(`^_+ (.+?) _+$`)
	closing     = regexp.MustCompile(`\bin \d[\d.]*s\b`)
	counted     = regexp.MustCompile(`(\d+) (\w+)`)
	docstring   = regexp.MustCompile(`"""(.+?)(?:"""|$)`)
	ownPlace    = regexp.MustCompile(`^tests/\S+:\d+:`)
	raisedAt    = regexp.MustCompile(`^\S+\.py:\d+: \w+`)
	place       = regexp.MustCompile(`^\S+?:\d+`)

	outcomes = map[string]string{
		"PASSED": Passed, "FAILED": Failed, "SKIPPED": Skipped, "ERROR": Errored, "XFAIL": XFailed, "XPASS": XPassed,
	}
	dots = map[rune]string{'.': Passed, 'F': Failed, 's': Skipped, 'E': Errored, 'x': XFailed, 'X': XPassed}
)

const sessionStart = "test session starts"

func isPytest(lines []console.Line) bool {
	return slices.ContainsFunc(lines, func(l console.Line) bool { return strings.Contains(l.Text, sessionStart) })
}

// readID takes a test's id off the start of a line; brackets in it balance, so parameters stay whole.
func readID(text string) (id, rest string, ok bool) {
	end := len(testID.FindString(text))
	if end == 0 {
		return "", "", false
	}
	if strings.HasPrefix(text[end:], "[") {
		depth := 0
		closed := strings.IndexFunc(text[end:], func(r rune) bool {
			switch r {
			case '[':
				depth++
			case ']':
				depth--
			}
			return depth == 0
		})
		if closed < 0 {
			return "", "", false
		}
		end += closed + 1
	}
	return text[:end], strings.TrimPrefix(text[end:], " "), true
}

// session is a pytest run being read.
type session struct {
	Pytest
	open     bool
	section  string
	failures []section
	short    []section
}

// section is a heading and the lines under it.
type section struct {
	name  string
	lines []string
}

const (
	inFailures = "failures"
	inSummary  = "summary"
	inOther    = "other"
)

func readPytest(lines []console.Line) *Pytest {
	s := &session{Pytest: Pytest{Tests: []Test{}, Files: []File{}, Unnamed: []Unnamed{}}}
	start := slices.IndexFunc(lines, func(l console.Line) bool { return strings.Contains(l.Text, sessionStart) })
	for _, l := range lines[start+1:] {
		if s.collected(l.Text) || s.banner(l.Text) {
			continue
		}
		switch s.section {
		case "":
			s.run(l)
		case inFailures:
			s.fail(l.Text)
		case inSummary:
			if m := shortLine.FindStringSubmatch(l.Text); m != nil {
				s.short = append(s.short, section{m[1], []string{m[2]}})
			}
		}
	}
	s.attach()
	return &s.Pytest
}

func (s *session) collected(text string) bool {
	if !strings.HasPrefix(text, "collect") {
		return false
	}
	m := collectedLine.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	n := numbers(m)
	s.Deselected, s.Selected = n[2], cmp.Or(n[3], n[1]-n[2])
	return true
}

func (s *session) banner(text string) bool {
	m := bannerLine.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	switch title := m[1]; {
	case title == "FAILURES" || title == "ERRORS":
		s.section = inFailures
	case title == "short test summary info":
		s.section = inSummary
	case strings.HasSuffix(title, "summary"):
		s.section = inOther
	case closing.MatchString(title) || strings.HasPrefix(title, "no tests ran"):
		s.Counts = map[string]int{}
		for _, c := range counted.FindAllStringSubmatch(title, -1) {
			s.Counts[c[2]] = numbers(c)[1]
		}
	}
	return true
}

func (s *session) fail(text string) {
	if m := headingLine.FindStringSubmatch(text); m != nil {
		s.failures = append(s.failures, section{name: m[1]})
	} else if n := len(s.failures); n > 0 && len(s.failures[n-1].lines) < maxFailureLines {
		s.failures[n-1].lines = append(s.failures[n-1].lines, text)
	}
}

// run reads a line of the tests themselves: a test, the open test's result or output, or a file's dots.
func (s *session) run(l console.Line) {
	if id, rest, ok := readID(l.Text); ok {
		if s.open {
			s.end(Errored, l.At, "no result reported")
		}
		s.Tests = append(s.Tests, Test{ID: id, Outcome: Going, Started: l.At})
		s.open = true
		if rest != "" {
			s.inTest(rest, l.At)
		}
		return
	}
	if s.open {
		s.inTest(l.Text, l.At)
		return
	}
	if m := dotsLine.FindStringSubmatch(l.Text); m != nil {
		f := File{File: m[1]}
		for _, c := range m[2] {
			f.Results = append(f.Results, dots[c])
		}
		s.Files = append(s.Files, f)
	}
}

func (s *session) inTest(text string, at console.Time) {
	if m := resultLine.FindStringSubmatch(text); m != nil {
		s.end(outcomes[m[1]], at, m[2])
		return
	}
	t := &s.Tests[len(s.Tests)-1]
	t.output = append(t.output, text)
}

func (s *session) end(outcome string, at console.Time, reason string) {
	t := &s.Tests[len(s.Tests)-1]
	t.Outcome = outcome
	if at != 0 && t.Started != 0 {
		t.Took = new(int64(at - t.Started))
	}
	if reason != "" {
		t.Message = &reason
	}
	s.open = false
}

// attach gives each failure to the test it belongs to, or lists it as unnamed.
func (s *session) attach() {
	for _, f := range s.failures {
		head, params, _ := strings.Cut(f.name, "[")
		tail := "::" + strings.ReplaceAll(head, ".", "::") + f.name[len(head):len(f.name)-len(params)] + params
		brief := summarise(f.lines)
		owned := false
		for i := range slices.Backward(s.Tests) {
			if t := &s.Tests[i]; strings.HasSuffix(t.ID, tail) {
				t.failure, t.Brief, owned = f.lines, &brief, true
				break
			}
		}
		if owned {
			continue
		}
		u := Unnamed{Name: f.name, Brief: &brief, lines: f.lines}
		if i := slices.IndexFunc(s.short, func(x section) bool { return strings.HasSuffix(x.name, tail) }); i >= 0 {
			u.Message = &s.short[i].lines[0]
		}
		s.Unnamed = append(s.Unnamed, u)
	}
	for _, x := range s.short {
		if i := slices.IndexFunc(s.Tests, func(t Test) bool { return t.ID == x.name }); i >= 0 {
			s.Tests[i].Message = &x.lines[0]
		}
	}
}

// summarise takes the docstring, the marked line and the place out of a failure's text.
func summarise(lines []string) Failure {
	f := Failure{Lines: len(lines)}
	if i := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, `"""`) }); i >= 0 {
		if m := docstring.FindStringSubmatch(lines[i]); m != nil {
			f.Doc = &m[1]
		}
	}
	marked := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, ">") })
	if marked >= 0 {
		f.Call = new(strings.TrimSpace(lines[marked][1:]))
	}
	if i := slices.IndexFunc(lines[marked+1:], ownPlace.MatchString); i >= 0 {
		f.At = new(place.FindString(lines[marked+1+i]))
		return f
	}
	for _, l := range slices.Backward(lines) {
		if raisedAt.MatchString(l) {
			f.At = new(place.FindString(l))
			break
		}
	}
	return f
}

// Outcomes counts how the tests ended, the named ones and the dots.
func (p *Pytest) Outcomes() map[string]int {
	counts := map[string]int{}
	for _, t := range p.Tests {
		counts[t.Outcome]++
	}
	for _, f := range p.Files {
		for _, r := range f.Results {
			counts[r]++
		}
	}
	return counts
}
