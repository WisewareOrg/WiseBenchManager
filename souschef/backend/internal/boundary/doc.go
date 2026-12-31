// Package boundary holds the types of what the server answers, generated from boundary/openapi.yaml.
package boundary

//go:generate go tool oapi-codegen -config ../../oapi-codegen.yaml ../../../boundary/openapi.yaml

// BuildItem is one image built for one board type in one Jenkins run.
type BuildItem struct {
	Item
	BuildPart
}

// TestRunItem is one pytest session against one image, on the builder or on a board.
type TestRunItem struct {
	Item
	TestPart
}

// Known is a text, or null when it is empty.
func Known(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
