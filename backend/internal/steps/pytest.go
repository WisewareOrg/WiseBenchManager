// Package steps reads what a pytest session printed, and what Jenkins' test report adds to it.
package steps

import (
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
}

// Pytest is what a pytest session has shown so far.
type Pytest struct {
	// Started is when it began, Ended when it printed its closing line, and Last its latest output.
	Started, Ended, Last console.Time
	// Selected is how many tests the session will run; zero until it says.
	Selected int
	// Tests are in the order they ran.
	Tests []Test
	// Counts are the closing line's, each word in the singular; nil while there is none.
	Counts map[string]int
	// Calls are the BitBake calls in the output of each test that made any; of the whole session when it names no tests.
	Calls [][]*bitbake.Call
}

// Start is the index of the line that a pytest session starts with, or -1.
func Start([]console.Line) int { return -1 }

// Read reads a session from the line it starts with.
func Read([]console.Line) *Pytest { return &Pytest{} }

// Complete takes names, results, reasons and times from the test report: the console can lose a test or name none.
func (p *Pytest) Complete([]Case) {}
