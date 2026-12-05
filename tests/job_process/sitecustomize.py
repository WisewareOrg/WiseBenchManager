"""Test seams inside the processes the bench starts: GitHub's check runs, and a fork-time SIGTERM.

GitHub's check runs are faked inside a job the tests start when `WISEBENCH_FAKE_GITHUB` is set.

Python imports this at the start of every process whose `PYTHONPATH` holds this directory, as the
bench host's does. With `WISEBENCH_FAKE_GITHUB` naming a JSON file, `Check` makes no network call,
and each fake refuses a call the real method of its name would refuse:
`complete` sleeps the file's `pause` seconds, appends its arguments to `<file>.completed`, then
raises `RuntimeError(<the file's fails>)` if that is set. Without the variable it does nothing.

With `WISEBENCH_TERM_AS_FORKED` holding `{"argv": [...], "fired": <path>}`, the process sends itself
`SIGTERM` the moment `subprocess` has forked and started that argv, before `Popen` returns, and
touches `fired`: the instant a signal can fall between a child existing and its `Popen` object.
"""

import os
from collections.abc import Sequence
from typing import Any

_TERM_AS_FORKED = os.environ.get("WISEBENCH_TERM_AS_FORKED")

if _TERM_AS_FORKED:
    import json
    import signal
    import subprocess
    from pathlib import Path
    from typing import cast

    _SEAM = json.loads(_TERM_AS_FORKED)
    _REAL_FORK_EXEC = cast(Any, subprocess)._fork_exec

    def _fork_exec(args: Sequence[str | bytes | os.PathLike[str]], *rest: Any) -> int:
        """The real `_fork_exec`, then, for the watched argv, the signal and the `fired` file.

        Args:
            args: The argv `subprocess` forks and executes.
            *rest: The other arguments of `subprocess._fork_exec`.

        Returns:
            The child's pid.
        """
        pid = _REAL_FORK_EXEC(args, *rest)
        if [os.fsdecode(each) for each in args] == _SEAM["argv"]:
            Path(_SEAM["fired"]).touch()
            os.kill(os.getpid(), signal.SIGTERM)
        return pid

    cast(Any, subprocess)._fork_exec = _fork_exec

_RULES = os.environ.get("WISEBENCH_FAKE_GITHUB")

if _RULES:
    import inspect
    import json
    import time
    from pathlib import Path

    from wisebench.lab import check

    _RULES_FILE = Path(_RULES)
    _REAL_INIT = inspect.signature(check.Check.__init__)
    _REAL_COMPLETE = inspect.signature(check.Check.complete)

    def _init(
        self: Any,
        repo: str | None,
        app_id: int | None,
        private_key: str | os.PathLike[str] | None,
        check: str | None,
        machine: str,
    ) -> None:
        """Name the check run and refuse the arguments the real `Check.__init__` would refuse.

        Args:
            self: The `Check` being built.
            repo: The repository, `owner/name`.
            app_id: The GitHub App's id.
            private_key: The App's key.
            check: The check run's base name.
            machine: The board type.
        """
        _REAL_INIT.bind(self, repo, app_id, private_key, check, machine)
        self.name = f"{check} ({machine})"

    def _complete(self: Any, check_id: int, conclusion: str, title: str, summary: str) -> None:
        """Record the verdict in `<file>.completed`, after the file's pause, and fail if it says so.

        Args:
            self: The `Check`.
            check_id: The run's id.
            conclusion: `success` or `failure`.
            title: The verdict's title.
            summary: The verdict's text.

        Raises:
            RuntimeError: The rules file's `fails` is set.
        """
        _REAL_COMPLETE.bind(self, check_id, conclusion, title, summary)
        rules = json.loads(_RULES_FILE.read_text())
        time.sleep(rules.get("pause", 0))
        with open(f"{_RULES}.completed", "a") as completed:
            completed.write(json.dumps([self.name, check_id, conclusion, title, summary]) + "\n")
        if rules.get("fails"):
            raise RuntimeError(rules["fails"])

    check.Check.__init__ = _init
    check.Check.complete = _complete
