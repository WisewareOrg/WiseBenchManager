"""Bench state: whether a run is executing, whether a board is closed, the timer's state.

It also changes the timer and `DISABLED`: `stop_timer` and `enable`.
"""

import subprocess
import tomllib
from dataclasses import dataclass
from pathlib import Path
from typing import Protocol

from wisebench.lab.config import settings_path

DASH = "—"
DISABLED = "DISABLED"


@dataclass(frozen=True)
class Bench:
    """What the bench itself is doing.

    Attributes:
        live: The newest run is executing.
        disabled: `DISABLED` exists in the records directory.
        timer: "on", "off" or "—".
    """

    live: bool
    disabled: bool
    timer: str


class _Run(Protocol):
    """What `lab` reads of a run: its result line and its labgrid name."""

    @property
    def result(self) -> str | None:
        """The run's result, None without a `run <result>` line.

        Returns:
            The result.
        """
        ...

    @property
    def name(self) -> str | None:
        """The job's labgrid name, None for a record without one.

        Returns:
            The name.
        """
        ...


def is_live(run: _Run, users: set[str]) -> bool:
    """Whether `run` is executing: it has no result line and its name holds the board's place.

    Args:
        run: The run.
        users: The users holding the board's place; at most one.

    Returns:
        True if the run is live.
    """
    return run.result is None and run.name in users


def timer_state(run_unit: str) -> str:
    """The run timer's state from `systemctl --user is-active`.

    Args:
        run_unit: The systemd unit base name.

    Returns:
        "on" (exit 0), "off" (exit 3), or "—" for any other exit or a failed call.
    """
    try:
        done = _systemctl_run("is-active", run_unit)
    except (OSError, subprocess.SubprocessError):
        return DASH
    return {0: "on", 3: "off"}.get(done.returncode, DASH)


def _systemctl_run(verb: str, run_unit: str | None) -> subprocess.CompletedProcess[str]:
    """The `CompletedProcess` of `systemctl --user <verb> <run_unit>.timer`, text captured.

    A `systemctl` that could not be started raises `OSError`, and a call that timed out after 1 s
    raises `subprocess.SubprocessError`.

    Args:
        verb: The `systemctl` verb.
        run_unit: The systemd unit base name. None, from a settings file with no `[run] unit`, names `None.timer`,
            which systemctl refuses, so the failure text is returned.

    Returns:
        The finished call.
    """
    argv = ["systemctl", "--user", verb, f"{run_unit}.timer"]
    return subprocess.run(argv, capture_output=True, text=True, timeout=1)


def _change_timer(verb: str, run_unit: str | None) -> str | None:
    """Stop or start the run timer: None on success, else a message-ready failure text.

    Args:
        verb: "stop" or "start".
        run_unit: The systemd unit base name. None, from a settings file with no `[run] unit`, names `None.timer`,
            which systemctl refuses, so the failure text is returned.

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


def stop_timer(run_unit: str | None) -> str | None:
    """Stop the run timer; a run in progress is the `.service` and is left alone.

    Args:
        run_unit: The systemd unit base name. None, from a settings file with no `[run] unit`, names `None.timer`,
            which systemctl refuses, so the failure text is returned.

    Returns:
        None on success, else a message-ready failure text.
    """
    return _change_timer("stop", run_unit)


def enable(directory: Path, run_unit: str | None) -> str | None:
    """Remove `DISABLED` (absent is fine), then start the run timer.

    Args:
        directory: The records directory `DISABLED` sits in.
        run_unit: The systemd unit base name. None, from a settings file with no `[run] unit`, names `None.timer`,
            which systemctl refuses, so the failure text is returned.

    Returns:
        None on success, else a message-ready failure text; the timer is not
            started when `DISABLED` cannot be removed.
    """
    try:
        (Path(directory) / DISABLED).unlink(missing_ok=True)
    except OSError as exc:
        return f"cannot remove DISABLED: {exc}"
    return _change_timer("start", run_unit)


def read_run_unit() -> str | None:
    """The `[run] unit` of the bench's settings file, or None when it is absent or does not load.

    Returns:
        The unit base name.
    """
    try:
        with open(settings_path(), "rb") as f:
            return tomllib.load(f).get("run", {}).get("unit")
    except (OSError, tomllib.TOMLDecodeError):
        return None


def read_bench(directory: Path, newest: _Run | None, run_unit: str | None, users: set[str]) -> Bench:
    """Read whether the newest run is live, whether DISABLED exists, and the timer's state.

    Args:
        directory: The board's records directory; DISABLED is checked for presence
            only.
        newest: The board's run: the live one when there is one, else the newest.
        run_unit: The systemd unit base name; None gives the timer "—".
        users: The users holding the board's place.

    Returns:
        The bench's state.
    """
    return Bench(
        live=newest is not None and is_live(newest, users),
        disabled=(Path(directory) / DISABLED).exists(),
        timer=DASH if run_unit is None else timer_state(run_unit),
    )


def closed(board: Path) -> str | None:
    """Why a board is closed, if it is: its `env.yaml` is out, or its `DISABLED` is there.

    Args:
        board: The board's folder.

    Returns:
        The reason, ready for a message; None when the board is open.
    """
    if not (board / "env.yaml").exists():
        return f"{board.name} has no env.yaml"
    if (board / "records" / DISABLED).exists():
        return f"{board.name} is DISABLED"
    return None
