"""`bench_state`: liveness from labgrid's users, the timer's state, the run unit and closed boards.

The systemctl calls are recorded by the root conftest's `systemctl` mock.
"""

import subprocess
from collections.abc import Callable
from pathlib import Path
from typing import Any

import pytest

from conftest import Systemctl
from tests.helpers import run_unit_settings, settings_file, start_argv, stop_argv, writes
from tests.status_helpers import STAMP, mark
from wisebench.lab import bench_state
from wisebench.tui import runlog

FAILURES = [
    pytest.param(
        dict(returncode=1, stderr="Unit bench-run.timer not found.\n"),
        "systemctl failed: Unit bench-run.timer not found.",
        id="stderr",
    ),
    pytest.param(dict(returncode=5, stderr=""), "systemctl failed: exit 5", id="no stderr"),
    pytest.param(dict(raises=OSError("no systemctl")), "systemctl failed: no systemctl", id="oserror"),
    pytest.param(
        dict(raises=subprocess.TimeoutExpired("systemctl", 1)),
        f"systemctl failed: {subprocess.TimeoutExpired('systemctl', 1)}",
        id="timeout",
    ),
]


CHANGES = [
    pytest.param(bench_state.stop_timer, "stop", stop_argv, id="disable"),
    pytest.param(bench_state.enable, "start", start_argv, id="enable"),
]
NAME = "ci-zero-5585caf"


def live_run(*extra: str, started: str = "run started kind=run ref=main pr=1 name=" + NAME) -> runlog.Run:
    """A `kind=run` run with only a start marker, then `extra` log text.

    Args:
        *extra: Log text after the start marker.
        started: The start marker's event.

    Returns:
        The parsed run.
    """
    return runlog.parse_run(STAMP, mark(started) + "".join(extra), {})


class TestTheTimer:
    """README "Running it", the watch view: `:disable` and `:enable` change the CI timer.

    The bottom bar reports the timer's state.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, systemctl: Systemctl) -> None:
        """Hold the root conftest's `systemctl` mock.

        Args:
            systemctl: The recording `systemctl` mock.
        """
        self.systemctl = systemctl

    def assert_one_call(self) -> tuple[list[str], dict[str, Any]]:
        """Fail unless one systemctl call was made; it, as `(argv, keyword arguments)`.

        Returns:
            The call's `(argv, keyword arguments)`.
        """
        calls = self.systemctl.invocations
        assert len(calls) == 1, f"one systemctl call is made: {calls}"
        return calls[0]

    @pytest.mark.parametrize(("change", "verb", "argv"), CHANGES)
    def test_a_change_runs_its_verb_on_the_timer_unit_with_the_query_timeout(
        self, change: Callable[[str], str | None], verb: str, argv: Callable[[str], list[str]]
    ) -> None:
        """A change sends its verb to the timer unit with the 1 s query timeout and returns None.

        Args:
            change: The change under test.
            verb: The systemctl verb it sends.
            argv: Builds the expected command for a unit.
        """
        returned = change("bench-run")

        command, kwargs = self.assert_one_call()
        assert returned is None, f"a change that worked returns None, not {returned!r}"
        assert command == argv("bench-run"), f"the timer unit is sent {verb}: {command}"
        assert kwargs["timeout"] == 1, f"the call has the 1 s query timeout: {kwargs}"

    @pytest.mark.parametrize(("change", "verb", "argv"), CHANGES)
    @pytest.mark.parametrize(("answer", "text"), FAILURES)
    def test_a_change_that_fails_returns_the_failure_text_and_does_not_raise(
        self,
        change: Callable[[str], str | None],
        verb: str,
        argv: Callable[[str], list[str]],
        answer: dict[str, Any],
        text: str,
    ) -> None:
        """A change whose systemctl call fails returns the failure text and does not raise.

        Args:
            change: The change under test.
            verb: The systemctl verb it sends.
            argv: Builds the expected command for a unit.
            answer: What the systemctl mock answers.
            text: The failure text expected.
        """
        self.systemctl.answer(verb, **answer)

        returned = change("bench-run")

        assert returned == text, f"the failure text is {text!r}, not {returned!r}"

    @pytest.mark.parametrize(
        ("answer", "expected"),
        [
            (dict(returncode=0), "on"),
            (dict(returncode=3), "off"),
            (dict(returncode=1), "—"),
            (dict(raises=FileNotFoundError("systemctl")), "—"),
            (dict(raises=subprocess.TimeoutExpired("systemctl", 1)), "—"),
        ],
        ids=["active", "inactive", "failed", "no systemctl", "timeout"],
    )
    def test_the_timer_is_asked_with_is_active_and_a_one_second_timeout(
        self, answer: dict[str, Any], expected: str
    ) -> None:
        """The timer is asked with `is-active` and a 1 s timeout, and its state read from the answer.

        Args:
            answer: What the systemctl mock answers.
            expected: The timer state expected.
        """
        self.systemctl.answer("is-active", **answer)

        state = bench_state.timer_state("bench-run")

        command, kwargs = self.assert_one_call()
        assert state == expected, f"the timer reads {expected!r}, not {state!r}"
        assert command == ["systemctl", "--user", "is-active", "bench-run.timer"], (
            f"the timer unit is asked is-active: {command}"
        )
        assert kwargs["timeout"] == 1, f"the call has the 1 s query timeout: {kwargs}"

    @pytest.mark.parametrize(
        ("newest", "unit", "answer", "live", "timer"),
        [
            (live_run(), "bench-run", dict(returncode=0), True, "on"),
            (None, "bench-run", dict(returncode=3), False, "off"),
            (live_run(), None, dict(returncode=0), True, "—"),
        ],
        ids=["live with the timer on", "idle with the timer off", "no run unit: no timer"],
    )
    def test_read_bench_gives_liveness_and_the_timer(
        self, newest: runlog.Run | None, unit: str | None, answer: dict[str, Any], live: bool, timer: str
    ) -> None:
        """`read_bench` gives whether the newest run is live and the timer's state.

        Args:
            newest: The board's newest run.
            unit: The run unit.
            answer: What the systemctl mock answers.
            live: Whether the bench is expected live.
            timer: The timer state expected.
        """
        self.systemctl.answer("is-active", **answer)

        read = bench_state.read_bench(newest, unit, {NAME})

        assert read.live == live, f"the bench is live only while its run holds the board: {read}"
        assert read.timer == timer, f"the timer is its state, or the dash with no unit: {read}"


class TestLiveness:
    """README "Running it", the watch view: the run whose name holds the board's place is live."""

    @pytest.mark.parametrize(
        ("run", "users", "expected"),
        [
            (live_run(), {NAME, "someone"}, True),
            (live_run(), {"someone"}, False),
            (live_run(), set(), False),
            (live_run(mark("run passed", 9)), {NAME}, False),
            (live_run(started="run started kind=run ref=main pr=1"), {NAME}, False),
        ],
        ids=[
            "its name holds the board",
            "another name",
            "nobody",
            "result line",
            "record from main",
        ],
    )
    def test_a_run_is_live_only_with_no_result_line_and_its_name_among_labgrids_users(
        self, run: runlog.Run, users: set[str], expected: bool
    ) -> None:
        """A run is live only with no result line and its name among labgrid's users.

        Args:
            run: The run.
            users: The users holding the board's place.
            expected: Whether the run is expected live.
        """
        live = bench_state.is_live(run, users)

        assert live is expected, f"is_live is {live} for users {users}, not {expected}"

    def test_the_run_started_line_names_the_run(self) -> None:
        """The run's name is read from its started line."""
        run = live_run()

        assert run.name == NAME, f"the run's name is read from its started line, not {run.name!r}"


