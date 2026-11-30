"""Bench state: whether a run is executing, whether the bench is disabled, the timer's state.

It also changes the timer and `DISABLED`: `stop_timer` and `enable`.
"""

import os
import subprocess
import tomllib
from dataclasses import dataclass
from pathlib import Path

from wisebench.config import settings_path

DASH = "—"
DISABLED = "DISABLED"
_BOOT_SLACK = 2  # seconds: `btime` is read in whole seconds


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


def is_live(run):
    """Whether `run` is executing.

    It is when the run has no result and its pid is a process that started no later than the run's
    own `run started` line. A process that started after that line reuses the pid, as after a
    reboot, and is not the run.

    Args:
        run (Run): The run.

    Returns:
        bool: False for a run with a result or no pid or start time, or whose pid is gone or is a
        later process.
    """
    if run.result is not None or run.pid is None or run.started is None:
        return False
    try:
        began = _process_start(run.pid)
    except (OSError, ValueError, IndexError):
        return False
    return began <= run.started.timestamp() + _BOOT_SLACK


def _process_start(pid):
    """When process `pid` started, as seconds since the epoch, from `/proc`.

    Raises:
        OSError: There is no such process.
    """
    stat = Path(f"/proc/{pid}/stat").read_text()
    ticks = int(stat.rpartition(")")[2].split()[19])
    boot = next(
        int(line.split()[1])
        for line in Path("/proc/stat").read_text().splitlines()
        if line.startswith("btime ")
    )
    return boot + ticks / os.sysconf("SC_CLK_TCK")


def timer_state(run_unit):
    """The run timer's state from `systemctl --user is-active`.

    Args:
        run_unit (str): The systemd unit base name.

    Returns:
        str: "on" (exit 0), "off" (exit 3), or "—" for any other exit or a failed call.
    """
    try:
        done = _systemctl_run("is-active", run_unit)
    except (OSError, subprocess.SubprocessError):
        return DASH
    return {0: "on", 3: "off"}.get(done.returncode, DASH)


def _systemctl_run(verb, run_unit):
    """The `CompletedProcess` of `systemctl --user <verb> <run_unit>.timer`, text captured.

    Raises:
        OSError: `systemctl` could not be started.
        subprocess.SubprocessError: The call timed out after 1 s.
    """
    argv = ["systemctl", "--user", verb, f"{run_unit}.timer"]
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
        done = _systemctl_run(verb, run_unit)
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


def read_run_unit():
    """The `[run] unit` of the bench's settings file, or None when it is absent or does not load.

    Returns:
        str | None: The unit base name.
    """
    try:
        with open(settings_path(), "rb") as f:
            return tomllib.load(f).get("run", {}).get("unit")
    except (OSError, tomllib.TOMLDecodeError):
        return None


def read_bench(directory, newest, run_unit):
    """Read whether the newest run is live, whether DISABLED exists, and the timer's state.

    Args:
        directory (pathlib.Path): The records directory; DISABLED is checked for presence only.
        newest (Run | None): The newest run.
        run_unit (str | None): The systemd unit base name; None gives the timer "—".

    Returns:
        Bench: The bench's state.
    """
    return Bench(
        live=newest is not None and is_live(newest),
        disabled=(Path(directory) / DISABLED).exists(),
        timer=DASH if run_unit is None else timer_state(run_unit),
    )
