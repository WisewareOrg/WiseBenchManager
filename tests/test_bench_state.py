"""`bench_state`: liveness from labgrid's users, the timer's state, the run unit and systemctl.

The systemctl calls are read with their failure texts.
"""

import subprocess
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest
from bench_host import Coordinator
from conftest import Systemctl
from helpers import run_unit_settings, settings_file, start_argv, stop_argv
from status_helpers import OLDER, STAMP, mark, run_log

from wisebench.lab import bench_state
from wisebench.tui import bench_io, runlog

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


def test_stop_timer_stops_the_timer_unit_with_the_query_timeout_and_returns_none(systemctl: Systemctl) -> None:
    """`stop_timer` asks systemctl to stop `<unit>.timer`, with a one-second timeout, and returns None.

    Args:
        systemctl: The recorded `systemctl` calls.
    """
    assert bench_state.stop_timer("bench-run") is None

    ((argv, kwargs),) = systemctl.invocations
    assert argv == stop_argv("bench-run")
    assert kwargs["timeout"] == 1


@pytest.mark.parametrize(("answer", "text"), FAILURES)
def test_stop_timer_returns_the_failure_text_and_does_not_raise(
    systemctl: Systemctl, answer: dict[str, Any], text: str
) -> None:
    """A failed `stop`, in each way it can fail, comes back as the text and raises nothing.

    Args:
        systemctl: The recorded `systemctl` calls.
        answer: What `systemctl stop` returns or raises.
        text: The failure text expected.
    """
    systemctl.answer("stop", **answer)

    assert bench_state.stop_timer("bench-run") == text


def test_enable_removes_disabled_then_starts_the_timer_unit(systemctl: Systemctl, tmp_path: Path) -> None:
    """`enable` deletes the `DISABLED` file and starts `<unit>.timer`, with a one-second timeout.

    Args:
        systemctl: The recorded `systemctl` calls.
        tmp_path: The state folder holding `DISABLED`.
    """
    (tmp_path / "DISABLED").write_text("2026-11-13T00:00:00+00:00\nboom\n")

    assert bench_state.enable(tmp_path, "bench-run") is None

    assert not (tmp_path / "DISABLED").exists()
    ((argv, kwargs),) = systemctl.invocations
    assert argv == start_argv("bench-run")
    assert kwargs["timeout"] == 1


def test_enable_without_a_disabled_file_still_starts_the_timer(systemctl: Systemctl, tmp_path: Path) -> None:
    """`enable` in a folder with no `DISABLED` file starts the timer all the same.

    Args:
        systemctl: The recorded `systemctl` calls.
        tmp_path: A state folder with no `DISABLED` file.
    """
    assert bench_state.enable(tmp_path, "bench-run") is None

    assert systemctl.calls == [start_argv("bench-run")]


@pytest.mark.parametrize(("answer", "text"), FAILURES)
def test_enable_returns_the_start_failure_text_and_does_not_raise(
    systemctl: Systemctl, tmp_path: Path, answer: dict[str, Any], text: str
) -> None:
    """A failed `start`, in each way it can fail, comes back as the text and raises nothing.

    Args:
        systemctl: The recorded `systemctl` calls.
        tmp_path: The state folder.
        answer: What `systemctl start` returns or raises.
        text: The failure text expected.
    """
    systemctl.answer("start", **answer)

    assert bench_state.enable(tmp_path, "bench-run") == text


def test_enable_that_cannot_remove_disabled_says_so_and_does_not_start_the_timer(
    systemctl: Systemctl, tmp_path: Path
) -> None:
    """A `DISABLED` that is a directory cannot be unlinked: `enable` says so and calls systemctl not at all.

    Args:
        systemctl: The recorded `systemctl` calls.
        tmp_path: The state folder, whose `DISABLED` is a directory.
    """
    (tmp_path / "DISABLED").mkdir()
    with pytest.raises(OSError) as refused:
        (tmp_path / "DISABLED").unlink()

    assert bench_state.enable(tmp_path, "bench-run") == f"cannot remove DISABLED: {refused.value}"

    assert systemctl.calls == []


NAME = "ci-zero-5585caf"


def live_run(*extra: str, started: str = "run started kind=run ref=main pr=1 name=" + NAME) -> runlog.Run:
    """A `kind=run` run with only a start marker, then `extra` log text.

    Args:
        *extra: Log text after the start marker.
        started: The start marker's event text.

    Returns:
        The run, as parsed.
    """
    return runlog.parse_run(STAMP, mark(started) + "".join(extra), {})


@pytest.mark.parametrize(
    ("run", "users", "expected"),
    [
        (live_run(), {NAME, "someone"}, True),
        (live_run(), {"someone"}, False),
        (live_run(), set(), False),
        (live_run(mark("run passed", 9)), {NAME}, False),
        (live_run(started="run started kind=run ref=main pr=1"), {NAME}, False),
    ],
    ids=["its name holds the board", "another name", "nobody", "result line", "record from main"],
)
def test_a_run_is_live_only_with_no_result_line_and_its_name_among_labgrids_users(
    run: runlog.Run, users: set[str], expected: bool
) -> None:
    """`is_live` is true for a run with no result line whose name is among labgrid's users.

    Args:
        run: The run.
        users: The names labgrid lists as users of the board.
        expected: Whether the run is live.
    """
    live = bench_state.is_live(run, users)

    assert live is expected, f"is_live is {live} for users {users}"


