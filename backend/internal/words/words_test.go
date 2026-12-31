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

func TestWordsKeepTheirLetters(t *testing.T) {
	for got, want := range map[string]string{
		Capital("éclair"): "Éclair", Capital(""): "", Stage("image (board-a)"): "Image", Slug("Unit (Board 2)"): "unit_board_2",
	} {
		if got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
