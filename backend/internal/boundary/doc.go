// Package boundary holds the types of what the server answers, generated from boundary/openapi.yaml.
package boundary

//go:generate go tool oapi-codegen -config ../../oapi-codegen.yaml ../../../boundary/openapi.yaml

// Build is one build in a run: all that it made for one kind of machine, or what one test made.
type Build struct {
	Part
	BuildPart
}

// TestRun is one run of a set of tests.
type TestRun struct {
	Part
	TestPart
}

// Known is a text, or null when it is empty.
func Known(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
