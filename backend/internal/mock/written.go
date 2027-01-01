package mock

const (
	// BakePlan declares a build and a test run for one lane.
	BakePlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build"},{"id":"check","kind":"test"}]}]}`
	// ImagesPlan has a build that says that the .img files in out are images, and the .bundle files one that is made of them.
	ImagesPlan = `{"lanes":[{"lane":"apple","steps":[{"id":"compile","kind":"build","makes":[` +
		`{"name":"orchard-image","image":true,"files":["out/*.img"]},{"name":"bundle","image":false,"files":["out/*.bundle"]}]}]}]}`
)

// Keeps starts a run that declares a plan, unless that is empty, and keeps files of a number of bytes.
func (m *Mock) Keeps(job, source, plan string, files map[string]int) *Run {
	run := m.Run(job, source)
	if plan != "" {
		run.Console.Plan(plan)
	}
	for path, size := range files {
		run.Keep(path, make([]byte, size))
	}
	return run
}
