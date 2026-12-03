"""GitHub's check runs, faked inside a job the tests start, when `WISEBENCH_FAKE_GITHUB` is set.

Python imports this at the start of every process whose `PYTHONPATH` holds this directory, as the
bench host's does. With `WISEBENCH_FAKE_GITHUB` naming a JSON file, `Check` makes no network call,
and each fake refuses a call the real method of its name would refuse:
`complete` sleeps the file's `pause` seconds, appends its arguments to `<file>.completed`, then
raises `RuntimeError(<the file's fails>)` if that is set. Without the variable it does nothing.
"""

import os

_RULES = os.environ.get("WISEBENCH_FAKE_GITHUB")

if _RULES:
    import inspect
    import json
    import time
    from pathlib import Path

    from wisebench.lab import check

    _REAL_INIT = inspect.signature(check.Check.__init__)
    _REAL_COMPLETE = inspect.signature(check.Check.complete)

    def _init(self, repo, app_id, private_key, check, machine):
        _REAL_INIT.bind(self, repo, app_id, private_key, check, machine)
        self.name = f"{check} ({machine})"

    def _complete(self, check_id, conclusion, title, summary):
        _REAL_COMPLETE.bind(self, check_id, conclusion, title, summary)
        rules = json.loads(Path(_RULES).read_text())
        time.sleep(rules.get("pause", 0))
        with open(f"{_RULES}.completed", "a") as completed:
            completed.write(json.dumps([self.name, check_id, conclusion, title, summary]) + "\n")
        if rules.get("fails"):
            raise RuntimeError(rules["fails"])

    check.Check.__init__ = _init
    check.Check.complete = _complete
