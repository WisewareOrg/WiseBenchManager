// Package steps reads what a pytest session printed, and what Jenkins' test report adds to it.
package steps

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/bitbake"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/console"
)

// Test is a test that a session or its report names.
type Test struct {
	// ID is pytest's whole id, File what stands before its first `::`, and Name what follows that.
	ID, File, Name string
	Outcome        boundary.ResultOutcome
	Started        console.Time
	// Took is in milliseconds; nil when neither the console nor the test report says.
	Took *int64
	// Reason is the whole of what a test that failed or stopped on an error said of it.
	Reason *string
	// Requirement is the one that it recorded; nil when it recorded none.
	Requirement *string
	// Values are what it measured, by their names.
	Values []boundary.Value
}

// Pytest is what a pytest session has shown so far.
type Pytest struct {
	// Started is when it began, Ended when it printed its closing line, and Last its latest output.
	Started, Ended, Last console.Time
	// Selected is how many tests the session will run; zero until it says.
	Selected int
	// Unread says that it found no test and could not read a file that may hold some, so nobody can tell how many there are.
	Unread bool
	// Tests are in the order they ran.
	Tests []Test
	// Counts are the closing line's, each word in the singular; nil while there is none.
	Counts map[string]int
	// Calls are the BitBake calls in the output of each test that made any; of the whole session when it names no tests.
	Calls [][]*bitbake.Call
	// Printed is the output that each of them stands in.
	Printed [][]console.Line
	// Building says that the last of them are of the test that is on.
	Building bool
	// On is the test that is on, and Output what it has printed. On is empty between two tests and before the first.
	On     string
	Output []string
	// Nameless says that the session has counted its tests and named none, so nobody can tell which one printed what.
	Nameless bool

	// files are the test files it named.
	files []string
}

var (
	testID     = regexp.MustCompile(`^[^\s:\[]+\.py::[^\s\[]+`)
	resultLine = regexp.MustCompile(
		`^(PASSED|FAILED|SKIPPED|ERROR|XFAIL|XPASS)\b(?: \(.*?\))?\s*(?:\[\s*\d+%\])?\s*$`)
	collectedLine = regexp.MustCompile(
		`^(?:collecting \.\.\. )?collected (\d+) items?(?: / (\d+) errors?)?(?: / (\d+) deselected)?(?: / (\d+) selected)?`)
	dotsLine   = regexp.MustCompile(`^(\S+\.py) [.FsExX]+\s*(?:\[\s*\d+%\])?$`)
	bannerLine = regexp.MustCompile(`^=+ (.+?) =+$`)
	// What has only `_` and spaces is the line between two frames of a trace.
	headingLine = regexp.MustCompile(`^_+ (.*?[^_ ].*?) _+$`)
	stageOf     = regexp.MustCompile(`^ERROR at (?:setup|teardown) of `)
	closing     = regexp.MustCompile(`\bin \d[\d.]*s\b`)
	counted     = regexp.MustCompile(`(\d+) (\w+)`)
	testedLine  = regexp.MustCompile(`^board_commit=([0-9a-f]{40})\s*$`)

	outcomes = map[string]boundary.ResultOutcome{
		"PASSED": boundary.ResultOutcomePassed, "XPASS": boundary.ResultOutcomePassed, "FAILED": boundary.ResultOutcomeFailed,
		"SKIPPED": boundary.ResultOutcomeSkipped, "XFAIL": boundary.ResultOutcomeSkipped, "ERROR": boundary.ResultOutcomeError,
	}
)

// Start is the index of the line that a pytest session starts with, or -1.
func Start(lines []console.Line) int {
	return slices.IndexFunc(lines, func(l console.Line) bool { return strings.Contains(l.Text, "test session starts") })
}

