"""Bench state of one board: whether its run is executing, whether it is disabled, its timer.

It also changes the timer and `DISABLED`: `stop_timer` and `enable`.
"""

import subprocess
from dataclasses import dataclass
from pathlib import Path

DASH = "—"
DISABLED = "DISABLED"


@dataclass(frozen=True)
class Bench:
    """What the bench itself is doing.

    Args:
        live (bool): The newest run is executing.
        disabled (bool): `DISABLED` exists in the records directory.
        timer (str): "on", "off" or "—".
    """

    live: bool
    disabled: bool
    timer: str


def unit(board):
    """The systemd instance name of a board's run: `bench-run@<board>`.

    Args:
        board (str): The board's name.

    Returns:
        str: The unit base name; its `.service` is the run and its `.timer` the schedule.
    """
    return f"bench-run@{board}"


def is_live(run_unit):
    """Whether a board's run is executing: its `.service` is active.

    Args:
        run_unit (str): The unit base name, see `unit`.

    Returns:
        bool: True if `systemctl --user is-active` exits 0; False for any other exit or a failed
        call.
    """
    try:
        return _systemctl_run("is-active", f"{run_unit}.service").returncode == 0
    except (OSError, subprocess.SubprocessError):
        return False


def timer_state(run_unit):
    """The run timer's state from `systemctl --user is-active`.

    Args:
        run_unit (str): The systemd unit base name.

    Returns:
        str: "on" (exit 0), "off" (exit 3), or "—" for any other exit or a failed call.
    """
    try:
        done = _systemctl_run("is-active", f"{run_unit}.timer")
    except (OSError, subprocess.SubprocessError):
        return DASH
    return {0: "on", 3: "off"}.get(done.returncode, DASH)


def _systemctl_run(verb, name):
    """The `CompletedProcess` of `systemctl --user <verb> <name>`, text captured.

    Raises:
        OSError: `systemctl` could not be started.
        subprocess.SubprocessError: The call timed out after 1 s.
    """
    argv = ["systemctl", "--user", verb, name]
    return subprocess.run(argv, capture_output=True, text=True, timeout=1)


def _change_timer(verb, run_unit):
    """Stop or start the run timer: None on success, else a message-ready failure text.

    Args:
        verb (str): "stop" or "start".
        run_unit (str): The systemd unit base name.

    Returns:
        str | None: None on exit 0, else `systemctl failed: <detail>` -- stderr, else the exit
            code, else the exception's text. Never raises.
    """
    try:
        done = _systemctl_run(verb, f"{run_unit}.timer")
    except (OSError, subprocess.SubprocessError) as exc:
        return f"systemctl failed: {exc}"
    if done.returncode == 0:
        return None
    return f"systemctl failed: {done.stderr.strip() or f'exit {done.returncode}'}"


def stop_timer(run_unit):
    """Stop the run timer; a run in progress is the `.service` and is left alone.

    Args:
        run_unit (str): The systemd unit base name.

    Returns:
        str | None: None on success, else a message-ready failure text.
    """
    return _change_timer("stop", run_unit)


def enable(directory, run_unit):
    """Remove `DISABLED` (absent is fine), then start the run timer.

    Args:
        directory (pathlib.Path): The records directory `DISABLED` sits in.
        run_unit (str): The systemd unit base name.

    Returns:
        str | None: None on success, else a message-ready failure text; the timer is not
            started when `DISABLED` cannot be removed.
    """
    try:
        (Path(directory) / DISABLED).unlink(missing_ok=True)
    except OSError as exc:
        return f"cannot remove DISABLED: {exc}"
    return _change_timer("start", run_unit)


def read_bench(directory, newest, run_unit):
    """Read whether the newest run is live, whether DISABLED exists, and the timer's state.

    Args:
        directory (pathlib.Path): The records directory; DISABLED is checked for presence only.
        newest (Run | None): The newest run.
        run_unit (str): The unit base name, see `unit`.

    Returns:
        Bench: The bench's state.
    """
    return Bench(
        live=newest is not None and newest.result is None and is_live(run_unit),
        disabled=(Path(directory) / DISABLED).exists(),
        timer=timer_state(run_unit),
    )
