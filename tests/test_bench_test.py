"""`BenchTest.run`: one test per failure class, the happy-path order and the real suite.

Also the git helpers `resolve`, `preview` and `fetch_from`, and the tree functions `make_worktree`
and `checkout_commit`.
"""

import contextlib
import functools
import os
import re
import shutil
import signal
import subprocess
import sys
import sysconfig
import tempfile
from collections.abc import Callable, Iterator
from pathlib import Path
from typing import Any, BinaryIO, Literal, NoReturn

import pytest
from helpers import (
    TIMES_OUT,
    Sentinel,
    a_job,
    git,
    head_sha,
    hold,
    marker_lines,
    repo_with_one_commit,
    stub_popen,
    worktrees,
    write_bench_toml,
    write_lg_env,
    write_suite,
)
from tenacity import Retrying, stop_after_delay, wait_fixed

from wisebench.lab import bench_test

type _Call = tuple[str | list[str], Any]


def test_a_dirty_tree_raises_runtime_error(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A dirty tree raises RuntimeError.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    (tmp_path / "tracked.txt").write_text("changed\n")
    bench = a_job(tmp_path)
    with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
        bench.run("env.yaml", [], holding=hold)


def test_a_failing_precondition_hook_is_a_bench_failure(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A failing precondition hook is a bench failure, and bench.log's last line is the error.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, precondition="exit 9")
    bench = a_job(tmp_path)
    with pytest.raises(bench_test.BenchFailure, match="precondition exited 9"):
        bench.run("env.yaml", [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert lines[-1].endswith("run error")


def test_a_failing_build_hook_is_a_candidate_failure(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A failing build hook is a candidate failure, marked failed in bench.log.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, build="exit 3")
    bench = a_job(tmp_path)
    with pytest.raises(bench_test.CandidateFailure, match="build exited 3"):
        bench.run("env.yaml", [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage build failed reason=build exited 3") for line in lines)
    assert re.fullmatch(r"bench: \S+ run failed", lines[-1])


def test_a_failing_host_suite_is_a_candidate_failure(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A failing host_suite is a candidate failure.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=False)
    bench = a_job(tmp_path)
    with pytest.raises(bench_test.CandidateFailure, match="host_suite failed"):
        bench.run("env.yaml", [], holding=hold)


def test_a_failing_target_suite_is_a_candidate_failure(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A failing target_suite is a candidate failure.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=False)
    lg_env = write_lg_env(tmp_path)
    bench = a_job(tmp_path)
    with pytest.raises(bench_test.CandidateFailure, match="target_suite failed"):
        bench.run(lg_env, [], holding=hold)


@pytest.fixture
def lg_env(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> str:
    """A layer checkout in `tmp_path` whose hooks and both suites pass, run with real subprocesses.

    The working directory is the checkout. A test overrides what it needs by writing the
    `bench.toml` or a suite again.

    Args:
        monkeypatch: Restores the working directory and `subprocess.run`.
        tmp_path: The test's own temporary directory.

    Returns:
        The path of the labgrid env file (`LG_ENV`).
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=True)
    return write_lg_env(tmp_path)


def _stub_subprocess(monkeypatch: pytest.MonkeyPatch) -> list[_Call]:
    """Stub `bench_test.subprocess.run` and `bench_test._run_step`.

    Every call's command and environment are recorded in the order made.

    Args:
        monkeypatch: Restores both at teardown.

    Returns:
        One `(command, env)` pair per call, in order: `command` is the shell string for a hook or the
            arg list for git and pytest; `env` is the `env=` kwarg passed, `None` if omitted.
    """
    calls = []

    def fake_run(command: str | list[str], **kwargs: Any) -> subprocess.CompletedProcess[str]:
        """Record the call; answer `git rev-parse` and `git status` as a clean checkout does.

        Args:
            command: The shell string or argv.
            **kwargs: The keyword arguments of `subprocess.run`.

        Returns:
            The scripted result.
        """
        recorded = command if isinstance(command, str) else list(command)
        calls.append((recorded, kwargs.get("env")))
        if isinstance(command, list) and command[:2] == ["git", "rev-parse"]:
            return subprocess.CompletedProcess(command, 0, stdout="deadbeef\n")
        if isinstance(command, list) and command[:2] == ["git", "status"]:
            return subprocess.CompletedProcess(command, 0, stdout="")
        return subprocess.CompletedProcess(command, 0)

    def fake_step(command: str | list[str], **kwargs: Any) -> int:
        """Record the call; the step exits 0.

        Args:
            command: The shell string or argv.
            **kwargs: The keyword arguments of `_run_step`.

        Returns:
            0.
        """
        calls.append((command if isinstance(command, str) else list(command), kwargs.get("env")))
        return 0

    monkeypatch.setattr(bench_test.subprocess, "run", fake_run)
    monkeypatch.setattr(bench_test, "_run_step", fake_step)
    return calls


def _is_git(call: _Call) -> bool:
    """Whether a recorded call is a git command.

    Args:
        call: A recorded call.

    Returns:
        True if it is.
    """
    return isinstance(call[0], list) and call[0][:1] == ["git"]


def _is_sync(call: _Call) -> bool:
    """Whether a recorded call is the candidate environment's `uv sync`.

    Args:
        call: A recorded call.

    Returns:
        True if it is.
    """
    return isinstance(call[0], list) and call[0][:4] == ["mise", "exec", "--", "uv"]


def _is_probe(call: _Call) -> bool:
    """Whether a recorded call is the start probe: the candidate's `pytest --help`.

    Args:
        call: A recorded call.

    Returns:
        True if it is.
    """
    command = call[0]
    return isinstance(command, list) and command[:3] == ["mise", "exec", "--"] and (command[-1] == "--help")


def _steps(calls: list[_Call]) -> list[_Call]:
    """The recorded hook and suite calls, without the git ones and the environment's.

    Args:
        calls: The recorded calls.

    Returns:
        The hook and suite calls.
    """
    return [call for call in calls if not _is_git(call) and not _is_sync(call) and not _is_probe(call)]


def _suite_command(tree: Path, suite: str) -> list[str]:
    """The first words of a suite's command: pytest in the tree's own environment, under mise.

    Args:
        tree: The tree the suite runs in.
        suite: The suite's directory.

    Returns:
        The command's first words.
    """
    return ["mise", "exec", "--", str(tree / ".venv" / "bin" / "python"), "-m", "pytest", suite]


def test_the_happy_path_calls_everything_in_order(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """A normal run calls the hooks, both suites and --bench-candidate, in order.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.delenv("PYTHONUNBUFFERED", raising=False)
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)
    bench = a_job(tmp_path, sha="deadbeef", runs_environment_method=True)

    bench.run("env.yaml", ["-k", "x"], holding=hold)

    precondition, build, bundle, host, board_precondition, target = _steps(calls)
    checkouts = [i for i, call in enumerate(calls) if call[0][:2] == ["git", "checkout"]]
    assert not any(call[0][:2] == ["git", "rev-parse"] for call in calls if _is_git(call))
    assert any(call[0][:2] == ["git", "status"] for call in calls if _is_git(call))
    assert len(checkouts) == 2
    assert checkouts[0] < calls.index(precondition)
    assert calls.index(host) < checkouts[1] < calls.index(board_precondition)
    assert precondition[0] == "true"
    assert board_precondition[0] == "true"
    assert build[0] == "true"
    assert bundle[0] == "true"
    host_command, host_env = host
    target_command, target_env = target
    assert host_command[:7] == _suite_command(tmp_path, "host_suite")
    assert "--lg-env" not in host_command
    assert "-k" not in host_command
    assert target_command[:7] == _suite_command(tmp_path, "target_suite")
    assert target_command[target_command.index("--lg-env") + 1] == "env.yaml"
    assert target_command[target_command.index("--bench-candidate") + 1] == "deadbeef"
    assert target_command[-2:] == ["-k", "x"]
    for suite_command in (host_command, target_command):
        assert "--capture=tee-sys" in suite_command
    assert target_command.index("--capture=tee-sys") < target_command.index("-k")

    assert "BENCH_SKIP_BUILD" not in precondition[1]
    assert target_env["BENCH_SHA"] == "deadbeef"
    assert host_env["PYTHONUNBUFFERED"] == "1"
    assert target_env["PYTHONUNBUFFERED"] == "1"


def test_a_phase_never_fetches(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """No phase runs `git fetch`: the fetch is the queue's.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    _stub_subprocess(monkeypatch)
    network = []
    stub_popen(monkeypatch, lambda command: ("", "", 0), calls=network)
    write_bench_toml(tmp_path)

    a_job(tmp_path, sha="deadbeef").run("env.yaml", [], holding=hold)

    fetches = [command for command in network if command[:2] == ["git", "fetch"]]
    assert fetches == [], f"no phase runs git fetch: {fetches}"


def test_each_suite_gets_its_own_record_dir_inside_the_run_folder(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """Each suite's BENCH_RECORD_DIR is its stage's folder inside the run folder, and no hook's.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)

    a_job(tmp_path, sha="deadbeef", runs_environment_method=True).run("env.yaml", [], holding=hold)

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent.resolve()
    precondition, _build, _bundle, host, _board_precondition, target = _steps(calls)
    assert precondition[1].get("BENCH_RECORD_DIR") is None
    assert host[1]["BENCH_RECORD_DIR"] == str(run_dir / "host_suite")
    assert target[1]["BENCH_RECORD_DIR"] == str(run_dir / "target_suite")


def test_skip_build_skips_build_bundle_and_the_host_suite(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """skip_build skips build, bundle and the host suite, and passes no --bench-candidate.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)
    bench = a_job(tmp_path, sha="deadbeef", skip_build=True, runs_environment_method=True)

    bench.run("env.yaml", ["-k", "x"], holding=hold)

    precondition, target = _steps(calls)
    target_command, target_env = target
    assert precondition[0] == "true"
    assert target_command[:7] == _suite_command(tmp_path, "target_suite")
    assert "--bench-candidate" not in target_command
    assert target_command[target_command.index("--lg-env") + 1] == "env.yaml"
    assert target_command[-2:] == ["-k", "x"]

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage build skipped") for line in lines)
    assert any(line.endswith("stage bundle skipped") for line in lines)
    assert any(line.endswith("stage host_suite skipped") for line in lines)
    assert not any(line.endswith("stage build started") for line in lines)

    assert precondition[1]["BENCH_SKIP_BUILD"] == "true"
    assert target_env["BENCH_SKIP_BUILD"] == "true"


def test_a_real_pytest_subprocess_clears_addopts(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """_run_suite clears the checkout's ini-file addopts.

    Args:
        tmp_path: The test's own temporary directory.
        monkeypatch: Patches the environment and attributes for this test only.
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    ini = '[tool.pytest.ini_options]\naddopts = "--no-such-option"\n'
    (tmp_path / "pyproject.toml").write_text(ini)
    write_suite(tmp_path, "suite", passing=True)
    bench = a_job(tmp_path, sha="deadbeef")
    with open(tmp_path / "bench.log", "ab+") as log:
        bench._run_suite("suite_stage", tmp_path / "run", "suite", {**os.environ}, [], log, python=sys.executable)


def test_run_suite_raises_bench_failure_when_pytest_itself_faults(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """`pytest` exiting nonzero for a usage error is BenchFailure, not CandidateFailure.

    Args:
        tmp_path: The test's own temporary directory.
        monkeypatch: Patches the environment and attributes for this test only.
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    write_suite(tmp_path, "suite", passing=True)
    bench = a_job(tmp_path, sha="deadbeef")
    with (
        open(tmp_path / "bench.log", "wb") as log,
        pytest.raises(bench_test.BenchFailure, match="pytest exited"),
    ):
        bench._run_suite(
            "suite_stage",
            tmp_path / "run",
            "suite",
            {**os.environ},
            ["--no-such-flag"],
            log,
            python=sys.executable,
        )


def test_a_fixture_setup_error_is_a_bench_failure_not_a_candidate_failure(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A fixture raising during setup is a bench failure, not a candidate failure.

    Args:
        tmp_path: The test's own temporary directory.
        monkeypatch: Patches the environment and attributes for this test only.
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    suite = tmp_path / "suite"
    suite.mkdir()
    (suite / "test_one.py").write_text(
        "import pytest\n\n"
        "@pytest.fixture\n"
        "def broken():\n"
        "    raise RuntimeError('board unreachable')\n\n"
        "def test_one(broken):\n"
        "    pass\n"
    )
    bench = a_job(tmp_path, sha="deadbeef")
    with (
        open(tmp_path / "bench.log", "wb") as log,
        pytest.raises(bench_test.BenchFailure, match="pytest exited"),
    ):
        bench._run_suite("suite_stage", tmp_path / "run", "suite", {**os.environ}, [], log, python=sys.executable)


_SYNC = ["mise", "exec", "--", "uv", "sync", "--locked"]


def _probe(tree: Path) -> list[str]:
    """The start probe's command for `tree`: its own pytest's `--help`, with the plugins loaded.

    Args:
        tree: The tree probed.

    Returns:
        The command.
    """
    return [
        "mise",
        "exec",
        "--",
        str(tree / ".venv" / "bin" / "python"),
        "-m",
        "pytest",
        "--rootdir",
        str(tree),
        "-o",
        "addopts=",
        "--help",
    ]


def _locked_project(path: Path, version: str) -> str:
    """Commit a dependency-free project at `path`, locked offline, then `version` edited.

    Args:
        path: An empty directory.
        version: The version locked; the edit appends `.1`.

    Returns:
        The commit with the edit, whose lock is stale.
    """
    repo_with_one_commit(path)
    pyproject = path / "pyproject.toml"
    template = '[project]\nname = "toy"\nversion = "{}"\nrequires-python = ">=3.10"\n'
    pyproject.write_text(template.format(version))
    subprocess.run(
        ["mise", "exec", "--", "uv", "lock"],
        cwd=path,
        env={**os.environ, "UV_OFFLINE": "1"},
        check=True,
        capture_output=True,
    )
    write_bench_toml(path)
    pyproject.write_text(template.format(f"{version}.1"))
    git(path, "add", "-A")
    git(path, "commit", "-q", "-m", "a lock that is stale")
    return head_sha(path)


def _venv_with_plugin(tree: Path, plugin_dir: Path, *, importable: bool) -> None:
    """Make `tree/.venv` see this interpreter's packages, plus a `pytest11` plugin.

    The plugin is the scratch entry point `brokenp`; its module imports, or raises `ImportError`.

    Args:
        tree: The checkout.
        plugin_dir: Where the plugin's files go.
        importable: Whether the plugin's module imports.
    """
    subprocess.run(
        [sys.executable, "-m", "venv", "--without-pip", str(tree / ".venv")],
        check=True,
        capture_output=True,
    )
    dist = plugin_dir / "brokenp-1.0.dist-info"
    dist.mkdir(parents=True)
    (dist / "METADATA").write_text("Metadata-Version: 2.1\nName: brokenp\nVersion: 1.0\n")
    (dist / "entry_points.txt").write_text("[pytest11]\nbrokenp = brokenp\n")
    (plugin_dir / "brokenp.py").write_text("" if importable else 'raise ImportError("the plugin would not import")\n')
    site_packages = next((tree / ".venv").glob("lib/python*/site-packages"))
    host = sysconfig.get_paths()["purelib"]
    (site_packages / "scratch.pth").write_text(f'import site; site.addsitedir("{host}")\n{plugin_dir}\n')


class TestCandidateEnvironment:
    """The candidate's environment: synced and probed under `mise exec` before any precondition."""

    @pytest.fixture(autouse=True)
    def setup(self, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
        """Work in `tmp_path`, which is the checkout the jobs run in.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
            tmp_path: The test's own temporary directory.
        """
        self.monkeypatch = monkeypatch
        self.tmp_path = tmp_path
        monkeypatch.chdir(tmp_path)

    def run_stubbed_job(self) -> list[_Call]:
        """Run a job whose subprocesses are recorded, not run; two phases, both hooks passing.

        Returns:
            The calls, each `(command, env)`, in the order made.
        """
        calls = _stub_subprocess(self.monkeypatch)
        write_bench_toml(self.tmp_path)
        a_job(self.tmp_path, sha="deadbeef", runs_environment_method=True).run("env.yaml", [], holding=hold)
        return calls

    def log_lines(self) -> list[str]:
        """The lines of the run's `bench.log`.

        Returns:
            The lines.
        """
        return next((self.tmp_path / "records").rglob("bench.log")).read_text().splitlines()

    def run_posting(
        self, job: bench_test.BenchTest, lg_env: str
    ) -> tuple[bench_test.CandidateFailure | None, list[bench_test.CandidateFailure | None]]:
        """Run `job`, collecting what it posts.

        Args:
            job: The job to run.
            lg_env: The labgrid env file.

        Returns:
            The failure `run` raised, or None; and what `post` was called with.
        """
        posted = []
        failure = None
        try:
            job.run(lg_env, [], holding=hold, post=lambda failure, run_dir: posted.append(failure))
        except bench_test.CandidateFailure as raised:
            failure = raised
        return failure, posted

    def test_each_phase_syncs_then_probes_before_its_precondition(self) -> None:
        """Each phase's checkout runs `uv sync --locked`, then `pytest --help`, via `mise exec`."""
        calls = self.run_stubbed_job()

        syncs = [call for call in calls if _is_sync(call)]
        probes = [call for call in calls if _is_probe(call)]
        assert [call[0] for call in syncs] == [_SYNC, _SYNC], "each phase syncs once, exactly so"
        assert [call[0] for call in probes] == [_probe(self.tmp_path)] * 2, (
            "each phase probes once, with the candidate's own pytest"
        )
        precondition, _build, _bundle, _host, board_precondition, _target = _steps(calls)
        checkouts = [i for i, call in enumerate(calls) if call[0][:2] == ["git", "checkout"]]
        for phase, hook in enumerate((precondition, board_precondition)):
            checkout = checkouts[phase]
            sync = calls.index(syncs[phase])
            probe = calls.index(probes[phase])
            hook_at = calls.index(hook)
            assert checkout < sync, f"phase {phase}: the sync ran at {sync}, before checkout {checkout}"
            assert sync < probe, f"phase {phase}: the probe ran at {probe}, before the sync {sync}"
            assert probe < hook_at, f"phase {phase}: the precondition ran at {hook_at}, before the probe {probe}"

    def test_the_probe_and_the_suites_run_without_the_host_pythonpath(self) -> None:
        """`PYTHONPATH` set for a hook reaches neither the probe nor either suite."""
        self.monkeypatch.setenv("PYTHONPATH", "/the/hosts/package/copy")

        calls = self.run_stubbed_job()

        precondition, _build, _bundle, host, _board_precondition, target = _steps(calls)
        probes = [call for call in calls if _is_probe(call)]
        assert precondition[1]["PYTHONPATH"] == "/the/hosts/package/copy", (
            "the precondition hook keeps the host's PYTHONPATH, so the strip below is measured"
        )
        assert len(probes) == 2, f"expected a probe per phase, found {len(probes)}"
        for probe in probes:
            assert "PYTHONPATH" not in probe[1], "the probe ran with the host's PYTHONPATH"
        assert "PYTHONPATH" not in host[1], "the host suite ran with the host's PYTHONPATH"
        assert "PYTHONPATH" not in target[1], "the target suite ran with the host's PYTHONPATH"

    def test_a_lock_the_project_has_moved_past_fails_the_checkout_and_is_posted(self) -> None:
        """Real uv refuses a stale lock: `stage checkout failed`, posted, naming the sync."""
        self.monkeypatch.setenv("UV_OFFLINE", "1")
        sha = _locked_project(self.tmp_path, "0.1")

        failure, posted = self.run_posting(
            a_job(self.tmp_path, sha=sha, runs_environment_method=True), write_lg_env(self.tmp_path)
        )

        lines = self.log_lines()
        assert failure is not None, "a stale lock did not fail the checkout"
        assert posted == [failure], f"the failure was not posted exactly once: {posted}"
        assert "sync" in str(failure), f"the failure does not name the sync: {failure}"
        assert any(" stage checkout failed" in line for line in lines), "checkout was not logged failed"
        assert not any("stage precondition started" in line for line in lines), (
            "the precondition started after a failed checkout"
        )
        assert any("needs to be updated" in line for line in lines), "the sync's own output is not in bench.log"

    def test_a_plugin_that_will_not_import_fails_the_probe_and_is_posted(self, lg_env: str) -> None:
        """Real pytest exits 3 on a `pytest11` plugin that will not import: checkout fails.

        Args:
            lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        """
        self.monkeypatch.setattr(bench_test.BenchTest, "_sync", lambda *args, **kwargs: None)
        _venv_with_plugin(self.tmp_path, self.tmp_path / "plugin", importable=False)

        failure, posted = self.run_posting(a_job(self.tmp_path, runs_environment_method=True), lg_env)

        lines = self.log_lines()
        assert failure is not None, "a plugin that will not import did not fail the checkout"
        assert posted == [failure], f"the failure was not posted exactly once: {posted}"
        assert "pytest" in str(failure), f"the failure does not name pytest: {failure}"
        assert any(" stage checkout failed" in line for line in lines), "checkout was not logged failed"
        assert not any("stage precondition started" in line for line in lines), (
            "the precondition started after a failed checkout"
        )
        assert any("the plugin would not import" in line for line in lines), "the probe's stderr is not in bench.log"

    def test_the_probe_passes_when_the_plugin_imports(self, lg_env: str) -> None:
        """The same environment, its plugin importing, gets past checkout and runs both suites.

        Args:
            lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        """
        self.monkeypatch.setattr(bench_test.BenchTest, "_sync", lambda *args, **kwargs: None)
        _venv_with_plugin(self.tmp_path, self.tmp_path / "plugin", importable=True)
        posted = []

        a_job(self.tmp_path, runs_environment_method=True).run(
            lg_env, [], holding=hold, post=lambda failure, run_dir: posted.append(failure)
        )

        lines = self.log_lines()
        assert posted == [None], f"a healthy environment was posted as a failure: {posted}"
        assert not any(" stage checkout failed" in line for line in lines), "checkout failed"
        assert any(line.endswith("stage target_suite passed") for line in lines), (
            "the target suite did not run to a pass"
        )
        assert not any(line.startswith("usage:") for line in lines), (
            "the probe's stdout, pytest's `--help`, reached bench.log"
        )

    def test_a_missing_mise_is_a_bench_fault_not_a_candidate_failure(self, lg_env: str) -> None:
        """With no `mise` on PATH the checkout errors as the bench's own fault, posting nothing.

        Args:
            lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        """
        only_git = self.tmp_path / "only-git"
        only_git.mkdir()
        git_path = shutil.which("git")
        assert git_path is not None, "git is on PATH"
        (only_git / "git").symlink_to(git_path)
        self.monkeypatch.setenv("PATH", str(only_git))
        posted = []

        with pytest.raises(OSError):
            a_job(self.tmp_path, runs_environment_method=True).run(
                lg_env, [], holding=hold, post=lambda failure, run_dir: posted.append(failure)
            )

        lines = self.log_lines()
        assert posted == [], f"a bench fault was posted as a candidate failure: {posted}"
        assert any(" stage checkout error" in line for line in lines), "checkout was not logged an error"
        assert re.fullmatch(r"bench: \S+ run error", lines[-1]), f"the last line is {lines[-1]!r}"


def test_hook_output_and_every_marker_land_in_bench_log_in_order(
    lg_env: str, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    """Hook output and every marker land in bench.log, in order; nothing prints to a terminal.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
        capsys: Captures what the test prints.
    """
    write_bench_toml(tmp_path, precondition="echo precondition-output")
    bench = a_job(tmp_path)

    bench.run(lg_env, [], holding=hold)

    assert capsys.readouterr() == ("", "")
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    assert "precondition-output" in log_text
    first_bench_line = next(line for line in log_text.splitlines() if line.startswith("bench: "))
    assert re.match(r"^bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 ", first_bench_line)
    lines = [re.sub(r"^bench: \S+ ", "", line) for line in log_text.splitlines() if line.startswith("bench: ")]
    checkout_end = next(line for line in lines if line.startswith("stage checkout p"))
    assert re.fullmatch(r"stage checkout passed sha=[0-9a-f]{40}", checkout_end)
    assert lines == [
        f"run started kind=test ref=HEAD name=hand-zero-{head_sha(tmp_path)[:7]}",
        "stage checkout started",
        checkout_end,
        "stage precondition started",
        "stage precondition passed",
        "stage build started",
        "stage build passed",
        "stage bundle started",
        "stage bundle passed",
        "stage host_suite started",
        "test queued host_suite/test_one.py::test_one",
        "test started host_suite/test_one.py::test_one",
        "stage host_suite passed",
        "stage checkout started",
        checkout_end,
        "stage precondition started",
        "stage precondition passed",
        "stage target_suite started",
        "test queued target_suite/test_one.py::test_one",
        "test started target_suite/test_one.py::test_one",
        "stage target_suite passed",
        "run passed",
    ]


def test_run_started_line_carries_the_pr_number_when_one_is_given(lg_env: str, tmp_path: Path) -> None:
    """BenchTest(pr=7, kind=run) writes `run started kind=run ref=<ref> pr=7`.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """
    write_bench_toml(tmp_path, precondition="true")
    bench = a_job(tmp_path, kind="run", pr=7)

    bench.run(lg_env, [], holding=hold)

    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    lines = [re.sub(r"^bench: \S+ ", "", line) for line in log_text.splitlines() if line.startswith("bench: ")]
    assert lines[0] == f"run started kind=run ref=HEAD pr=7 name=hand-zero-{head_sha(tmp_path)[:7]}"


def test_a_pinned_sha_is_built_though_the_ref_now_names_another_commit(lg_env: str, tmp_path: Path) -> None:
    """BenchTest(sha=...) builds `sha`; the record still says `ref=<as typed>`.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """
    pinned = head_sha(tmp_path)
    (tmp_path / "tracked.txt").write_text("two\n")
    git(tmp_path, "commit", "-q", "-am", "second")
    write_bench_toml(tmp_path, precondition="printf %s $BENCH_SHA > bench_sha.txt")
    bench = a_job(tmp_path, sha=pinned)

    bench.run(lg_env, [], holding=hold)

    assert (tmp_path / "bench_sha.txt").read_text() == pinned
    assert (tmp_path / "tracked.txt").read_text() == "one\n"
    lines = marker_lines(tmp_path)
    assert lines[0] == f"run started kind=test ref=HEAD name=hand-zero-{pinned[:7]}"
    assert f"stage checkout passed sha={pinned}" in lines
    assert lines[-1] == "run passed"


def test_begin_gets_the_log_after_run_started_and_before_the_first_hook(lg_env: str, tmp_path: Path) -> None:
    """`begin` is called once with the open log, after `run started`, before any hook runs.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """
    write_bench_toml(tmp_path, precondition="touch precondition-ran")
    seen = []

    def begin(log: BinaryIO) -> None:
        """Record the log's file, the markers so far and whether the precondition has run.

        Args:
            log: The run's open `bench.log`.
        """
        record = Path(f"/proc/self/fd/{log.fileno()}").resolve()
        seen.append((record, marker_lines(tmp_path), (tmp_path / "precondition-ran").exists()))

    a_job(tmp_path).run(lg_env, [], holding=hold, begin=begin)

    ((record, lines, hooked),) = seen
    assert record == next((tmp_path / "records").rglob("bench.log")).resolve(), "the run's log"
    assert lines == [f"run started kind=test ref=HEAD name=hand-zero-{head_sha(tmp_path)[:7]}"], (
        f"only the run started line is written before it: {lines}"
    )
    assert hooked is False, "no hook has run yet"


def _recording_post(
    tmp_path: Path,
) -> tuple[
    Callable[[bench_test.CandidateFailure | None, Path], None],
    list[tuple[bench_test.CandidateFailure | None, list[str], Path]],
]:
    """Make a `post` that records its argument and the marker lines so far.

    Args:
        tmp_path: The directory whose `records` hold the log.

    Returns:
        `post`, and the list its calls are appended to as `(outcome, marker lines, run folder)`.
    """
    calls = []

    def post(outcome: bench_test.CandidateFailure | None, run_dir: Path) -> None:
        """Record the call.

        Args:
            outcome: The failure posted, or None.
            run_dir: The run's own folder.
        """
        calls.append((outcome, marker_lines(tmp_path), run_dir))

    return post, calls


def test_a_passing_run_posts_none_in_a_posted_stage_before_run_passed(lg_env: str, tmp_path: Path) -> None:
    """A passing run calls post(None) inside `stage posted`, before `run passed`.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """
    post, calls = _recording_post(tmp_path)

    a_job(tmp_path).run(lg_env, [], holding=hold, post=post)

    assert len(calls) == 1
    assert calls[0][0] is None
    assert calls[0][1][-1] == "stage posted started"
    assert calls[0][2].parent == tmp_path / "records", "post is given the run's own folder"
    assert (calls[0][2] / "bench.log").is_file(), "the folder is the one holding the log"
    assert marker_lines(tmp_path)[-4:] == [
        "stage target_suite passed",
        "stage posted started",
        "stage posted passed",
        "run passed",
    ]


def test_a_target_suite_failure_posts_the_failure_then_reraises_after_run_failed(lg_env: str, tmp_path: Path) -> None:
    """A target-suite failure is posted inside `stage posted`, then `run failed`, then raised.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """
    write_suite(tmp_path, "target_suite", passing=False)
    post, calls = _recording_post(tmp_path)

    with pytest.raises(bench_test.CandidateFailure, match="target_suite failed") as raised:
        a_job(tmp_path).run(lg_env, [], holding=hold, post=post)

    assert len(calls) == 1
    assert calls[0][0] is raised.value
    assert calls[0][1][-1] == "stage posted started"
    lines = marker_lines(tmp_path)
    assert lines[-3] == "stage posted started"
    assert lines[-2] == "stage posted passed"
    assert lines[-1] == "run failed"


def test_stage_names_are_fixed_regardless_of_the_configured_suite_paths(lg_env: str, tmp_path: Path) -> None:
    """Stage names in bench.log are the fixed host_suite/target_suite, not the configured paths.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """
    write_bench_toml(tmp_path, host_suite="suites/host", target_suite="suites/target")
    write_suite(tmp_path, "suites/host", passing=True)
    write_suite(tmp_path, "suites/target", passing=True)
    bench = a_job(tmp_path)

    bench.run(lg_env, [], holding=hold)

    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    marker_lines = [line for line in log_text.splitlines() if line.startswith("bench: ") and " stage " in line]
    assert any(line.endswith("stage host_suite started") for line in marker_lines)
    assert any(line.endswith("stage target_suite started") for line in marker_lines)
    assert not any("suites/host" in line or "suites/target" in line for line in marker_lines)


def test_a_keyboardinterrupt_during_a_hook_is_an_error_and_reraises(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A KeyboardInterrupt during a hook is an error, reraised.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    real_step = bench_test._run_step

    def fake_step(command: str | list[str], **kwargs: Any) -> int:
        """Raise `KeyboardInterrupt` for the `true` hook; run every other step as it is.

        Args:
            command: The shell string or argv.
            **kwargs: The keyword arguments of `_run_step`.

        Returns:
            The step's exit status.

        Raises:
            KeyboardInterrupt: `command` is `true`.
        """
        if command == "true":
            raise KeyboardInterrupt
        return real_step(command, **kwargs)

    monkeypatch.setattr(bench_test, "_run_step", fake_step)
    bench = a_job(tmp_path)

    with pytest.raises(KeyboardInterrupt):
        bench.run("env.yaml", [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage precondition error reason=KeyboardInterrupt") for line in lines)
    assert lines[-1].endswith("run error")


def test_suite_records_land_in_the_run_folder_and_nowhere_else(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Both suites' report.jsonl and run.json land in the run folder, with no sibling folders.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=60))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=True)
    lg_env = write_lg_env(tmp_path)

    a_job(tmp_path).run(lg_env, [], holding=hold)

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent
    for stage in ("host_suite", "target_suite"):
        assert (run_dir / stage / "report.jsonl").is_file()
        assert (run_dir / stage / "run.json").is_file()
    assert [p.name for p in (tmp_path / "records").iterdir()] == [run_dir.name]
    assert sorted(p.name for p in run_dir.iterdir()) == ["bench.log", "host_suite", "target_suite"]


_MARKER = r"bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 "


def test_a_suite_writes_queued_setup_and_started_markers_around_its_live_output(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A suite's tests are queued, its bench_candidate fixture set up once, and output follows.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=60))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    target = tmp_path / "target_suite"
    target.mkdir()
    (target / "conftest.py").write_text(
        "import pytest\n"
        "@pytest.fixture(scope='session')\n"
        "def installs_candidate(bench_candidate):\n"
        "    return bench_candidate\n"
        "@pytest.fixture(scope='session')\n"
        "def plain_fixture():\n"
        "    return 1\n"
    )
    (target / "test_marked.py").write_text(
        "def test_prints(installs_candidate, plain_fixture):\n"
        "    print('distinctive-output-line')\n"
        "def test_second():\n"
        "    pass\n"
    )
    lg_env = write_lg_env(tmp_path)

    a_job(tmp_path).run(lg_env, [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    begin = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite started"))
    end = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite passed"))
    section = lines[begin:end]
    marks = [re.sub(rf"^{_MARKER}", "", line) for line in section if re.match(rf"^{_MARKER}", line)]
    queued = [m for m in marks if m.startswith("test queued ")]
    assert [q.rsplit("::", 1)[1] for q in queued] == ["test_prints", "test_second"]
    assert all(q.split(" ", 2)[2].endswith("test_marked.py::" + q.rsplit("::", 1)[1]) for q in queued)
    setups = [m for m in marks if m.startswith("setup ")]
    assert setups == ["setup installs_candidate started"]
    started = [m for m in marks if m.startswith("test started ")]
    prints_id = queued[0].split(" ", 2)[2]
    assert started[0] == f"test started {prints_id}"
    started_at = next(i for i, line in enumerate(section) if line.endswith(f"test started {prints_id}"))
    assert section.index("distinctive-output-line") > started_at
    first_queued = next(i for i, line in enumerate(section) if " test queued " in line)
    setup_at = next(i for i, line in enumerate(section) if " setup " in line)
    assert first_queued < setup_at < started_at


def test_a_post_that_raises_ends_the_log_with_posted_error_then_run_error_and_propagates(
    lg_env: str, tmp_path: Path
) -> None:
    """A raising `post` logs `stage posted error`, then `run error` last, and propagates.

    Args:
        lg_env: A checkout whose hooks and suites pass; its labgrid env file.
        tmp_path: The test's own temporary directory.
    """

    def post(outcome: bench_test.CandidateFailure | None, run_dir: Path) -> NoReturn:
        """Fail as an unreachable GitHub does.

        Args:
            outcome: The failure posted, or None.
            run_dir: The run's own folder.

        Raises:
            OSError: Always.
        """
        raise OSError("github unreachable")

    with pytest.raises(OSError, match="github unreachable"):
        a_job(tmp_path).run(lg_env, [], holding=hold, post=post)

    lines = marker_lines(tmp_path)
    assert lines[-3] == "stage posted started"
    assert lines[-2].startswith("stage posted error")
    assert lines[-1] == "run error"


def test_a_bench_failure_is_never_posted_and_ends_the_log_with_run_error(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """A failing precondition never calls post, writes no `stage posted`, and ends `run error`.

    Args:
        monkeypatch: Patches the environment and attributes for this test only.
        tmp_path: The test's own temporary directory.
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, precondition="exit 9")
    post, calls = _recording_post(tmp_path)

    with pytest.raises(bench_test.BenchFailure, match="precondition exited 9"):
        a_job(tmp_path).run("env.yaml", [], holding=hold, post=post)

    assert calls == []
    lines = marker_lines(tmp_path)
    assert not any(line.startswith("stage posted") for line in lines)
    assert lines[-1] == "run error"


class TestGit:
    """The git helpers `bench test`, the view and the job share: resolve, preview, fetch."""

    @pytest.fixture(autouse=True)
    def _repo(self, tmp_path: Path) -> None:
        """Make a repository with one commit in `tmp_path`.

        Args:
            tmp_path: The test's own temporary directory.
        """
        self.repo = tmp_path / "repo"
        self.repo.mkdir()
        repo_with_one_commit(self.repo)
        self.tmp_path = tmp_path

    def git_out(self, *args: str) -> str:
        """The output of a git command in the repo.

        Args:
            *args: The arguments of `git`.

        Returns:
            Its stdout, stripped.
        """
        return subprocess.run(
            ["git", *args], cwd=self.repo, stdout=subprocess.PIPE, text=True, check=True
        ).stdout.strip()

    def stub_fetch(
        self,
        monkeypatch: pytest.MonkeyPatch,
        calls: list[list[str]] | None = None,
        kwargs_seen: list[dict[str, Any]] | None = None,
        timeouts: list[float | None] | None = None,
        hung: list[str] | None = None,
    ) -> list[tuple[int, int]]:
        """Fake `subprocess.Popen` for `git fetch`; any other command fails the test.

        Args:
            monkeypatch: Restores `subprocess.Popen` at teardown.
            calls: Each command is appended.
            kwargs_seen: Each Popen call's keyword arguments are appended.
            timeouts: The `timeout` of each `communicate` call is appended.
            hung: The start of a command that times out.

        Returns:
            The `(pgid, signal)` of each `os.killpg` call.
        """

        def answer(command: list[str]) -> tuple[str, str, int] | Literal[Sentinel.TIMES_OUT]:
            """Script the outcome of a command: `TIMES_OUT` for the hung one, success for `git fetch`.

            Args:
                command: The argv.

            Returns:
                The scripted outcome.

            Raises:
                AssertionError: The command is not one the test expects.
            """
            if hung is not None and command[: len(hung)] == hung:
                return TIMES_OUT
            if command[:2] == ["git", "fetch"]:
                return "", "", 0
            raise AssertionError(f"unexpected command: {command}")

        return stub_popen(monkeypatch, answer, calls, kwargs_seen, timeouts)

    def test_resolve_takes_an_annotated_tag_to_the_commit_it_points_at(self) -> None:
        """`resolve` of an annotated tag is the commit it points at, not the tag object."""
        commit = self.git_out("rev-parse", "HEAD")
        self.git_out("tag", "-a", "-m", "release", "v1")
        assert self.git_out("rev-parse", "v1") != commit, "the tag is an object of its own"

        resolved = bench_test.resolve(self.repo, "v1")

        assert resolved == commit, f"v1 resolves to the commit {commit}, not {resolved}"

    def test_a_failed_fetch_raises_bench_failure_with_the_first_stderr_line(
        self, monkeypatch: pytest.MonkeyPatch
    ) -> None:
        """A fetch from a source that is no repository raises `BenchFailure` with git's first stderr line.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        monkeypatch.setenv("LC_ALL", "C")
        sha = self.git_out("rev-parse", "HEAD")

        with pytest.raises(bench_test.BenchFailure) as failure:
            bench_test.fetch_from(self.repo, str(self.tmp_path / "no-such-remote.git"), sha)

        message = str(failure.value)
        assert message.startswith("git fetch: "), f"it names the command: {message!r}"
        assert "does not appear to be a git repository" in message, f"git's reason: {message!r}"
        assert "\n" not in message, f"only the first line: {message!r}"

    def test_a_timed_out_fetch_raises_bench_failure(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """A fetch that times out raises `BenchFailure` naming the command.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        self.stub_fetch(monkeypatch, hung=["git", "fetch"])

        with pytest.raises(bench_test.BenchFailure) as failure:
            bench_test.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert str(failure.value).startswith("git fetch: "), f"it names the command: {failure}"

    def test_a_failed_network_call_with_no_stderr_names_its_exit_status(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """A fetch that fails with no stderr text raises `BenchFailure` naming the exit status.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        stub_popen(monkeypatch, lambda command: ("", "\n", 7))

        with pytest.raises(bench_test.BenchFailure) as failure:
            bench_test.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert str(failure.value) == "git fetch: exit status 7", f"the exit status: {failure}"

    def test_a_timed_out_network_call_kills_git_and_every_process_it_started(
        self, monkeypatch: pytest.MonkeyPatch
    ) -> None:
        """A fetch that times out kills git's whole process group, its grandchild included.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        bin_dir, pid_file = self.tmp_path / "bin", self.tmp_path / "grandchild.pid"
        bin_dir.mkdir()
        fake_git = bin_dir / "git"
        fake_git.write_text(f"#!/bin/sh\nsleep 120 >/dev/null 2>&1 &\necho $! > {pid_file}\nwait\n")
        fake_git.chmod(0o755)
        monkeypatch.setenv("PATH", f"{bin_dir}:{os.environ['PATH']}")
        monkeypatch.setattr(bench_test, "_NETWORK_TIMEOUT", 2)
        try:
            with pytest.raises(bench_test.BenchFailure, match="timed out"):
                bench_test.fetch_from(self.repo, str(self.tmp_path), "0" * 40)
            grandchild = int(pid_file.read_text())

            for attempt in Retrying(stop=stop_after_delay(10), wait=wait_fixed(0.02), reraise=True):
                with attempt:
                    assert not _alive(grandchild), f"git's child {grandchild} is killed too"
        finally:
            if pid_file.exists():
                with contextlib.suppress(ProcessLookupError):
                    os.kill(int(pid_file.read_text()), signal.SIGKILL)

    def test_the_fetch_is_bounded_detached_never_prompting_and_captures_stderr(
        self, monkeypatch: pytest.MonkeyPatch
    ) -> None:
        """The fetch asks for objects only, is bounded at 30 s, is detached, never prompts and captures its output.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        calls, kwargs_seen, timeouts = [], [], []
        self.stub_fetch(monkeypatch, calls=calls, kwargs_seen=kwargs_seen, timeouts=timeouts)
        source, sha = self.tmp_path / "src", "0" * 40

        bench_test.fetch_from(self.repo, str(source), sha)

        assert calls == [["git", "fetch", "--no-write-fetch-head", "--no-auto-maintenance", str(source), sha]], (
            f"objects only, from the directory: {calls}"
        )
        assert timeouts == [30], f"bounded at 30 s: {timeouts}"
        for kwargs in kwargs_seen:
            assert kwargs["start_new_session"] is True, "detached from the terminal"
            assert kwargs["env"]["GIT_TERMINAL_PROMPT"] == "0", "never prompting"
            assert kwargs["stdout"] == kwargs["stderr"] == subprocess.PIPE, "output captured"

    def test_every_git_call_is_detached_and_never_prompts(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """`resolve`, `preview` and `fetch_from` each run git detached, never prompting, with output captured.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        seen = _real_run_spy(monkeypatch)
        network = []

        bench_test.resolve(self.repo, "HEAD")
        bench_test.preview(self.repo, "HEAD")
        self.stub_fetch(monkeypatch, kwargs_seen=network)
        bench_test.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert len(seen) >= 3, f"resolve and preview ran git: {seen}"
        for _, kwargs in [*seen, *((None, kwargs) for kwargs in network)]:
            assert kwargs["start_new_session"] is True, "detached from the terminal"
            assert kwargs["env"]["GIT_TERMINAL_PROMPT"] == "0", "never prompting"
            assert kwargs["stdout"] == kwargs["stderr"] == subprocess.PIPE, "output captured"

    def test_preview_of_a_clean_checkout_returns_sha_subject_and_clean(self) -> None:
        """`preview` of a clean checkout is the commit's sha and subject and `clean` true."""
        preview = bench_test.preview(self.repo, "HEAD")

        expected = {"sha": self.git_out("rev-parse", "HEAD"), "subject": "first", "clean": True}
        assert preview == expected, f"the commit, its subject, a clean tree: {preview}"

    def test_preview_reports_the_subject_of_the_commit_the_ref_names_not_of_head(self) -> None:
        """`preview` reports the commit the ref names, not HEAD."""
        first = self.git_out("rev-parse", "HEAD")
        (self.repo / "tracked.txt").write_text("two\n")
        self.git_out("commit", "-q", "-am", "second")

        preview = bench_test.preview(self.repo, first)

        assert (preview["sha"], preview["subject"]) == (first, "first"), f"{preview}"

    def test_preview_resolves_an_annotated_tag_to_the_commit(self) -> None:
        """`preview` of an annotated tag shows the commit it points at."""
        commit = self.git_out("rev-parse", "HEAD")
        self.git_out("tag", "-a", "-m", "release", "v1")

        preview = bench_test.preview(self.repo, "v1")

        assert preview["sha"] == commit, f"v1 previews its commit {commit}: {preview}"

    @pytest.mark.parametrize(
        ("change", "clean"),
        [("modified", False), ("staged", False), ("untracked", True)],
    )
    def test_preview_is_clean_unless_a_tracked_file_changed(self, change: str, clean: bool) -> None:
        """A modified or staged tracked file makes the preview unclean; an untracked file does not.

        Args:
            change: What happens to the working tree.
            clean: Whether the preview says clean.
        """
        if change == "untracked":
            (self.repo / "untracked.txt").write_text("x\n")
        else:
            (self.repo / "tracked.txt").write_text("changed\n")
        if change == "staged":
            self.git_out("add", "tracked.txt")

        preview = bench_test.preview(self.repo, "HEAD")

        assert preview["clean"] is clean, f"a {change} file leaves clean {preview['clean']}"

    def test_preview_of_an_unresolvable_ref_raises_called_process_error(self) -> None:
        """`preview` of a ref that names no commit raises `CalledProcessError`."""
        with pytest.raises(subprocess.CalledProcessError):
            bench_test.preview(self.repo, "no-such-ref")

    def test_preview_checks_status_without_taking_git_locks(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """`preview` runs `git status` with `--no-optional-locks` and `--porcelain`.

        Args:
            monkeypatch: Patches the environment and attributes for this test only.
        """
        seen = _real_run_spy(monkeypatch)

        bench_test.preview(self.repo, "HEAD")

        status = next(command for command, _ in seen if "status" in command)
        assert status[:3] == ["git", "--no-optional-locks", "status"], f"no locks: {status}"
        assert "--porcelain" in status, f"machine-readable: {status}"


class TestTheTreeFunctions:
    """`make_worktree` and `checkout_commit`: the one path a job and `bench exec` share.

    `make_worktree` makes a place's tree as a detached worktree of the project's clone when it is
    missing; `checkout_commit` refuses a tree whose tracked files changed, then checks the commit
    out there. Both send git's output to the file they are given.
    """

    @pytest.fixture(autouse=True)
    def _clone(self, tmp_path: Path) -> Iterator[None]:
        """Make an origin with two commits and a clone of it with no checkout, and an output file.

        Args:
            tmp_path: The test's own temporary directory.

        Yields:
            None: While the files exist.
        """
        origin = tmp_path / "origin"
        origin.mkdir()
        repo_with_one_commit(origin)
        self.first = head_sha(origin)
        (origin / "tracked.txt").write_text("two\n")
        git(origin, "commit", "-q", "-am", "second")
        self.second = head_sha(origin)
        self.clone = tmp_path / "clone"
        git(tmp_path, "clone", "-q", "--no-checkout", str(origin), str(self.clone))
        self.tree = tmp_path / "builder"
        with tempfile.TemporaryFile() as output:
            self.output = output
            yield

    def add_tree_at_first(self) -> None:
        """Make the tree as a detached worktree of the clone at the first commit, as git does."""
        git(self.clone, "worktree", "add", "-q", "--detach", str(self.tree), self.first)

    def is_detached(self) -> bool:
        """Whether the tree's HEAD names a commit, not a branch.

        Returns:
            True if it names a commit.
        """
        branch = subprocess.run(["git", "symbolic-ref", "-q", "HEAD"], cwd=self.tree, capture_output=True)
        return branch.returncode != 0

    def git_output(self) -> bytes:
        """Everything written to the output file so far.

        Returns:
            The bytes.
        """
        self.output.seek(0)
        return self.output.read()

    def test_a_missing_tree_is_made_as_a_detached_worktree_of_the_clone(self) -> None:
        """`make_worktree` of a missing tree adds it to the clone, detached."""
        assert not self.tree.exists(), "the tree is missing"

        bench_test.make_worktree(self.clone, self.tree, self.output)

        trees = worktrees(self.clone)
        assert self.tree.resolve() in trees, f"{self.tree} is a worktree of the clone: {trees}"
        assert self.is_detached(), "the tree is detached, on no branch"

    def test_making_a_tree_sends_gits_output_to_the_file_and_none_to_the_terminal(
        self, capfd: pytest.CaptureFixture[str]
    ) -> None:
        """`make_worktree` writes git's output to the file it is given and nothing to the terminal.

        Args:
            capfd: Captures what the test writes to the file descriptors.
        """
        bench_test.make_worktree(self.clone, self.tree, self.output)

        terminal = capfd.readouterr()
        assert self.git_output(), "git's output lands in the file it is given"
        assert terminal.out == "", f"nothing on stdout: {terminal.out!r}"
        assert terminal.err == "", f"nothing on stderr: {terminal.err!r}"

    def test_a_present_tree_is_left_as_it_is(self) -> None:
        """`make_worktree` of a tree that exists adds nothing and keeps its files and commit."""
        self.add_tree_at_first()
        (self.tree / "left.txt").write_text("a file the tree already had\n")
        before = worktrees(self.clone)

        bench_test.make_worktree(self.clone, self.tree, self.output)

        assert worktrees(self.clone) == before, f"no tree is added: {worktrees(self.clone)}"
        assert (self.tree / "left.txt").exists(), "the tree keeps what it held"
        assert head_sha(self.tree) == self.first, "the tree stays at its commit"

    def test_the_commit_is_checked_out_in_the_tree(self) -> None:
        """`checkout_commit` puts the tree at the commit."""
        self.add_tree_at_first()

        bench_test.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.second, f"the tree is at {self.second}, not {head}"

    def test_checking_out_sends_gits_output_to_the_file_and_none_to_the_terminal(
        self, capfd: pytest.CaptureFixture[str]
    ) -> None:
        """`checkout_commit` writes git's output to the file it is given and nothing to the terminal.

        Args:
            capfd: Captures what the test writes to the file descriptors.
        """
        self.add_tree_at_first()

        bench_test.checkout_commit(self.tree, self.second, self.output)

        terminal = capfd.readouterr()
        assert self.git_output(), "git's output lands in the file it is given"
        assert terminal.out == "", f"nothing on stdout: {terminal.out!r}"
        assert terminal.err == "", f"nothing on stderr: {terminal.err!r}"

    @pytest.mark.parametrize("change", ["modified", "staged"])
    def test_a_tree_with_a_changed_tracked_file_is_refused_and_left_at_its_commit(self, change: str) -> None:
        """A tree with a modified or staged tracked file is refused with `RuntimeError` and stays at its commit.

        Args:
            change: How the tracked file changed.
        """
        self.add_tree_at_first()
        (self.tree / "tracked.txt").write_text("changed\n")
        if change == "staged":
            git(self.tree, "add", "tracked.txt")

        with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
            bench_test.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.first, f"a {change} tree is not checked out: it is at {head}"

    def test_an_untracked_file_does_not_refuse_the_checkout(self) -> None:
        """An untracked file in the tree does not stop the checkout."""
        self.add_tree_at_first()
        (self.tree / "untracked.txt").write_text("a file git does not track\n")

        bench_test.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.second, f"the tree is at {self.second}, not {head}"


def _alive(pid: int) -> bool:
    """Whether `pid` is a running process; a zombie awaiting its reaper is not.

    Args:
        pid: The process id.

    Returns:
        True if it is.
    """
    try:
        with open(f"/proc/{pid}/stat") as stat:
            return stat.read().rsplit(")", 1)[1].split()[0] != "Z"
    except (FileNotFoundError, ProcessLookupError):
        return False


def _real_run_spy(monkeypatch: pytest.MonkeyPatch) -> list[tuple[list[str], dict[str, Any]]]:
    """Wrap `subprocess.Popen` so it records `(command, kwargs)` and still runs for real.

    Args:
        monkeypatch: Restores `subprocess.Popen` at teardown.

    Returns:
        Every call, in order.
    """
    real_popen = subprocess.Popen
    seen = []

    def spy(command: list[str], **kwargs: Any) -> subprocess.Popen[Any]:
        """Record the call and start the real process.

        Args:
            command: The argv.
            **kwargs: The keyword arguments of `Popen`.

        Returns:
            The process.
        """
        seen.append((command, kwargs))
        return real_popen(command, **kwargs)

    monkeypatch.setattr(subprocess, "Popen", spy)
    return seen
