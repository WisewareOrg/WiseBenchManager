"""`bench_state`: liveness from labgrid's users, the timer's state, the run unit, and the systemctl
calls with their failure texts."""

import subprocess

import pytest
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
    pytest.param(
        dict(raises=OSError("no systemctl")), "systemctl failed: no systemctl", id="oserror"
    ),
    pytest.param(
        dict(raises=subprocess.TimeoutExpired("systemctl", 1)),
        f"systemctl failed: {subprocess.TimeoutExpired('systemctl', 1)}",
        id="timeout",
    ),
]


def test_stop_timer_stops_the_timer_unit_with_the_query_timeout_and_returns_none(systemctl):
    assert bench_state.stop_timer("bench-run") is None

    ((argv, kwargs),) = systemctl.invocations
    assert argv == stop_argv("bench-run")
    assert kwargs["timeout"] == 1


@pytest.mark.parametrize(("answer", "text"), FAILURES)
def test_stop_timer_returns_the_failure_text_and_does_not_raise(systemctl, answer, text):
    systemctl.answer("stop", **answer)

    assert bench_state.stop_timer("bench-run") == text


def test_enable_starts_the_timer_unit_with_the_query_timeout_and_returns_none(systemctl):
    assert bench_state.enable("bench-run") is None

    ((argv, kwargs),) = systemctl.invocations
    assert argv == start_argv("bench-run"), f"the timer unit is started: {argv}"
    assert kwargs["timeout"] == 1, f"the call has the query timeout: {kwargs}"


def test_enable_removes_disabled_then_starts_the_timer_unit(systemctl, tmp_path):
    (tmp_path / "DISABLED").write_text("2026-11-13T00:00:00+00:00\nboom\n")

    assert bench_state.enable(tmp_path, "bench-run") is None

    assert not (tmp_path / "DISABLED").exists()
    ((argv, kwargs),) = systemctl.invocations
    assert argv == start_argv("bench-run")
    assert kwargs["timeout"] == 1


def test_enable_without_a_disabled_file_still_starts_the_timer(systemctl, tmp_path):
    assert bench_state.enable(tmp_path, "bench-run") is None

    assert systemctl.calls == [start_argv("bench-run")]


@pytest.mark.parametrize(("answer", "text"), FAILURES)
def test_enable_returns_the_start_failure_text_and_does_not_raise(
    systemctl, tmp_path, answer, text
):
    systemctl.answer("start", **answer)

    assert bench_state.enable(tmp_path, "bench-run") == text


def test_enable_that_cannot_remove_disabled_says_so_and_does_not_start_the_timer(
    systemctl, tmp_path
):
    (tmp_path / "DISABLED").mkdir()
    with pytest.raises(OSError) as refused:
        (tmp_path / "DISABLED").unlink()

    assert bench_state.enable(tmp_path, "bench-run") == f"cannot remove DISABLED: {refused.value}"

    assert systemctl.calls == []


NAME = "ci-zero-5585caf"


def live_run(*extra, started="run started kind=run ref=main pr=1 name=" + NAME):
    """A `kind=run` run with only a start marker, then `extra` log text."""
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
    run, users, expected
):
    live = bench_state.is_live(run, users)

    assert live is expected, f"is_live is {live} for users {users}"


def test_the_run_started_line_names_the_run():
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
def test_the_timer_is_asked_with_is_active_and_a_one_second_timeout(systemctl, answer, expected):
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
def test_read_run_unit_is_the_settings_run_unit_and_none_without_one(settings, unit):
    if settings is not None:
        settings_file().parent.mkdir(parents=True, exist_ok=True)
        settings_file().write_text(settings)

    assert bench_state.read_run_unit() == unit


def test_read_bench_combines_disabled_presence_liveness_and_timer(tmp_path, systemctl):
    """disabled = DISABLED exists (content unread); live = is_live of the newest run; timer =
    timer_state(run_unit), the dash for a None unit; no newest run is not live."""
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


@pytest.mark.parametrize(
    ("newest", "answer", "live", "timer"),
    [
        (live_run(), dict(returncode=0), True, "on"),
        (None, dict(returncode=3), False, "off"),
    ],
    ids=["live with the timer on", "idle with the timer off"],
)
def test_read_bench_gives_liveness_and_the_timer(systemctl, newest, answer, live, timer):
    systemctl.answer("is-active", **answer)

    read = bench_state.read_bench(newest, "bench-run", {NAME})

    assert (read.live, read.timer) == (live, timer), f"the bench's liveness and timer: {read}"


@pytest.mark.parametrize(
    ("env_yaml", "stale", "reason"),
    [
        (True, False, None),
        (True, True, None),
        (False, False, "prod has no env.yaml"),
    ],
    ids=["env.yaml present", "env.yaml present beside a stale DISABLED", "env.yaml absent"],
)
def test_a_board_is_closed_only_by_a_missing_env_yaml(tmp_path, env_yaml, stale, reason):
    board = tmp_path / "prod"
    (board / "records").mkdir(parents=True)
    if env_yaml:
        (board / "env.yaml").write_text("targets: {}\n")
    if stale:
        (board / "records" / "DISABLED").write_text("2026-11-13T00:00:00+00:00\nboom\n")

    closed = bench_state.closed(board)

    assert closed == reason, f"the board is closed for {reason!r}, not {closed!r}"


class TestTheLiveRunOnABoard:
    """The board's lock decides its live run: the unfinished record whose name holds the board."""

    HOLDER, WAITER = "hand-prod-aaaaaaa", "hand-prod-bbbbbbb"

    @pytest.fixture(autouse=True)
    def _board(self, bench_clone, coordinator):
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

    def test_the_run_holding_the_board_is_first_and_live_though_a_newer_one_waits(self):
        seen = bench_io.BenchIO(self.root, "prod").look()

        first = seen.runs[0].record
        assert first == OLDER, f"the holder's run comes first, not {first}"
        assert seen.bench.live is True, "the run holding the board is live"

    def test_with_the_board_free_a_waiting_jobs_newer_run_is_not_live(self):
        self.coordinator.release("prod", user=self.HOLDER)

        seen = bench_io.BenchIO(self.root, "prod").look()

        first = seen.runs[0].record
        assert first == STAMP, f"the newest run comes first, not {first}"
        assert seen.bench.live is False, "a job waiting for the board is not live on it"
