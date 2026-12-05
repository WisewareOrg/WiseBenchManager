"""The dependency direction `tui` -> `lab` -> `fixtures`, held by one `git grep` per direction.

`lab` imports nothing from `tui`; `fixtures` imports nothing from `lab`, `tui` or `cli`. The
directions are written once, here, and the tests that check the real tree and the tests that check
scratch repositories both run these patterns, so the shipped patterns are what is tested.

No maintained tool is used because WiseBenchManager#124 Contract item 4 fixes the mechanism as
`git grep`. Ruff's flake8-tidy-imports (`banned-api`, one rule per layer) is the maintained
alternative; replacing this module with it needs a change to that contract item.

Accepted gaps, none of which the tree contains: relative imports, parenthesised multi-line
`from wisebench import (...)`, `importlib` imports and three single-line spellings
(`from wisebench import fixtures, tui`, `from wisebench import (tui)` and
`import os, wisebench.tui`) are not matched.

`git grep` exits 0 on hits and 1 on none; any other exit fails the test, and so does a pathspec that
names no tracked file, so a renamed layer cannot read as clean.
"""

import subprocess
from dataclasses import dataclass
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]


@dataclass(frozen=True)
class Direction:
    """One forbidden import direction.

    Attributes:
        layer: The tracked path whose files must not import the forbidden layers.
        forbidden: The `wisebench` subpackages `layer` must not import.
    """

    layer: str
    forbidden: tuple[str, ...]

    @property
    def pattern(self) -> str:
        """The extended regex matching an import of any forbidden subpackage.

        Returns:
            A pattern that matches `import wisebench.X`, `from wisebench.X ...` and `from wisebench import X`.
        """
        names = "|".join(self.forbidden)
        space = "[[:space:]]"
        return rf"^{space}*(from|import){space}+wisebench(\.|{space}+import{space}+)({names})\b"


DIRECTIONS = (
    Direction("wisebench/lab", ("tui",)),
    Direction("wisebench/fixtures", ("lab", "tui", "cli")),
)


class Repo:
    """A working tree, read through git so ignored and untracked files are out of scope.

    Attributes:
        root: The working tree to ask.
    """

    root: Path

    def __init__(self, root: Path) -> None:
        """Remember the repository root.

        Args:
            root: The working tree to ask.
        """
        self.root = root

    def git(self, *args: str, ok: tuple[int, ...]) -> list[str]:
        """Run git and return its output lines; any other exit status fails the test.

        Args:
            *args: The git arguments.
            ok: The exit statuses that mean an answer.

        Returns:
            The output lines.
        """
        run = subprocess.run(["git", *args], cwd=self.root, capture_output=True, text=True, check=False)
        assert run.returncode in ok, f"git {' '.join(args)} exited {run.returncode}: {run.stderr}"
        return run.stdout.splitlines()

    def hits(self, direction: Direction) -> list[str]:
        """List the `path:line:text` hits of the direction's `git grep` over the tracked tree.

        Args:
            direction: The direction to check.

        Returns:
            The violating lines; empty when the direction holds.
        """
        tracked = self.git("ls-files", "--", direction.layer, ok=(0,))
        assert tracked, f"no tracked file under {direction.layer}; a rename would read as clean"
        return self.git("grep", "-nE", "-e", direction.pattern, "--", direction.layer, ok=(0, 1))


def scratch_repo(tmp_path: Path, layer: str, source: str) -> Repo:
    """Make a repository tracking one file under `layer`.

    Args:
        tmp_path: An empty directory.
        layer: The tracked directory the file goes under.
        source: The file's text.

    Returns:
        The scratch repository.
    """
    repo = Repo(tmp_path)
    repo.git("init", "-q", ok=(0,))
    (tmp_path / layer).mkdir(parents=True)
    (tmp_path / layer / "module.py").write_text(source + "\n")
    repo.git("add", "-A", ok=(0,))
    return repo


LAB = DIRECTIONS[0]
FIXTURES = DIRECTIONS[1]

