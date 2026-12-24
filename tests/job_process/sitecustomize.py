"""Test seams inside the processes the bench starts: GitHub's check runs, and a fork-time SIGTERM.

GitHub's check runs are mocked inside a job the tests start when `WISEBENCH_MOCK_GITHUB` is set.

Python imports this at the start of every process whose `PYTHONPATH` holds this directory, as the
bench host's does. With `WISEBENCH_MOCK_GITHUB` naming a JSON file, `Check` makes no network call,
and each mock refuses a call the real method of its name would refuse:
`complete` sleeps the file's `pause` seconds, appends its arguments to `<file>.completed`, then
raises `RuntimeError(<the file's fails>)` if that is set. Without the variable it does nothing.

With `WISEBENCH_TERM_AS_FORKED` holding `{"argv": [...], "fired": <path>}`, the process sends itself
`SIGTERM` the moment `subprocess` has forked and started that argv, before `Popen` returns, and
touches `fired`: the instant a signal can fall between a child existing and its `Popen` object.
"""

import os

_TERM_AS_FORKED = os.environ.get("WISEBENCH_TERM_AS_FORKED")

if _TERM_AS_FORKED:
    import json
    import signal
    import subprocess
    from collections.abc import Sequence
    from pathlib import Path
    from typing import Any
    from unittest.mock import patch

    _SEAM = json.loads(_TERM_AS_FORKED)
    _REAL_FORK_EXEC = vars(subprocess)["_fork_exec"]

    def _fork_exec(args: Sequence[Any], *rest: object) -> int:
        """Fork and exec as `subprocess` does; on the seam's argv, touch `fired` and send SIGTERM.

        Args:
            args: The argv being started.
            *rest: The remaining arguments of `subprocess._fork_exec`.

        Returns:
            The child's pid.
        """
        pid = _REAL_FORK_EXEC(args, *rest)
        if [os.fsdecode(each) for each in args] == _SEAM["argv"]:
            Path(_SEAM["fired"]).touch()
            os.kill(os.getpid(), signal.SIGTERM)
        return pid

    patch.object(subprocess, "_fork_exec", _fork_exec).start()

_RULES = os.environ.get("WISEBENCH_MOCK_GITHUB")

if _RULES:
    import inspect
    import json
    import time
    from pathlib import Path
    from unittest.mock import patch

    from wisebench.lab import check

    _RULES_FILE = Path(_RULES)
    _REAL_INIT = inspect.signature(check.Check.__init__)
    _REAL_COMPLETE = inspect.signature(check.Check.complete)

    def _init(
        self: check.Check, repo: str, app_id: int, private_key: str | os.PathLike, check: str, machine: str
    ) -> None:
        """Bind the real signature, then name the check as `<check> (<machine>)`.

        Args:
            self: The check being made.
            repo: The repository.
            app_id: The GitHub app's id.
            private_key: The app's private key.
            check: The check's name.
            machine: The machine the check runs for.
        """
        _REAL_INIT.bind(self, repo, app_id, private_key, check, machine)
        self._check = f"{check} ({machine})"

    def _complete(self: check.Check, check_id: int, conclusion: str, title: str, summary: str) -> None:
        """Record the completion in `<file>.completed` after the file's pause, failing if it says so.

        Args:
            self: The check being completed.
            check_id: The check run's id.
            conclusion: The conclusion given.
            title: The title given.
            summary: The summary given.

        Raises:
            RuntimeError: The rules file names a failure.
        """
        _REAL_COMPLETE.bind(self, check_id, conclusion, title, summary)
        rules = json.loads(_RULES_FILE.read_text())
        time.sleep(rules.get("pause", 0))
        with open(f"{_RULES}.completed", "a") as completed:
            completed.write(json.dumps([self._check, check_id, conclusion, title, summary]) + "\n")
        if rules.get("fails"):
            raise RuntimeError(rules["fails"])

    patch.object(check.Check, "__init__", _init).start()
    patch.object(check.Check, "complete", _complete).start()
