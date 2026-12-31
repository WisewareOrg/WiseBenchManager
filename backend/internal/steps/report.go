package steps

// Report is a run's test report as Jenkins gives it.
type Report struct {
	Suites []Suite `json:"suites"`
}

// Suite is the tests that one step reported.
type Suite struct {
	// Blocks are the ids of the blocks that the step is in, the nearest first.
	Blocks     []string `json:"enclosingBlocks"`
	Properties struct {
		// ImageCommit is what the tested image was built from, for a run that did not build it.
		ImageCommit string `json:"image_commit"`
	} `json:"properties"`
	Cases []Case `json:"cases"`
}

// Case is one test of a report.
type Case struct {
	Class    string  `json:"className"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Duration float64 `json:"duration"`
	Details  string  `json:"errorDetails"`
	Trace    string  `json:"errorStackTrace"`
}
