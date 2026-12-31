package words

import "testing"

func TestAStepIsNamedForWhatItRuns(t *testing.T) {
	for command, want := range map[string]string{
		"with-rig -x -- uv run pytest -v checks/soak_dir/": "Soak dir",
		"pytest -k smoke -m slow --maxfail=2 checks/soak":  "Soak",
		"just build": "just build",
		"pytest -v":  "pytest -v",
	} {
		if got := Command(command); got != want {
			t.Errorf("%s: %s", command, got)
		}
	}
}

func TestWordsKeepTheirLetters(t *testing.T) {
	for got, want := range map[string]string{
		Capital("éclair"): "Éclair", Capital(""): "", Plural(1_234_567, "task"): "1,234,567 tasks", Plural(1, "task"): "1 task",
		Stage("image (board-a)"): "Image", Slug("Unit (Board 2)"): "unit_board_2",
	} {
		if got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
