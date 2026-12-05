"""Records: the records directory read into runs, re-parsed only when a file changed."""

import json
import os
import re
from pathlib import Path
from typing import Any

from wisebench.tui.runlog import Run, parse_run

_NAME_RE = re.compile(r"^(?P<stamp>.+?)(?:-(?P<suffix>\d+))?$")
_SUITES = ("host_suite", "target_suite")


def _order(name: str) -> tuple[str, int]:
    """Sort key putting `<stamp>-10` after `<stamp>-2`; the bare stamp is suffix 1.

    Args:
        name: A record folder's name.

    Returns:
        The stamp and the suffix.
    """
    match = _NAME_RE.match(name)
    assert match is not None, "the pattern matches any non-empty name"
    return match["stamp"], int(match["suffix"] or 1)


def _mtime_and_size(path: Path) -> tuple[int, int] | None:
    """(mtime_ns, size) of `path`, or None when it does not exist.

    Args:
        path: The file.

    Returns:
        Its modification time in nanoseconds and its size, or None.
    """
    try:
        info = path.stat()
    except FileNotFoundError:
        return None
    return info.st_mtime_ns, info.st_size


def _reports(path: Path) -> list[Any]:
    """The JSON lines of a `report.jsonl`; a line that does not parse (a cut one) is skipped.

    Args:
        path: The `report.jsonl`.

    Returns:
        The parsed lines.
    """
    out = []
    for line in path.read_text(encoding="utf-8", errors="replace").splitlines():
        try:
            out.append(json.loads(line))
        except ValueError:
            continue
    return out


class Records:
    """The runs under a records directory, re-parsed only when a file's (mtime, size) changed.

    Attributes:
        directory: The records directory.
    """

    directory: Path

    def __init__(self, directory: str | Path) -> None:
        """An empty cache over `directory`.

        Args:
            directory: The records directory.
        """
        self.directory = Path(directory)
        self._cache = {}

    def runs(self) -> list[Run]:
        """Every run folder holding a `bench.log` that has a `run started` line, newest first.

        A folder that vanishes or cannot be read is left out.

        Returns:
            The runs, newest first.
        """
        try:
            names = [e.name for e in os.scandir(self.directory) if e.is_dir()]
        except OSError:
            names = []
        runs, seen = [], set()
        for name in sorted(names, key=_order, reverse=True):
            try:
                run = self._run(name)
            except OSError:
                continue
            if run is not None:
                seen.add(name)
                if run.started is not None:
                    runs.append(run)
        self._cache = {name: self._cache[name] for name in seen}
        return runs

    def _run(self, name: str) -> Run | None:
        """The run in folder `name` from the cache or a parse; None without a `bench.log`.

        Args:
            name: The record folder's name.

        Returns:
            The run, or None.
        """
        folder = self.directory / name
        paths = [folder / "bench.log", *(folder / suite / "report.jsonl" for suite in _SUITES)]
        signature = tuple(_mtime_and_size(path) for path in paths)
        if signature[0] is None:
            return None
        if name in self._cache and self._cache[name][0] == signature:
            return self._cache[name][1]
        text = paths[0].read_bytes().decode("utf-8", errors="replace")
        reports = {suite: _reports(path) for suite, path in zip(_SUITES, paths[1:], strict=True) if path.exists()}
        run = parse_run(name, text, reports)
        self._cache[name] = (signature, run)
        return run
