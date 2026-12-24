"""Bench state: whether a run is executing, whether a board is closed, the timer's state.

It also stops and starts the timer: `stop_timer` and `enable`.
"""

import subprocess
import tomllib
from dataclasses import dataclass
from pathlib import Path
from typing import Protocol

from wisebench.lab.config import settings_path

DASH = "—"


@dataclass(frozen=True)
class Bench:
    """What the bench itself is doing.

    Attributes:
        live: The newest run is executing.
        timer: "on", "off" or "—".
    """

    live: bool
    timer: str


class _Run(Protocol):
    """The attributes of a run that this module reads."""

    @property
    def result(self) -> str | None:
        """The run's result; None without a result line."""
        ...

    @property
    def name(self) -> str | None:
        """The job's labgrid name; None for a record without one."""
        ...


def is_live(run: _Run, users: set[str]) -> bool:
    """Whether `run` is executing: it has no result line and its name holds the board's place.

    Args:
        run: The run.
        users: The users holding the board's place; at most one.

    Returns:
        bool: True if the run is live.
    """
    return run.result is None and run.name in users


def timer_state(run_unit: str) -> str:
    """The run timer's state from `systemctl --user is-active`.

    Args:
        run_unit: The systemd unit base name.

    Returns:
        str: "on" (exit 0), "off" (exit 3), or "—" for any other exit or a failed call.
    """
    try:
        done = _systemctl_run("is-active", run_unit)
    except (OSError, subprocess.SubprocessError):
        return DASH
    return {0: "on", 3: "off"}.get(done.returncode, DASH)


def _systemctl_run(verb: str, run_unit: str) -> subprocess.CompletedProcess[str]:
    """The `CompletedProcess` of `systemctl --user <verb> <run_unit>.timer`, text captured.

    Only `subprocess.run` raises: `OSError` if `systemctl` could not be started, and
    `subprocess.SubprocessError` if the call timed out after 1 s.

    Args:
        verb: The `systemctl` verb.
        run_unit: The systemd unit base name.

    Returns:
        The completed process.

    Raises:
        OSError: `systemctl` could not be started.
        subprocess.SubprocessError: The call timed out after 1 s.
    """
    argv = ["systemctl", "--user", verb, f"{run_unit}.timer"]
    return subprocess.run(argv, capture_output=True, text=True, timeout=1)


def _change_timer(verb: str, run_unit: str) -> str | None:
    """Stop or start the run timer: None on success, else a message-ready failure text.

    Args:
        verb: "stop" or "start".
        run_unit: The systemd unit base name.

    Returns:
        None on exit 0, else `systemctl failed: <detail>` -- stderr, else the exit
            code, else the exception's text. Never raises.
    """
    try:
        done = _systemctl_run(verb, run_unit)
    except (OSError, subprocess.SubprocessError) as exc:
        return f"systemctl failed: {exc}"
    if done.returncode == 0:
        return None
    return f"systemctl failed: {done.stderr.strip() or f'exit {done.returncode}'}"


def stop_timer(run_unit: str) -> str | None:
    """Stop the run timer; a run in progress is the `.service` and is left alone.

    Args:
        run_unit: The systemd unit base name.

    Returns:
        str | None: None on success, else a message-ready failure text.
    """
    return _change_timer("stop", run_unit)


def enable(run_unit: str) -> str | None:
    """Start the run timer.

    Args:
        run_unit: The systemd unit base name.

    Returns:
        str | None: None on success, else a message-ready failure text.
    """
    return _change_timer("start", run_unit)


def read_run_unit() -> str | None:
    """The `[run] unit` of the bench's settings file, or None when it is absent or does not load.

    Returns:
        str | None: The unit base name.
    """
    try:
        with open(settings_path(), "rb") as f:
            return tomllib.load(f).get("run", {}).get("unit")
    except (OSError, tomllib.TOMLDecodeError):
        return None


def read_bench(newest: _Run | None, run_unit: str | None, users: set[str]) -> Bench:
    """Read whether the newest run is live and the timer's state.

    Args:
        newest: The board's run: the live one when there is one, else the newest.
        run_unit: The systemd unit base name; None gives the timer "—".
        users: The users holding the board's place.

    Returns:
        Bench: The bench's state.
    """
    return Bench(
        live=newest is not None and is_live(newest, users),
        timer=DASH if run_unit is None else timer_state(run_unit),
    )


def closed(board: Path) -> str | None:
    """Why a board is closed, if it is: its `env.yaml` is out.

    Args:
        board: The board's folder.

    Returns:
        str | None: The reason, ready for a message; None when the board is open.
    """
    if not (board / "env.yaml").exists():
        return f"{board.name} has no env.yaml"
    return None
