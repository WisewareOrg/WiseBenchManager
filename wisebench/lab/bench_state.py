"""Bench state: whether a run is executing, whether a board is closed, the timer's state.

It also stops and starts the timer: `stop_timer` and `enable`.
"""

import subprocess
import tomllib
from dataclasses import dataclass

from wisebench.lab.config import settings_path

DASH = "—"


@dataclass(frozen=True)
class Bench:
    """What the bench itself is doing.

    Args:
        live (bool): The newest run is executing.
        timer (str): "on", "off" or "—".
    """

    live: bool
    timer: str


def is_live(run, users):
    """Whether `run` is executing: it has no result line and its name holds the board's place.

    Args:
        run (Run): The run.
        users (set[str]): The users holding the board's place; at most one.

    Returns:
        bool: True if the run is live.
    """
    return run.result is None and run.name in users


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


def enable(run_unit):
    """Start the run timer.

    Args:
        run_unit (str): The systemd unit base name.

    Returns:
        str | None: None on success, else a message-ready failure text.
    """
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


def read_bench(newest, run_unit, users):
    """Read whether the newest run is live and the timer's state.

    Args:
        newest (Run | None): The board's run: the live one when there is one, else the newest.
        run_unit (str | None): The systemd unit base name; None gives the timer "—".
        users (set[str]): The users holding the board's place.

    Returns:
        Bench: The bench's state.
    """
    return Bench(
        live=newest is not None and is_live(newest, users),
        timer=DASH if run_unit is None else timer_state(run_unit),
    )


def closed(board):
    """Why a board is closed, if it is: its `env.yaml` is out.

    Args:
        board (pathlib.Path): The board's folder.

    Returns:
        str | None: The reason, ready for a message; None when the board is open.
    """
    if not (board / "env.yaml").exists():
        return f"{board.name} has no env.yaml"
    return None
