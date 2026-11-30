"""`bench_state`: liveness from the run's pid, the timer's state, the run unit, and the systemctl
calls with their failure texts."""

import os
import subprocess
from datetime import UTC, datetime, timedelta

import pytest
from helpers import run_unit_settings, settings_file, start_argv, stop_argv
from status_helpers import STAMP, mark

from wisebench import bench_state, runlog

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


def live_run(pid, *extra, started=None):
    """A `kind=run` run with only a start marker naming `pid` (none when None), then `extra`.

    The marker is stamped `started`, by default the moment this is called.
    """
    token = f" pid={pid}" if pid is not None else ""
    moment = (started or datetime.now(UTC)).isoformat(timespec="seconds")
    text = f"bench: {moment} run started kind=run ref=main pr=1{token}\n" + "".join(extra)
    return runlog.parse_run(STAMP, text, {})


@pytest.mark.parametrize(
    ("pid", "result", "expected"),
    [
        ("alive", None, True),
        ("gone", None, False),
        (None, None, False),
        ("alive", "run error", False),
    ],
    ids=["alive pid", "gone pid", "no pid", "a result"],
)
def test_a_run_is_live_only_with_no_result_line_and_a_run_pid_that_is_alive(pid, result, expected):
    if pid == "gone":
        done = subprocess.Popen(["true"])
        done.wait()
        pid = done.pid
    elif pid == "alive":
        pid = os.getpid()
    run = live_run(pid, *([mark(result, 0, 9)] if result else []))

    assert bench_state.is_live(run) is expected


def test_a_pid_that_started_after_the_run_did_is_another_process_and_not_the_run():
    long_ago = datetime.now(UTC) - timedelta(days=365)

    run = live_run(os.getpid(), started=long_ago)

    assert bench_state.is_live(run) is False, "this process began long after that record"


def test_boot_time_is_read_in_whole_seconds_so_one_second_of_slack_is_allowed(request):
    child = subprocess.Popen(["sleep", "60"])
    request.addfinalizer(child.kill)
    now = datetime.now(UTC)

    near = live_run(child.pid, started=now - timedelta(seconds=1))
    far = live_run(child.pid, started=now - timedelta(seconds=30))

    assert bench_state.is_live(near) is True, "the process began a second after the record"
    assert bench_state.is_live(far) is False, "the process began half a minute after the record"


def test_read_bench_combines_disabled_presence_liveness_and_timer(tmp_path, systemctl):
    """disabled = DISABLED exists (content unread); live = is_live of the newest run; timer =
    timer_state(run_unit), the dash for a None unit; no newest run is not live."""
    systemctl.answer("is-active", returncode=0)
    newest = live_run(os.getpid())

    quiet = bench_state.read_bench(tmp_path, newest, "bench-run")
    assert quiet == bench_state.Bench(live=True, disabled=False, timer="on")

    (tmp_path / "DISABLED").write_bytes(b"\xff\xfe not text")
    disabled = bench_state.read_bench(tmp_path, newest, None)
    assert disabled == bench_state.Bench(live=True, disabled=True, timer="—")
    assert len(systemctl.calls) == 1

    first_launch = bench_state.read_bench(tmp_path, None, "bench-run")
    assert first_launch == bench_state.Bench(live=False, disabled=True, timer="on")