// Tested is the commit that the tested image was built from, as a test run printed it last; empty when it did not. It stands
// on a line of its own, or behind the id of a test, where pytest puts what a fixture prints.
func Tested(lines []console.Line) string {
	commit := ""
	for _, l := range lines {
		text := l.Text
		if _, rest, begins := readID(text); begins {
			text = rest
		}
		if m := testedLine.FindStringSubmatch(text); m != nil {
			commit = m[1]
		}
	}
	return commit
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

// named is a test of that id, of which nothing else is known.
func named(id string, outcome boundary.ResultOutcome) Test {
	file, name, _ := strings.Cut(id, "::")
	return Test{ID: id, File: file, Name: name, Outcome: outcome}
}

// session is a pytest run being read.
type session struct {
	Pytest
	section  string
	failures []failure
	// short is pytest's closing list of failures.
	short []Test
	// output is what was printed since the latest test began.
	output []console.Line
}

// failure is what pytest printed of a failure, under the heading it gave it.
type failure struct {
	heading string
	lines   []string
}

const (
	inFailures = "failures"
	inSummary  = "summary"
	inOther    = "other"
)

// Read reads a session from the line it starts with.
func Read(lines []console.Line) *Pytest {
	s := &session{Pytest: Pytest{Started: lines[0].At}}
	for _, l := range lines {
		s.Last = cmp.Or(l.At, s.Last)
		// What a test prints can look like pytest's own words.
		if on := s.on(); !on && s.collected(l.Text) || s.banner(l, on) {
			continue
		}
		switch s.section {
		case "":
			s.run(l)
		case inFailures:
			s.fail(l.Text)
		case inSummary:
			word, what, _ := strings.Cut(l.Text, " ")
			outcome, known := outcomes[word]
			if id, _, ok := readID(what); ok && known {
				s.short = append(s.short, named(id, outcome))
			}
		}
	}
	s.Nameless = s.Selected > 0 && len(s.Tests) == 0
	if s.on() {
		s.On = s.Tests[len(s.Tests)-1].ID
		for _, l := range s.output {
			s.Output = append(s.Output, l.Text)
		}
	}
	before := len(s.Calls)
	s.built()
	s.Building = len(s.Calls) > before && s.section == "" && s.Counts == nil
	s.attach()
	return &s.Pytest
}

// on says whether a test is on: the latest, while it has no result.
func (s *session) on() bool {
	n := len(s.Tests)
	return n > 0 && s.Tests[n-1].Outcome == boundary.ResultOutcomeRunning
}

func (s *session) collected(text string) bool {
	m := collectedLine.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	n := console.Numbers(m)
	s.Selected, s.Unread = cmp.Or(n[4], n[1]-n[3]), n[1] == 0 && n[2] > 0
	return true
}

// banner reads a heading of pytest's. While a test is on, one that is not known is the test's.
func (s *session) banner(l console.Line, on bool) bool {
	m := bannerLine.FindStringSubmatch(l.Text)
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
		s.Counts, s.Ended = map[string]int{}, l.At
		for _, c := range counted.FindAllStringSubmatch(title, -1) {
			s.Counts[strings.TrimSuffix(c[2], "s")] = console.Numbers(c)[1]
		}
	default:
		return !on
	}
	return true
}

func (s *session) fail(text string) {
	if m := headingLine.FindStringSubmatch(text); m != nil {
		s.failures = append(s.failures, failure{heading: m[1]})
	} else if n := len(s.failures); n > 0 {
		s.failures[n-1].lines = append(s.failures[n-1].lines, text)
	}
}

// run reads a line of the tests themselves: a test, the open test's result or output, or a file's dots.
func (s *session) run(l console.Line) {
	id, text, begins := readID(l.Text)
	if begins {
		s.begin(id, l.At)
		l.Text = text
	}
	if !begins || strings.TrimSpace(l.Text) != "" {
		s.output = append(s.output, l)
	}
	if m := resultLine.FindStringSubmatch(l.Text); m != nil && len(s.Tests) > 0 {
		s.end(outcomes[m[1]], l.At)
	} else if m := dotsLine.FindStringSubmatch(l.Text); m != nil {
		s.files = append(s.files, m[1])
	}
}

// begin takes a line that starts with the id of a test: the next one, or the one before once more, which stopped on an
// error after its result.
func (s *session) begin(id string, at console.Time) {
	if n := len(s.Tests); n > 0 && s.Tests[n-1].ID == id {
		s.Tests[n-1].Outcome = boundary.ResultOutcomeRunning
		return
	}
	// Nobody has recorded when the one before ended.
	s.end(boundary.ResultOutcomeError, 0)
	s.built()
	test := named(id, boundary.ResultOutcomeRunning)
	test.Started = at
	s.Tests, s.files = append(s.Tests, test), append(s.files, test.File)
}

// end gives the latest test its result, unless it has one.
func (s *session) end(outcome boundary.ResultOutcome, at console.Time) {
	if !s.on() {
		return
	}
	t := &s.Tests[len(s.Tests)-1]
	t.Outcome = outcome
	if at != 0 && t.Started != 0 {
		t.Took = new(int64(at - t.Started))
	}
}

// built keeps the BitBake calls in what the latest test printed.
func (s *session) built() {
	if calls := bitbake.Calls(s.output); len(calls) > 0 {
		s.Calls, s.Printed = append(s.Calls, calls), append(s.Printed, s.output)
	}
	s.output = nil
}

// attach gives each failure to the test it belongs to. One that no listed test claims is a test of its own.
func (s *session) attach() {
	for _, listed := range s.short {
		if s.test(func(t Test) bool { return t.ID == listed.ID }) == nil {
			s.Tests = append(s.Tests, listed)
		}
	}
	for _, f := range s.failures {
		if strings.HasPrefix(f.heading, "ERROR collecting ") {
			continue
		}
		heading := stageOf.ReplaceAllString(f.heading, "")
		head, _, _ := strings.Cut(heading, "[")
		name := strings.ReplaceAll(head, ".", "::") + heading[len(head):]
		t := s.test(func(t Test) bool { return strings.HasSuffix(t.ID, "::"+name) })
		if t == nil {
			s.Tests = append(s.Tests, Test{ID: name, Name: name, Outcome: boundary.ResultOutcomeFailed})
			t = &s.Tests[len(s.Tests)-1]
		}
		if heading != f.heading {
			t.Outcome = boundary.ResultOutcomeError
		}
		t.Reason = reason(strings.Join(f.lines, "\n"))
	}
}

// test is the latest test of which something holds, or nil.
func (s *session) test(holds func(Test) bool) *Test {
	for i := range slices.Backward(s.Tests) {
		if holds(s.Tests[i]) {
			return &s.Tests[i]
		}
	}
	return nil
}

// reason is a text without the empty lines around it; nil when nothing is left.
func reason(text string) *string { return boundary.Known(strings.Trim(text, "\n")) }
