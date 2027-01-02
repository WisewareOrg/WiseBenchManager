package runs

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
	shared "github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
)

// A pipeline is written after the README, whose example takes several lines for what has to be one.
func TestThePlanOfTheReadmeIsRead(t *testing.T) {
	readme, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	example := regexp.MustCompile("(?s)```\\s+souschef-plan (\\{.*?)\\s+```.*?```\\s+(\"makes\": \\[.*?\\])\\s+```").FindSubmatch(readme)
	if example == nil {
		t.Fatal("the README has no example of a plan and of what a build makes")
	}
	plan := strings.Replace(string(example[1]), `"id":"build",`, `"id":"build",`+string(example[2])+",", 1)

	got := readPlan(strings.ReplaceAll(plan, "\n", ""))

	shared.Same(t, "the plan", got, []lane{{Lane: "a", Steps: []planned{
		{ID: "build", Kind: build, Label: "Build", RunsOn: "builder", key: "a.build", Makes: []product{
			{boundary.Product{Name: "core-image-base", Image: true}, []string{"build/out/*.wic.bz2"}},
			{boundary.Product{Name: "update-bundle"}, []string{"build/out/*.raucb"}},
		}},
		{ID: "unit", Kind: test, Label: "Unit tests", RunsOn: "builder", After: []string{"build"}, key: "a.unit"},
	}}})
}
