"""`status.watch` in a child process on a real terminal: the bytes it writes, its exit, its end."""

import contextlib
import io
import json
import os
import sys
import time
from collections.abc import Iterator, Sequence
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pexpect
import pytest
from bench_host import Coordinator
from status_helpers import (
    STAMP,
    job,
    output,
    queued,
    reports,
    run_log,
    started_log,
)
from tenacity import retry, stop_after_delay, wait_fixed

ENTERED = b"\x1b[?1049h"


def hostile(label: str) -> str:
    """Text that retitles a terminal and clears it; `label` tells where it came from.

    Args:
        label: Tells where the text came from.

    Returns:
        The text.
    """
    return f"\x1b]0;{label}\x07\x9b2J"


class TestTerminal:
    """The view in a child process on a pseudo-terminal, over one idle board, `zero`."""

    @pytest.fixture(autouse=True)
    def _terminal(self, bench_clone: SimpleNamespace, tmp_path: Path, coordinator: Coordinator) -> Iterator[None]:
        """Make the bench's state folder with a place `zero` and an empty board, and close the child at teardown.

        Args:
            bench_clone: The fake state folder.
            tmp_path: The test's own temporary directory.
            coordinator: The real coordinator the place is made on.

        Yields:
            None: While the board exists; the child is closed at teardown.
        """
        self.clone, self.began = bench_clone, tmp_path / "began"
        coordinator.create_place("zero")
        board = bench_clone.root / "boards" / "zero"
        self.records = board / "records"
        self.records.mkdir(parents=True)
        (board / "env.yaml").write_text("targets: {}\n")
        with contextlib.ExitStack() as self.cleanup:
            yield

    def watch(self, prelude: str = "") -> pexpect.spawn:
        """Start the view in a child process, after `prelude`, and wait for its first screen.

        Args:
            prelude: Python run in the child before the view starts.

        Returns:
            The child, at its first screen.
        """
        child = self.start(prelude)
        child.expect_exact(b"1 Run")
        return child

    def start(self, prelude: str) -> pexpect.spawn:
        """Start the view in a child process, after `prelude`.

        Args:
            prelude: Python run in the child before the view starts.

        Returns:
            The child, its output logged to `self.output`.
        """
        code = (
            "import sys, time\nfrom pathlib import Path\n"
            "from wisebench.tui import bench_io, status\n"
            f"{prelude}\n"
            f"sys.exit(status.watch(Path({str(self.clone.root)!r})))"
        )
        env = {**os.environ, "TERM": "xterm-256color"}
        child = pexpect.spawn(sys.executable, ["-c", code], env=env, dimensions=(34, 120), timeout=30)
        self.cleanup.callback(child.close, force=True)
        self.output = child.logfile_read = io.BytesIO()
        return child

    def exit_status(self, child: pexpect.spawn) -> int | None:
        """Wait for the child to end and return its exit status.

        Args:
            child: The child to wait for.

        Returns:
            The child's exit status.
        """
        child.expect(pexpect.EOF)
        child.close()
        return child.exitstatus

    def record(self, name: str, text: str, target_suite: Sequence[dict[str, Any]] = ()) -> None:
        """Write a run's `bench.log` and its target suite's report.

        Args:
            name: The run's record folder name.
            text: The run's `bench.log`.
            target_suite: The target suite's report lines.
        """
        suite = self.records / name / "target_suite"
        suite.mkdir(parents=True)
        (suite / "report.jsonl").write_text("".join(json.dumps(r) + "\n" for r in target_suite))
        (suite.parent / "bench.log").write_text(text)

    @pytest.mark.parametrize("keys", ["q", "\x03"], ids=["q", "Ctrl-C"])
    def test_quitting_exits_0_and_the_mouse_is_never_reported(self, keys: str) -> None:
        """Quitting by `q` or Ctrl-C exits 0 after the view took the terminal, with no mouse mode reported.

        Args:
            keys: The keys that quit the view.
        """
        child = self.watch()
        child.send(keys)
        status = self.exit_status(child)

        written = self.output.getvalue()
        assert status == 0, "quitting is not a failure"
        assert ENTERED in written, "the view took the terminal"
        assert not [m for m in (1000, 1002, 1003, 1006) if b"?%dh" % m in written], "no mouse mode"

    def test_a_crash_exits_1_with_its_traceback(self) -> None:
        """A crash in the view exits 1 and prints its traceback."""
        child = self.start("bench_io.Records.runs = lambda self: 1 / 0")
        status = self.exit_status(child)

        assert status == 1, "a crash is a failure"
        assert b"ZeroDivisionError" in self.output.getvalue(), "what went wrong"

    def test_text_from_outside_never_drives_the_terminal(self) -> None:
        """Control characters in logs, records, refs and job titles reach the terminal as text, never as control."""
        self.record(STAMP, run_log("build", "error", build=output(hostile("log"))))
        (self.records / "DISABLED").write_text(f"2026-11-10T03:15:00\n{hostile('reason')}\n")
        self.record(
            f"2025{hostile('record')}",
            run_log(
                "target_suite",
                "failed",
                kind="test",
                ref=hostile("ref"),
                pr=None,
                target_suite=queued("a") + started_log("a", 26, hostile("test")),
            ),
            reports("a", "failed"),
        )
        jobs = [job(sha=hostile("title"))]

        child = self.watch(f"bench_io.BenchIO.jobs = lambda self: {jobs!r}")
        for keys, labels in (
            ("", ("reason", "log")),
            ("2", ("title",)),
            ("3", ("ref",)),
            ("\x1b[B\r", ("record", "test")),
        ):
            child.send(keys)
            for label in labels:
                child.expect(rf"\^\[\]0;{label}".encode())
        child.send("q")
        self.exit_status(child)

        written = self.output.getvalue()
        for label in ("reason", "log", "title", "ref", "record", "test"):
            assert f"\x1b]0;{label}".encode() not in written, f"the {label} is shown as text"
        assert "\x9b".encode() not in written, "no C1 control reaches the terminal"

    def test_quitting_does_not_wait_for_a_read(self) -> None:
        """Quitting exits 0 within 3 s while a read of the jobs is 8 s from done."""
        child = self.watch(
            "def entries(self):\n"
            f"    Path({str(self.began)!r}).touch()\n"
            "    time.sleep(8)\n"
            "bench_io.BenchIO.jobs = entries"
        )
        child.send("2")
        self.wait_for(self.began)
        start = time.monotonic()
        child.send("q")
        status = self.exit_status(child)

        assert status == 0, "quitting is not a failure"
        assert time.monotonic() - start < 3, "the read had 8 s to go"

    @retry(stop=stop_after_delay(20), wait=wait_fixed(0.05), reraise=True)
    def wait_for(self, path: str | Path) -> None:
        """Wait for a file the child makes.

        Args:
            path: The file to wait for.
        """
        assert Path(path).exists(), f"{path} was made"
