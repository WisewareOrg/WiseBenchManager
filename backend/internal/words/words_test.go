package words

import "testing"

func TestASuiteIsTheFolderThatPytestIsPointedAt(t *testing.T) {
	for command, want := range map[string]string{
		"with-rig -x -- uv run pytest -v checks/soak_dir/": "soak_dir",
		"pytest -k smoke -m slow --maxfail=2 checks/soak":  "soak",
		"just build": "",
		"pytest -v":  "",
	} {
		if got := Suite(command); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
}

func TestHowANameIsWritten(t *testing.T) {
	for _, c := range []struct {
		function    string
		of          func(string) string
		given, want string
	}{
		{"Capital", Capital, "éclair", "Éclair"},
		{"Capital", Capital, "", ""},
		{"Name", Name, "test_dry_run", "Dry run"},
		{"Name", Name, "quick_test_runs", "Quick test runs"},
		{"Stage", Stage, "image (board-a)", "Image"},
		{"Slug", Slug, "Unit (Board 2)", "unit_board_2"},
	} {
		if got := c.of(c.given); got != c.want {
			t.Errorf("%s of %q is %q, want %q", c.function, c.given, got, c.want)
		}
	}
}
