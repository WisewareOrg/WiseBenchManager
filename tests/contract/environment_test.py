"""The candidate's environment against uv and mise.

`Candidate.run` makes each tree's own locked environment, and runs the suites from it.
"""

import os
import subprocess
from pathlib import Path

import pytest

from tests.bench_host import LayerMock, LayerProject
from tests.helpers import (
    a_job,
    already_held,
    git,
    head_sha,
    repo_with_one_commit,
    write_bench_toml,
    write_lg_env,
)
from wisebench.lab import candidate


class TestTheTreesOwnEnvironment:
    """README "What a layer provides" and "The job" and ADR 0007 rev 1: the tree's own environment.

    Each tree's environment is made by real `uv sync --locked` under `mise exec`, offline.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, layer_project: LayerProject, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
        """Sync offline from the worker's uv cache, in `tmp_path`, the working directory.

        Args:
            layer_project: The locked project and its filled uv cache.
            monkeypatch: Sets the uv variables and the working directory.
            tmp_path: The test's own temporary directory.
        """
        monkeypatch.setenv("UV_CACHE_DIR", str(layer_project.cache))
        monkeypatch.setenv("UV_OFFLINE", "1")
        monkeypatch.chdir(tmp_path)
        self.project, self.tmp_path = layer_project, tmp_path

    def log_text(self) -> str:
        """The text of the run's `bench.log`.

        Returns:
            The log's text.
        """
        return next((self.tmp_path / "records").rglob("bench.log")).read_text()

    def test_each_suite_imports_wisebench_from_the_trees_own_venv_with_its_mise_toml_applied(self) -> None:
        """The suites run on the tree's own `.venv` under `mise exec`, with its `mise.toml`.

        The tree is a layer mock whose lock pins this checkout's `wisebench`. Each suite logs where
        it imported the plugin from and what it saw of the `mise.toml`.
        """
        layer = LayerMock(self.tmp_path / "layer", self.project)
        tree = layer.origin

        a_job(tree, syncs=True).run(write_lg_env(self.tmp_path), [], holding=already_held)

        suites = {each.step: each for each in layer.steps() if each.step.endswith("_suite")}
        ran = sorted(suites)
        assert ran == ["host_suite", "target_suite"], f"both suites ran: {ran}"
        for name, suite in suites.items():
            assert Path(suite.module).is_relative_to(tree / ".venv"), (
                f"{name} imported wisebench from {suite.module}, not from {tree}/.venv"
            )
            applied = suite.env.get("LAYER_MOCK_MISE")
            assert applied == "applied", f"{name} saw LAYER_MOCK_MISE={applied!r}, not the mise.toml's"

    def test_a_lock_the_project_has_moved_past_fails_the_checkout_and_is_posted(self) -> None:
        """Real uv refuses a stale lock: `stage checkout failed`, posted, naming the sync."""
        sha = self.locked_project("0.1")
        posted = []

        with pytest.raises(candidate.CandidateFailureError) as raised:
            a_job(self.tmp_path, sha=sha, syncs=True).run(
                write_lg_env(self.tmp_path),
                [],
                holding=already_held,
                post=lambda failure, run_dir: posted.append(failure),
            )

        log = self.log_text()
        assert posted == [raised.value], f"the failure was not posted exactly once: {posted}"
        assert "sync" in str(raised.value), f"the failure does not name the sync: {raised.value}"
        assert " stage checkout failed" in log, f"checkout is logged failed: {log}"
        assert "stage precondition started" not in log, f"no precondition after it: {log}"
        assert "needs to be updated" in log, f"the sync's own output is in bench.log: {log}"

    def locked_project(self, version: str) -> str:
        """Commit a dependency-free project in `tmp_path`, locked, then `version` edited.

        Args:
            version: The project's version before the edit.

        Returns:
            The commit with the edit, whose lock is stale.
        """
        repo_with_one_commit(self.tmp_path)
        pyproject = self.tmp_path / "pyproject.toml"
        template = '[project]\nname = "mock"\nversion = "{}"\nrequires-python = ">=3.10"\n'
        pyproject.write_text(template.format(version))
        subprocess.run(
            ["mise", "exec", "--", "uv", "lock"],
            cwd=self.tmp_path,
            env=os.environ,
            check=True,
            capture_output=True,
        )
        write_bench_toml(self.tmp_path)
        pyproject.write_text(template.format(f"{version}.1"))
        git(self.tmp_path, "add", "-A")
        git(self.tmp_path, "commit", "-q", "-m", "a lock that is stale")
        return head_sha(self.tmp_path)
