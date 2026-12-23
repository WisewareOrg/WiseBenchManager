"""The dependency direction `tui` -> `lab` -> `fixtures`, held by one `git grep` per direction.

`lab` imports nothing from `tui`; `fixtures` imports nothing from `lab`, `tui` or `cli`; unit tests
are outside the layers (tests/README.md). The directions are written once, here; the patterns were
shown once on scratch repositories, as tests/README.md asks of a gate, and that run is recorded in
the description of PR #186 "test: make the test suite fast".

No maintained tool is used because Contract item 4 of WiseBenchManager#124 "Run each job under the
candidate's own pinned WiseBenchManager" fixes the mechanism as
`git grep`. Ruff's flake8-tidy-imports (`banned-api`, one rule per layer) is the maintained
alternative; replacing this module with it needs a change to that contract item.

Accepted gaps: relative imports, parenthesised multi-line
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
            Matches `import wisebench.X`, `from wisebench.X ...` and `from wisebench import X`.
        """
        names = "|".join(self.forbidden)
        space = "[[:space:]]"
        return rf"^{space}*(from|import){space}+wisebench(\.|{space}+import{space}+)({names})\b"


DIRECTIONS = (
    Direction("wisebench/lab", ("tui",)),
    Direction("wisebench/fixtures", ("lab", "tui", "cli")),
)


NOT_UNIT_TESTS = ":(exclude)*_test.py"


class Repo:
    """A working tree, read through git so ignored and untracked files are out of scope.

    The gate reads only `ROOT`; the root is a parameter so that the recorded seeded run can point
    the shipped patterns at scratch repositories again, unchanged.
    """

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
        return self.git("grep", "-nE", "-e", direction.pattern, "--", direction.layer, NOT_UNIT_TESTS, ok=(0, 1))


class TestLayering:
    """README "Design rules": dependencies run `tui` -> `lab` -> `fixtures`.

    `fixtures` imports no other layer.
    """

    @pytest.mark.parametrize("direction", DIRECTIONS, ids=lambda direction: direction.layer)
    def test_tracked_tree_holds_the_direction(self, direction: Direction) -> None:
        """No tracked, non-unit-test file under the layer imports a forbidden layer.

        Args:
            direction: The forbidden import direction under test.
        """
        hits = Repo(ROOT).hits(direction)

        assert hits == [], f"{direction.layer} imports a layer above it: {hits}"
