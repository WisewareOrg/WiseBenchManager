"""A layer's suite, written and run under `pytester` with the plugin loaded, in or outside a job.

The contract tests of the plugin and of the `proxy` fixture both build on `SuiteCase`.
"""

import pytest


class SuiteCase:
    """A pytester run outside a job until `in_a_job`, and the clone whose tree it must not write.

    Every pytest run in pytester's folder, in process or as a child, runs its tests in the order
    written: pytester clears `PYTEST_ADDOPTS`, so the folder's ini switches pytest-randomly off.
    """

    @pytest.fixture(autouse=True)
    def _suite(self, pytester, monkeypatch, bench_clone):
        pytester.makeini("[pytest]\naddopts = -p no:randomly\n")
        self.pytester = pytester
        self.monkeypatch = monkeypatch
        self.clone = bench_clone
        monkeypatch.delenv("BENCH_RECORD_DIR", raising=False)

    def in_a_job(self):
        """Run as the job process does: `BENCH_RECORD_DIR` names a fresh folder, returned."""
        record_dir = self.pytester.path / "record"
        self.monkeypatch.setenv("BENCH_RECORD_DIR", str(record_dir))
        return record_dir

    def write(self, source, name=None):
        """Write the suite's one module of `source`, named `name` or after the running test."""
        if name is None:
            self.pytester.makepyfile(source)
        else:
            self.pytester.makepyfile(**{name: source})

    def run(self, source, *args):
        """Write a suite of `source` and run pytest on it with `args`; pytest's `RunResult`."""
        self.write(source)
        return self.pytester.runpytest(*args)

    def written(self, *patterns):
        """Every file matching `patterns` under the clone's parent folder and pytester's."""
        return sorted(
            found
            for folder in (self.clone.root.parent, self.pytester.path)
            for pattern in patterns
            for found in folder.rglob(pattern)
        )
