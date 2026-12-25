"""`status.watch` in a child process on a real terminal: the bytes it writes, its exit, its end."""

import contextlib
import io
import json
import os
import sys
import time
from collections.abc import Iterable, Iterator
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pexpect
import pytest

from tests.bench_host import Coordinator
from tests.helpers import until
from tests.status_helpers import (
    STAMP,
    job,
    output,
    queued,
    reports,
    run_log,
    started_log,
)

ENTERED = b"\x1b[?1049h"


def hostile(label: str) -> str:
    """Text that retitles a terminal and clears it; `label` tells where it came from.

    Args:
        label: Where the text came from.

    Returns:
        The text.
    """
    return f"\x1b]0;{label}\x07\x9b2J"


class TestTerminal:
    """README "More than one board", `bench status --watch`, and ADR 0006 rev 1: the view's process.

    The view runs as a child process on a real terminal, through its exit.
    """

    @pytest.fixture(autouse=True)
    def _terminal(self, bench_clone: SimpleNamespace, tmp_path: Path, coordinator: Coordinator) -> Iterator[None]:
        """Make a place, its board folder and records folder, and open the stack that closes each child.

        Args:
            bench_clone: The mock state folder and settings file.
            tmp_path: The test's own temporary directory.
            coordinator: The running labgrid coordinator.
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
            prelude: Python statements run before the view.

        Returns:
            The child, at its first screen.
        """
        child = self.start(prelude)
        child.expect_exact(b"1 Run")
        return child

    def start(self, prelude: str) -> pexpect.spawn:
        """Start the view in a child process, after `prelude`.

        Args:
            prelude: Python statements run before the view.

        Returns:
            The child.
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
            child: The view's child process.

        Returns:
            The exit status.
        """
        child.expect(pexpect.EOF)
        child.close()
        return child.exitstatus

    def record(self, name: str, text: str, target_suite: Iterable[dict[str, Any]] = ()) -> None:
        """Write a run's `bench.log` and its target suite's report.

        Args:
            name: The record folder's name.
            text: The text of `bench.log`.
            target_suite: The target suite's report lines.
        """
        suite = self.records / name / "target_suite"
        suite.mkdir(parents=True)
        (suite / "report.jsonl").write_text("".join(json.dumps(r) + "\n" for r in target_suite))
        (suite.parent / "bench.log").write_text(text)

    @pytest.mark.parametrize("keys", ["q", "\x03"], ids=["q", "Ctrl-C"])
    def test_quitting_exits_0_and_the_mouse_is_never_reported(self, keys: str) -> None:
        """(ii) the bytes the view writes to a real terminal, and the exit status of its process.

        Args:
            keys: The keys sent to quit.
        """
        child = self.watch()
        child.send(keys)
        status = self.exit_status(child)

        written = self.output.getvalue()
        assert status == 0, f"quitting is not a failure: exit status {status}"
        assert ENTERED in written, f"the view took the terminal: {written!r}"
        modes = [mode for mode in (1000, 1002, 1003, 1006) if b"?%dh" % mode in written]
        assert modes == [], f"no mouse mode is turned on: {modes}"

    def test_a_crash_exits_1_with_its_traceback(self) -> None:
        """(ii) the exit status and traceback of the view's process when it crashes."""
        child = self.start("bench_io.Records.runs = lambda self: 1 / 0")
        status = self.exit_status(child)

        written = self.output.getvalue()
        assert status == 1, f"a crash exits 1, not {status}"
        assert b"ZeroDivisionError" in written, f"the traceback says what went wrong: {written!r}"

    def test_text_from_outside_never_drives_the_terminal(self) -> None:
        """(ii) the bytes a real terminal receives when records hold control sequences."""
        self.record(STAMP, run_log("build", "error", build=output(hostile("log"))))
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
        child.expect_exact(STAMP.encode())

        for keys, labels in (
            ("\x1b[B\x1b[B\r", ("log",)),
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
        for label in ("log", "title", "ref", "record", "test"):
            assert f"\x1b]0;{label}".encode() not in written, f"the {label} is text: {written!r}"
        assert "\x9b".encode() not in written, f"no C1 control reaches the terminal: {written!r}"

    def test_quitting_does_not_wait_for_a_read(self) -> None:
        """(ii) the view's process ends while a read is still blocked in it."""
        child = self.watch(
            "def entries(self):\n"
            f"    Path({str(self.began)!r}).touch()\n"
            "    time.sleep(8)\n"
            "bench_io.BenchIO.jobs = entries"
        )
        child.send("2")
        reading = until(self.began.exists, bool, 20)
        assert reading, f"the read began: no {self.began}"

        start = time.monotonic()
        child.send("q")
        status = self.exit_status(child)
        took = time.monotonic() - start

        assert status == 0, f"quitting is not a failure: exit status {status}"
        assert took < 3, f"quitting took {took:.1f} s, under 3 s, with the read 8 s from done"
