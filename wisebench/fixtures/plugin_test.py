"""`plugin`: the runner's marker lines in a suite's log, and what importing it needs."""

import os
import subprocess
import sys
from pathlib import Path

import pytest

from wisebench.fixtures.plugin import write_mark


class TestWriteMark:
    """README "The record": the runner's lines are `bench: <ISO time> <event>`, each on its own."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path) -> None:
        """Point the log at a file in the test's temporary folder.

        Args:
            tmp_path: The test's temporary folder.
        """
        self.log = tmp_path / "bench.log"

    def mark(self) -> None:
        """Append the marker `event` to the log through a descriptor opened as the runner does."""
        fd = os.open(self.log, os.O_RDWR | os.O_APPEND)
        try:
            write_mark(fd, "event")
        finally:
            os.close(fd)

    @pytest.mark.parametrize(
        ("before", "kept"),
        [(b"partial output", "partial output"), (b"whole line\n", "whole line")],
        ids=["a partial line", "a whole line"],
    )
    def test_a_mark_starts_on_a_fresh_line_only_when_the_file_does_not_end_in_one(
        self, before: bytes, kept: str
    ) -> None:
        """A mark gets its own line, with a newline added first only after a partial line.

        Args:
            before: The log's contents before the mark.
            kept: The text the line before the mark must keep.
        """
        self.log.write_bytes(before)

        self.mark()

        lines = self.log.read_text().split("\n")
        assert lines[0] == kept, f"the line before the mark is kept as {kept!r}: {lines}"
        assert lines[1].startswith("bench: "), f"the mark is the next line, none blank: {lines}"
        assert lines[1].endswith(" event"), f"the mark ends with its event: {lines}"


class TestTheImportBoundary:
    """ADR 0002 rev 1, replay with mitmproxy: mitmproxy runs only as processes of its own environment."""

    def test_the_runner_and_its_plugin_import_without_mitmproxy(self) -> None:
        """A fresh interpreter, since an import already made in this one would hide the import."""
        blocked = "import sys; sys.modules['mitmproxy'] = None; import wisebench.fixtures.plugin"

        result = subprocess.run([sys.executable, "-c", blocked], capture_output=True, text=True)

        assert result.returncode == 0, f"the plugin imports without mitmproxy: {result.stderr}"
