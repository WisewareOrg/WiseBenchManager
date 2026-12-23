"""A layer's suite, written and run under `pytester` with the plugin loaded, in or outside a job.

The contract tests of the plugin and of the `proxy` fixture both build on `SuiteCase`.
"""

from pathlib import Path
from types import SimpleNamespace

import pytest


class SuiteCase:
    """A pytester run outside a job until `in_a_job`, and the clone whose tree it must not write.

    Every pytest run in pytester's folder, in process or as a child, runs its tests in the order
    written: pytester clears `PYTEST_ADDOPTS`, so the folder's ini switches pytest-randomly off.
    """

    @pytest.fixture(autouse=True)
    def _suite(self, pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, bench_clone: SimpleNamespace) -> None:
        """Make the pytester folder's ini and hold the fixtures the case's methods use.

        Args:
            pytester: Runs the suite.
            monkeypatch: Sets and clears the job environment.
            bench_clone: The mock state folder, whose tree must stay unwritten.
        """
        pytester.makeini("[pytest]\naddopts = -p no:randomly\n")
        self.pytester = pytester
        self.monkeypatch = monkeypatch
        self.clone = bench_clone
        monkeypatch.delenv("BENCH_RECORD_DIR", raising=False)

    def in_a_job(self) -> Path:
        """Run as the job process does: `BENCH_RECORD_DIR` names a fresh folder, returned.

        Returns:
            The record folder.
        """
        record_dir = self.pytester.path / "record"
        self.monkeypatch.setenv("BENCH_RECORD_DIR", str(record_dir))
        return record_dir

    def write(self, source: str, name: str | None = None) -> None:
        """Write the suite's one module of `source`, named `name` or after the running test.

        Args:
            source: The module's text.
            name: The module's name; None names it after the running test.
        """
        if name is None:
            self.pytester.makepyfile(source)
        else:
            self.pytester.makepyfile(**{name: source})

    def run(self, source: str, *args: str) -> pytest.RunResult:
        """Write a suite of `source` and run pytest on it with `args`; pytest's `RunResult`.

        Args:
            source: The module's text.
            *args: The arguments to pytest.

        Returns:
            The run's result.
        """
        self.write(source)
        return self.pytester.runpytest(*args)

    def written(self, *patterns: str) -> list[Path]:
        """Every file matching `patterns` under the clone's parent folder and pytester's.

        Args:
            *patterns: The glob patterns.

        Returns:
            The matching files, sorted.
        """
        return sorted(
            found
            for folder in (self.clone.root.parent, self.pytester.path)
            for pattern in patterns
            for found in folder.rglob(pattern)
        )