class TestTheRunUnit:
    """README "What a layer provides": the settings file's `[run] unit` names the CI timer."""

    @pytest.fixture(autouse=True)
    def _setup(self) -> None:
        """The settings file the root conftest writes, which each row replaces or removes."""
        self.file = settings_file()

    @pytest.mark.parametrize(
        ("arrange", "unit"),
        [
            pytest.param(Path.unlink, None, id="no file"),
            pytest.param(writes("[run\nunit = "), None, id="invalid toml"),
            pytest.param(writes('[github]\nrepo = "a/b"\n'), None, id="no [run] table"),
            pytest.param(writes(run_unit_settings()), "bench-run", id="a [run] unit"),
        ],
    )
    def test_read_run_unit_is_the_settings_run_unit_and_none_without_one(
        self, arrange: Callable[[Path], object], unit: str | None
    ) -> None:
        """`read_run_unit` is the settings file's `[run] unit`, and None without one.

        Args:
            arrange: Replaces or removes the settings file.
            unit: The run unit expected.
        """
        arrange(self.file)

        read = bench_state.read_run_unit()

        assert read == unit, f"the run unit is {unit!r}, not {read!r}"


ENV_YAML = "targets: {}\n"
STALE_DISABLED = "2026-11-13T00:00:00+00:00\nboom\n"


class TestAClosedBoard:
    """README "More than one board": a board is closed while its `env.yaml` is out."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path) -> None:
        """Make an empty board folder with a records folder.

        Args:
            tmp_path: The test's temporary folder.
        """
        self.board = tmp_path / "prod"
        (self.board / "records").mkdir(parents=True)

    @pytest.mark.parametrize(
        ("files", "reason"),
        [
            ({"env.yaml": ENV_YAML}, None),
            ({"env.yaml": ENV_YAML, "records/DISABLED": STALE_DISABLED}, None),
            ({}, "prod has no env.yaml"),
        ],
        ids=["env.yaml present", "env.yaml present beside a stale DISABLED", "env.yaml absent"],
    )
    def test_a_board_is_closed_only_by_a_missing_env_yaml(self, files: dict[str, str], reason: str | None) -> None:
        """A board is closed only by a missing `env.yaml`.

        Args:
            files: The files written into the board folder, by relative name.
            reason: The closed reason expected, or None for an open board.
        """
        for name, text in files.items():
            (self.board / name).write_text(text)

        closed = bench_state.closed(self.board)

        assert closed == reason, f"the board is closed for {reason!r}, not {closed!r}"