def test_the_run_started_line_names_the_run() -> None:
    """The run's name is the `name=` its started line ends in."""
    run = live_run()

    assert run.name == NAME, f"the run's name is read from its started line, not {run.name!r}"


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
    systemctl: Systemctl, answer: dict[str, Any], expected: str
) -> None:
    """`timer_state` asks `is-active` with a one-second timeout and words each answer, or its failure.

    Args:
        systemctl: The recorded `systemctl` calls.
        answer: What `systemctl is-active` returns or raises.
        expected: The state `timer_state` gives.
    """
    systemctl.answer("is-active", **answer)

    assert bench_state.timer_state("bench-run") == expected

    ((command, kwargs),) = systemctl.invocations
    assert command == ["systemctl", "--user", "is-active", "bench-run.timer"]
    assert kwargs["timeout"] == 1


@pytest.mark.parametrize(
    ("settings", "unit"),
    [
        (None, None),
        ("[run\nunit = ", None),
        ('[github]\nrepo = "a/b"\n', None),
        (run_unit_settings(), "bench-run"),
    ],
    ids=["no file", "invalid toml", "no [run] table", "a [run] unit"],
)
def test_read_run_unit_is_the_settings_run_unit_and_none_without_one(settings: str | None, unit: str | None) -> None:
    """The run unit is the settings file's `[run] unit`, and None for a missing, invalid or tableless file.

    Args:
        settings: The settings file's text; None for no file.
        unit: The unit expected.
    """
    if settings is not None:
        settings_file().parent.mkdir(parents=True, exist_ok=True)
        settings_file().write_text(settings)

    assert bench_state.read_run_unit() == unit


def test_read_bench_combines_disabled_presence_liveness_and_timer(tmp_path: Path, systemctl: Systemctl) -> None:
    """Read the bench's state from `DISABLED`, the newest run and the timer.

    `disabled` is whether `DISABLED` exists, its content unread; `live` is `is_live` of the newest
    run; `timer` is `timer_state(run_unit)`, the dash for a None unit; no newest run is not live.

    Args:
        tmp_path: The directory holding the records folder.
        systemctl: The recorded `systemctl` calls.
    """
    directory = tmp_path / "records"
    directory.mkdir()
    users = {NAME}
    systemctl.answer("is-active", returncode=0)
    newest = live_run()

    quiet = bench_state.read_bench(directory, newest, "bench-run", users)
    assert quiet == bench_state.Bench(live=True, disabled=False, timer="on")

    (directory / "DISABLED").write_bytes(b"\xff\xfe not text")
    disabled = bench_state.read_bench(directory, newest, None, users)
    assert disabled == bench_state.Bench(live=True, disabled=True, timer="—")
    assert len(systemctl.calls) == 1

    first_launch = bench_state.read_bench(directory, None, "bench-run", users)
    assert first_launch == bench_state.Bench(live=False, disabled=True, timer="on")


class TestTheLiveRunOnABoard:
    """The board's lock decides its live run: the unfinished record whose name holds the board.

    Attributes:
        HOLDER: The labgrid name of the run that holds the board.
        WAITER: The labgrid name of the run waiting for it.
    """

    HOLDER, WAITER = "hand-prod-aaaaaaa", "hand-prod-bbbbbbb"

    @pytest.fixture(autouse=True)
    def _board(self, bench_clone: SimpleNamespace, coordinator: Coordinator) -> None:
        """Make the place and two unfinished runs, one holding the board and one waiting for it.

        Args:
            bench_clone: The fake state folder.
            coordinator: The real coordinator the place is made on.
        """
        self.coordinator = coordinator
        coordinator.create_place("prod")
        self.root = bench_clone.root
        records = self.root / "boards" / "prod" / "records"
        for stamp, name in ((OLDER, self.HOLDER), (STAMP, self.WAITER)):
            (records / stamp).mkdir(parents=True)
            (records / stamp / "bench.log").write_text(run_log("target_suite", name=name))
        (records.parent / "env.yaml").write_text("targets: {}\n")
        coordinator.hold("prod", user=self.HOLDER)
        coordinator.client("reserve", "--prio", "-1", "name=prod", user=self.WAITER)

    def test_the_run_holding_the_board_is_first_and_live_though_a_newer_one_waits(self) -> None:
        """The older run holds the board, so it is listed first and is live."""
        seen = bench_io.BenchIO(self.root, "prod").look()

        first = seen.runs[0].record
        assert first == OLDER, f"the holder's run comes first, not {first}"
        assert seen.bench.live is True, "the run holding the board is live"

    def test_with_the_board_free_a_waiting_jobs_newer_run_is_not_live(self) -> None:
        """Once the holder lets go, the newest run is listed first and, only waiting, is not live."""
        self.coordinator.release("prod", user=self.HOLDER)

        seen = bench_io.BenchIO(self.root, "prod").look()

        first = seen.runs[0].record
        assert first == STAMP, f"the newest run comes first, not {first}"
        assert seen.bench.live is False, "a job waiting for the board is not live on it"