VIOLATIONS = [
    pytest.param(LAB, "from wisebench.tui import app", id="lab-from-tui"),
    pytest.param(LAB, "import wisebench.tui.app", id="lab-import-tui"),
    pytest.param(LAB, "from wisebench import tui", id="lab-from-package-import-tui"),
    pytest.param(LAB, "    from wisebench.tui.app import run", id="lab-indented-tui"),
    pytest.param(FIXTURES, "from wisebench.lab import state", id="fixtures-from-lab"),
    pytest.param(FIXTURES, "from wisebench.tui import app", id="fixtures-from-tui"),
    pytest.param(FIXTURES, "from wisebench.cli import main", id="fixtures-from-cli"),
    pytest.param(FIXTURES, "import wisebench.lab.state", id="fixtures-import-lab"),
    pytest.param(FIXTURES, "from wisebench import cli", id="fixtures-from-package-import-cli"),
]

VALID = [
    pytest.param(LAB, "from wisebench.lab import state", id="lab-from-lab"),
    pytest.param(LAB, "from wisebench.fixtures.plugin import proxy", id="lab-from-fixtures"),
    pytest.param(LAB, "# from wisebench.tui import app", id="lab-comment"),
    pytest.param(LAB, "from wisebench.tuiish import app", id="lab-name-prefix-only"),
    pytest.param(FIXTURES, "from wisebench.fixtures.proxy import proxy", id="fixtures-from-fixtures"),
    pytest.param(FIXTURES, "import wisebench", id="fixtures-bare-package"),
    pytest.param(FIXTURES, "# from wisebench.lab import state", id="fixtures-comment"),
    pytest.param(FIXTURES, "from wisebench.labs import state", id="fixtures-name-prefix-only"),
]


class TestLayering:
    """Dependencies run `tui` -> `lab` -> `fixtures`; `fixtures` imports no other layer."""

    @pytest.mark.parametrize("direction", DIRECTIONS, ids=lambda direction: direction.layer)
    def test_tracked_tree_holds_the_direction(self, direction: Direction) -> None:
        """`git grep` over the real tracked tree finds no import of a layer above `direction.layer`.

        Args:
            direction: The direction checked.
        """
        hits = Repo(ROOT).hits(direction)

        assert hits == [], f"{direction.layer} imports a layer above it: {hits}"


class TestDirectionPatterns:
    """The shipped patterns, run on scratch repositories, see violations and only those."""

    @pytest.mark.parametrize(("direction", "source"), VIOLATIONS)
    def test_a_violating_spelling_has_a_hit(self, tmp_path: Path, direction: Direction, source: str) -> None:
        """A scratch repository tracking one file with the spelling gets exactly one hit.

        Args:
            tmp_path: The test's own temporary directory.
            direction: The direction the file violates.
            source: The violating line.
        """
        repo = scratch_repo(tmp_path, direction.layer, source)

        hits = repo.hits(direction)

        assert len(hits) == 1, f"`{source}` under {direction.layer} was not caught: {hits}"

    @pytest.mark.parametrize(("direction", "source"), VALID)
    def test_a_valid_spelling_has_no_hit(self, tmp_path: Path, direction: Direction, source: str) -> None:
        """A scratch repository tracking one file with the spelling gets no hit.

        Args:
            tmp_path: The test's own temporary directory.
            direction: The direction the file is checked against.
            source: The line that must not be flagged.
        """
        repo = scratch_repo(tmp_path, direction.layer, source)

        hits = repo.hits(direction)

        assert hits == [], f"`{source}` under {direction.layer} was wrongly flagged: {hits}"

    def test_a_directory_that_is_not_a_repository_fails(self, tmp_path: Path) -> None:
        """`git ls-files` outside a repository exits 128, which fails the test rather than reading as clean.

        Args:
            tmp_path: The test's own temporary directory, not a repository.
        """
        with pytest.raises(AssertionError, match="exited 128"):
            Repo(tmp_path).hits(LAB)

    def test_a_pathspec_matching_no_tracked_file_fails(self, tmp_path: Path) -> None:
        """A repository with no tracked file under the layer fails, so a renamed layer cannot read as clean.

        Args:
            tmp_path: The test's own temporary directory.
        """
        repo = scratch_repo(tmp_path, "wisebench/elsewhere", "import os")

        with pytest.raises(AssertionError, match="no tracked file under wisebench/lab"):
            repo.hits(LAB)

    def test_a_git_exit_other_than_0_or_1_fails(self, tmp_path: Path) -> None:
        """A pattern git cannot parse exits 128, which fails the test.

        Args:
            tmp_path: The test's own temporary directory.
        """
        repo = scratch_repo(tmp_path, LAB.layer, "import os")
        unparsable = Direction(LAB.layer, ("(",))

        with pytest.raises(AssertionError, match="exited 128"):
            repo.hits(unparsable)
