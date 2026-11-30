"""`bench_state`: liveness from the lock, the timer's state, the run unit, and the systemctl calls
with their failure texts."""

import subprocess
from pathlib import Path

import pytest
from helpers import run_unit_settings, settings_file, start_argv, stop_argv
from status_helpers import STAMP, mark

from wisebench import bench_state, runlog
from wisebench.lock import Lock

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


def proc_tree(tmp_path, holders):
    """A fake /proc whose `locks` lists `holders` as (mode, pid, dev, inode) FLOCK lines."""
    proc = tmp_path / "proc"
    proc.mkdir(parents=True)
    lines = [
        f"{i}: FLOCK  ADVISORY  {mode} {pid} {dev}:{inode} 0 EOF"
        for i, (mode, pid, dev, inode) in enumerate(holders, 1)
    ]
    (proc / "locks").write_text("\n".join(lines) + ("\n" if lines else ""))
    return proc


def lock_file(tmp_path):
    """Create the records directory's lock file; return the directory and the file's inode."""
    lock = tmp_path / "records" / "lock"
    lock.parent.mkdir(exist_ok=True)
    lock.touch()
    return lock.parent, lock.stat().st_ino


def live_run(*extra):
    """A `kind=run` run with only a start marker, then `extra` log text."""
    return runlog.parse_run(STAMP, mark("run started kind=run ref=main pr=1") + "".join(extra), {})


@pytest.mark.parametrize(
    ("holders", "lock_exists", "result", "expected"),
    [
        ([("WRITE", "ff:ff", 0)], True, None, True),
        ([("WRITE", "00:2c", 1)], True, None, False),
        ([], True, None, False),
        ([("WRITE", "00:2c", 0)], False, None, False),
        ([("WRITE", "00:2c", 0)], True, "run error", False),
    ],
    ids=["holder (device ignored)", "other inode", "no holder", "no lock file", "result line"],
)
def test_a_run_is_live_only_with_no_result_line_and_a_write_flock_on_the_lock_inode(
    tmp_path, holders, lock_exists, result, expected
):
    directory, inode = lock_file(tmp_path)
    proc = proc_tree(tmp_path, [(mode, 4242, dev, inode + skew) for mode, dev, skew in holders])
    if not lock_exists:
        (directory / "lock").unlink()
    run = live_run(*([mark(result, 0, 9)] if result else []))

    assert bench_state.is_live(directory, run, proc) is expected


def test_is_live_agrees_with_the_real_lock_and_the_real_proc(tmp_path):
    """The fake /proc is backed: `Lock` takes a real flock and the real /proc/locks shows it."""
    if not Path("/proc/locks").exists():
        pytest.skip("no /proc/locks")
    with Lock(tmp_path):
        assert bench_state.is_live(tmp_path, live_run(), Path("/proc")) is True
    assert bench_state.is_live(tmp_path, live_run(), Path("/proc")) is False


def test_garbage_lines_in_proc_locks_are_skipped_before_a_valid_holder(tmp_path):
    directory, inode = lock_file(tmp_path)
    proc = proc_tree(tmp_path, [("WRITE", 4242, "00:2c", inode)])
    valid = (proc / "locks").read_text()
    (proc / "locks").write_text(
        "\n1: FLOCK ADVISORY\n2: FLOCK  ADVISORY  WRITE 9 00:2c:notanumber 0 EOF\n"
        "3: FLOCK  ADVISORY  WRITE 9 nocolon 0 EOF\n" + valid
    )

    assert bench_state.is_live(directory, live_run(), proc) is True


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
    directory, inode = lock_file(tmp_path)
    proc = proc_tree(tmp_path, [("WRITE", 4242, "00:2c", inode)])
    systemctl.answer("is-active", returncode=0)
    newest = live_run()

    quiet = bench_state.read_bench(directory, newest, "bench-run", proc)
    assert quiet == bench_state.Bench(live=True, disabled=False, timer="on")

    (directory / "DISABLED").write_bytes(b"\xff\xfe not text")
    disabled = bench_state.read_bench(directory, newest, None, proc)
    assert disabled == bench_state.Bench(live=True, disabled=True, timer="—")
    assert len(systemctl.calls) == 1

    first_launch = bench_state.read_bench(directory, None, "bench-run", proc)
    assert first_launch == bench_state.Bench(live=False, disabled=True, timer="on")
