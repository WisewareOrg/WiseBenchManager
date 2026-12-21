"""`Candidate.run`: one test per failure class, the happy-path order, the builder phase, the real
suite; `_run_step` stopping an overrun step; the git helpers `resolve`, `preview` and `fetch_from`,
with and without a source directory; the tree functions `make_worktree` and `checkout_commit`; and
`keep_bundles`."""

import contextlib
import functools
import os
import re
import shlex
import shutil
import signal
import subprocess
import sys
import sysconfig
import tempfile
from dataclasses import dataclass
from pathlib import Path

import pytest
from helpers import (
    MACHINE,
    a_job,
    git,
    has_commit,
    head_sha,
    hold,
    repo_with_one_commit,
    source_repo,
    worktrees,
    write_bench_toml,
    write_lg_env,
    write_suite,
)
from tenacity import Retrying, stop_after_delay, wait_fixed

from wisebench.lab import candidate
from wisebench.lab.labgrid_adapter import Cancelled


def marker_lines(tmp_path):
    """Return the run's `bench:` lines from bench.log, timestamp stripped."""
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    return [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]


TIMES_OUT = object()


class FakePopen:
    """A `subprocess.Popen` stand-in for `candidate._git`: scripted output, a pid no process has.

    `communicate(timeout=...)` returns the scripted `(stdout, stderr)`, or, for `TIMES_OUT`,
    raises `TimeoutExpired` once and then returns empty output, as a reaped child does.
    """

    _pids = iter(range(4_300_000, 5_000_000))

    def __init__(self, command, outcome, timeouts=None):
        """Script `outcome`, a `(stdout, stderr, returncode)` tuple or `TIMES_OUT`."""
        self.args = self.command = command
        self.outcome, self.timeouts = outcome, timeouts
        self.pid = next(self._pids)
        self.returncode = None
        self.expired = False

    def communicate(self, input=None, timeout=None):
        """The scripted output; the timeout asked for is recorded."""
        if self.timeouts is not None:
            self.timeouts.append(timeout)
        if self.outcome is TIMES_OUT:
            if not self.expired:
                self.expired = True
                raise subprocess.TimeoutExpired(self.command, timeout)
            self.returncode = -9
            return "", ""
        stdout, stderr, self.returncode = self.outcome
        return stdout, stderr

    def wait(self, timeout=None):
        """The return code."""
        return self.returncode

    def poll(self):
        """The return code, None until the output was read."""
        return self.returncode

    def kill(self):
        """Nothing to kill."""

    def __enter__(self):
        """Context-manager use, as `subprocess.run` makes of Popen."""
        return self

    def __exit__(self, *exc):
        """Nothing to release."""


def stub_popen(monkeypatch, answer, calls=None, kwargs_seen=None, timeouts=None):
    """Replace `subprocess.Popen` with `FakePopen`s scripted by `answer`.

    `os.killpg` is replaced by a recorder too, so no test can signal a real process group.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores both at teardown.
        answer (callable): Called with the command; returns `(stdout, stderr, returncode)` or
            `TIMES_OUT`, or fails the test for a command it does not expect.
        calls (list | None): Each command is appended.
        kwargs_seen (list | None): Each Popen call's keyword arguments are appended.
        timeouts (list | None): The `timeout` of each `communicate` call is appended.

    Returns:
        list: The `(pgid, signal)` of each `os.killpg` call.
    """
    killed = []

    def popen(command, **kwargs):
        if calls is not None:
            calls.append(command)
        if kwargs_seen is not None:
            kwargs_seen.append(kwargs)
        return FakePopen(command, answer(command), timeouts)

    monkeypatch.setattr(subprocess, "Popen", popen)
    monkeypatch.setattr(os, "killpg", lambda pgid, sig: killed.append((pgid, sig)))
    return killed


def test_a_dirty_tree_raises_runtime_error(monkeypatch, tmp_path):
    """A dirty tree raises RuntimeError."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    (tmp_path / "tracked.txt").write_text("changed\n")
    bench = a_job(tmp_path)
    with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
        bench.run("env.yaml", [], holding=hold)


def test_a_failing_precondition_hook_is_a_bench_failure(monkeypatch, tmp_path):
    """A failing precondition hook is a bench failure, and bench.log's last line is the error."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, precondition="exit 9")
    bench = a_job(tmp_path)
    with pytest.raises(candidate.BenchFailure, match="precondition exited 9"):
        bench.run("env.yaml", [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert lines[-1].endswith("run error")


def test_a_failing_build_hook_is_a_candidate_failure(monkeypatch, tmp_path):
    """A failing build hook is a candidate failure, marked failed in bench.log."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, build="exit 3")
    bench = a_job(tmp_path)
    with pytest.raises(candidate.CandidateFailure, match="build exited 3"):
        bench.run("env.yaml", [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage build failed reason=build exited 3") for line in lines)
    assert re.fullmatch(r"bench: \S+ run failed", lines[-1])


def test_a_failing_host_suite_is_a_candidate_failure(monkeypatch, tmp_path):
    """A failing host_suite is a candidate failure."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=False)
    bench = a_job(tmp_path)
    with pytest.raises(candidate.CandidateFailure, match="host_suite failed"):
        bench.run("env.yaml", [], holding=hold)


def test_a_failing_target_suite_is_a_candidate_failure(monkeypatch, tmp_path):
    """A failing target_suite is a candidate failure."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=False)
    lg_env = write_lg_env(tmp_path)
    bench = a_job(tmp_path)
    with pytest.raises(candidate.CandidateFailure, match="target_suite failed"):
        bench.run(lg_env, [], holding=hold)


@pytest.fixture
def lg_env(monkeypatch, tmp_path):
    """A layer checkout in `tmp_path` whose hooks and both suites pass, run with real subprocesses.

    The working directory is the checkout. A test overrides what it needs by writing the
    `bench.toml` or a suite again.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores the working directory and `subprocess.run`.
        tmp_path (pathlib.Path): The test's own temporary directory.

    Returns:
        str: The path of the labgrid env file (`LG_ENV`).
    """
    monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=True)
    return write_lg_env(tmp_path)


def _stub_subprocess(monkeypatch):
    """Stub `candidate.subprocess.run` and `candidate._run_step`, recording every call's command
    and environment in the order made.

    Args:
        monkeypatch (pytest.MonkeyPatch): pytest's own monkeypatch fixture.

    Returns:
        list[tuple]: One `(command, env)` pair per call, in order -- `command` is the shell
        string for a hook or the arg list for git/pytest; `env` is the `env=` kwarg passed
        (`None` if omitted).
    """
    calls = []

    def fake_run(command, **kwargs):
        recorded = command if isinstance(command, str) else list(command)
        calls.append((recorded, kwargs.get("env")))
        if isinstance(command, list) and command[:2] == ["git", "rev-parse"]:
            return subprocess.CompletedProcess(command, 0, stdout="deadbeef\n")
        if isinstance(command, list) and command[:2] == ["git", "status"]:
            return subprocess.CompletedProcess(command, 0, stdout="")
        return subprocess.CompletedProcess(command, 0)

    def fake_step(command, **kwargs):
        calls.append((command if isinstance(command, str) else list(command), kwargs.get("env")))
        return 0

    monkeypatch.setattr(candidate.subprocess, "run", fake_run)
    monkeypatch.setattr(candidate, "_run_step", fake_step)
    return calls


def _is_git(call):
    """Whether a recorded call is a git command."""
    return isinstance(call[0], list) and call[0][:1] == ["git"]


def _is_sync(call):
    """Whether a recorded call is the candidate environment's `uv sync`."""
    return isinstance(call[0], list) and call[0][:4] == ["mise", "exec", "--", "uv"]


def _is_probe(call):
    """Whether a recorded call is the start probe: the candidate's `pytest --help`."""
    command = call[0]
    return (
        isinstance(command, list)
        and command[:3] == ["mise", "exec", "--"]
        and (command[-1] == "--help")
    )


def _steps(calls):
    """The recorded hook and suite calls, without the git ones and the environment's."""
    return [
        call for call in calls if not _is_git(call) and not _is_sync(call) and not _is_probe(call)
    ]


def _suite_command(tree, suite):
    """The first words of a suite's command: pytest in the tree's own environment, under mise."""
    return ["mise", "exec", "--", str(tree / ".venv" / "bin" / "python"), "-m", "pytest", suite]


def test_the_happy_path_calls_everything_in_order(monkeypatch, tmp_path):
    """A normal run calls the hooks, both suites and --bench-candidate, in order."""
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


def test_a_phase_never_fetches(monkeypatch, tmp_path):
    """No phase runs `git fetch`: the fetch is the queue's."""
    monkeypatch.chdir(tmp_path)
    _stub_subprocess(monkeypatch)
    network = []
    stub_popen(monkeypatch, lambda command: ("", "", 0), calls=network)
    write_bench_toml(tmp_path)

    a_job(tmp_path, sha="deadbeef").run("env.yaml", [], holding=hold)

    fetches = [command for command in network if command[:2] == ["git", "fetch"]]
    assert fetches == [], f"no phase runs git fetch: {fetches}"


def test_each_suite_gets_its_own_record_dir_inside_the_run_folder(monkeypatch, tmp_path):
    """Each suite's BENCH_RECORD_DIR is its stage's folder inside the run folder, and no hook's."""
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)

    a_job(tmp_path, sha="deadbeef", runs_environment_method=True).run("env.yaml", [], holding=hold)

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent.resolve()
    precondition, _build, _bundle, host, _board_precondition, target = _steps(calls)
    assert precondition[1].get("BENCH_RECORD_DIR") is None
    assert host[1]["BENCH_RECORD_DIR"] == str(run_dir / "host_suite")
    assert target[1]["BENCH_RECORD_DIR"] == str(run_dir / "target_suite")


def test_skip_build_skips_build_bundle_and_the_host_suite(monkeypatch, tmp_path):
    """skip_build skips build, bundle and the host suite, and passes no --bench-candidate."""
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


def test_a_real_pytest_subprocess_clears_addopts(tmp_path, monkeypatch):
    """_run_suite clears the checkout's ini-file addopts."""
    monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    ini = '[tool.pytest.ini_options]\naddopts = "--no-such-option"\n'
    (tmp_path / "pyproject.toml").write_text(ini)
    write_suite(tmp_path, "suite", passing=True)
    bench = a_job(tmp_path, sha="deadbeef")
    with open(tmp_path / "bench.log", "ab+") as log:
        bench._run_suite(
            "suite_stage", tmp_path / "run", "suite", {**os.environ}, [], log, python=sys.executable
        )


def test_run_suite_raises_bench_failure_when_pytest_itself_faults(tmp_path, monkeypatch):
    """pytest exiting nonzero for a usage error is BenchFailure, not CandidateFailure."""
    monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    write_suite(tmp_path, "suite", passing=True)
    bench = a_job(tmp_path, sha="deadbeef")
    with (
        open(tmp_path / "bench.log", "w") as log,
        pytest.raises(candidate.BenchFailure, match="pytest exited"),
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


def test_a_fixture_setup_error_is_a_bench_failure_not_a_candidate_failure(tmp_path, monkeypatch):
    """A fixture raising during setup is a bench failure, not a candidate failure."""
    monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=30))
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
        open(tmp_path / "bench.log", "w") as log,
        pytest.raises(candidate.BenchFailure, match="pytest exited"),
    ):
        bench._run_suite(
            "suite_stage", tmp_path / "run", "suite", {**os.environ}, [], log, python=sys.executable
        )


_SYNC = ["mise", "exec", "--", "uv", "sync", "--locked"]


def _probe(tree):
    """The start probe's command for `tree`: its own pytest's `--help`, with the plugins loaded."""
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


def _locked_project(path, version):
    """Commit a dependency-free project at `path`, locked offline, then `version` edited.

    Returns:
        str: The commit with the edit, whose lock is stale.
    """
    repo_with_one_commit(path)
    pyproject = path / "pyproject.toml"
    template = '[project]\nname = "mock"\nversion = "{}"\nrequires-python = ">=3.10"\n'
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


def _venv_with_plugin(tree, plugin_dir, *, importable):
    """Make `tree/.venv` see this interpreter's packages, plus a `pytest11` plugin.

    The plugin is the scratch entry point `brokenp`; its module imports, or raises `ImportError`.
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
    (plugin_dir / "brokenp.py").write_text(
        "" if importable else 'raise ImportError("the plugin would not import")\n'
    )
    site_packages = next((tree / ".venv").glob("lib/python*/site-packages"))
    host = sysconfig.get_paths()["purelib"]
    (site_packages / "scratch.pth").write_text(
        f'import site; site.addsitedir("{host}")\n{plugin_dir}\n'
    )


class TestCandidateEnvironment:
    """The candidate's environment: synced and probed under `mise exec` before any precondition."""

    @pytest.fixture(autouse=True)
    def setup(self, monkeypatch, tmp_path):
        """Work in `tmp_path`, which is the checkout the jobs run in."""
        self.monkeypatch = monkeypatch
        self.tmp_path = tmp_path
        monkeypatch.chdir(tmp_path)

    def run_stubbed_job(self):
        """Run a job whose subprocesses are recorded, not run; two phases, both hooks passing.

        Returns:
            list: The calls, each `(command, env)`, in the order made.
        """
        calls = _stub_subprocess(self.monkeypatch)
        write_bench_toml(self.tmp_path)
        a_job(self.tmp_path, sha="deadbeef", runs_environment_method=True).run(
            "env.yaml", [], holding=hold
        )
        return calls

    def log_lines(self):
        """The lines of the run's `bench.log`."""
        return next((self.tmp_path / "records").rglob("bench.log")).read_text().splitlines()

    def run_posting(self, job, lg_env):
        """Run `job`, collecting what it posts.

        Returns:
            tuple[candidate.CandidateFailure | None, list]: The failure `run` raised, or None; and
                what `post` was called with.
        """
        posted = []
        failure = None
        try:
            job.run(lg_env, [], holding=hold, post=lambda failure, run_dir: posted.append(failure))
        except candidate.CandidateFailure as raised:
            failure = raised
        return failure, posted

    def test_each_phase_syncs_then_probes_before_its_precondition(self):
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
            assert checkout < sync, (
                f"phase {phase}: the sync ran at {sync}, before checkout {checkout}"
            )
            assert sync < probe, f"phase {phase}: the probe ran at {probe}, before the sync {sync}"
            assert probe < hook_at, (
                f"phase {phase}: the precondition ran at {hook_at}, before the probe {probe}"
            )

    def test_the_probe_and_the_suites_run_without_the_host_pythonpath(self):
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

    def test_a_lock_the_project_has_moved_past_fails_the_checkout_and_is_posted(self):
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
        assert any(" stage checkout failed" in line for line in lines), (
            "checkout was not logged failed"
        )
        assert not any("stage precondition started" in line for line in lines), (
            "the precondition started after a failed checkout"
        )
        assert any("needs to be updated" in line for line in lines), (
            "the sync's own output is not in bench.log"
        )

    def test_a_plugin_that_will_not_import_fails_the_probe_and_is_posted(self, lg_env):
        """Real pytest exits 3 on a `pytest11` plugin that will not import: checkout fails."""
        self.monkeypatch.setattr(candidate.Candidate, "_sync", lambda *args, **kwargs: None)
        _venv_with_plugin(self.tmp_path, self.tmp_path / "plugin", importable=False)

        failure, posted = self.run_posting(
            a_job(self.tmp_path, runs_environment_method=True), lg_env
        )

        lines = self.log_lines()
        assert failure is not None, "a plugin that will not import did not fail the checkout"
        assert posted == [failure], f"the failure was not posted exactly once: {posted}"
        assert "pytest" in str(failure), f"the failure does not name pytest: {failure}"
        assert any(" stage checkout failed" in line for line in lines), (
            "checkout was not logged failed"
        )
        assert not any("stage precondition started" in line for line in lines), (
            "the precondition started after a failed checkout"
        )
        assert any("the plugin would not import" in line for line in lines), (
            "the probe's stderr is not in bench.log"
        )

    def test_the_probe_passes_when_the_plugin_imports(self, lg_env):
        """The same environment, its plugin importing, gets past checkout and runs both suites."""
        self.monkeypatch.setattr(candidate.Candidate, "_sync", lambda *args, **kwargs: None)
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

    def test_a_missing_mise_is_a_bench_fault_not_a_candidate_failure(self, lg_env):
        """With no `mise` on PATH the checkout errors as the bench's own fault, posted as itself."""
        only_git = self.tmp_path / "only-git"
        only_git.mkdir()
        (only_git / "git").symlink_to(shutil.which("git"))
        self.monkeypatch.setenv("PATH", str(only_git))
        posted = []

        with pytest.raises(OSError) as raised:
            a_job(self.tmp_path, runs_environment_method=True).run(
                lg_env, [], holding=hold, post=lambda failure, run_dir: posted.append(failure)
            )

        lines = self.log_lines()
        assert posted == [raised.value], f"the bench fault is posted as the fault itself: {posted}"
        assert any(" stage checkout error" in line for line in lines), (
            "checkout was not logged an error"
        )
        assert re.fullmatch(r"bench: \S+ run error", lines[-1]), f"the last line is {lines[-1]!r}"


def test_hook_output_and_every_marker_land_in_bench_log_in_order(lg_env, tmp_path, capsys):
    """Hook output and every marker land in bench.log, in order; nothing prints to a terminal."""
    write_bench_toml(tmp_path, precondition="echo precondition-output")
    bench = a_job(tmp_path)

    bench.run(lg_env, [], holding=hold)

    assert capsys.readouterr() == ("", "")
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    assert "precondition-output" in log_text
    first_bench_line = next(line for line in log_text.splitlines() if line.startswith("bench: "))
    assert re.match(r"^bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 ", first_bench_line)
    lines = [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]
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


def test_run_started_line_carries_the_pr_number_when_one_is_given(lg_env, tmp_path):
    """Candidate(pr=7, kind=run) writes `run started kind=run ref=<ref> pr=7`."""
    write_bench_toml(tmp_path, precondition="true")
    bench = a_job(tmp_path, kind="run", pr=7)

    bench.run(lg_env, [], holding=hold)

    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    lines = [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]
    assert lines[0] == f"run started kind=run ref=HEAD pr=7 name=hand-zero-{head_sha(tmp_path)[:7]}"


def test_a_pinned_sha_is_built_though_the_ref_now_names_another_commit(lg_env, tmp_path):
    """Candidate(sha=...) builds `sha`; the record still says `ref=<as typed>`."""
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


def test_begin_gets_the_log_after_run_started_and_before_the_first_hook(lg_env, tmp_path):
    """`begin` is called once with the open log, after `run started`, before any hook runs."""
    write_bench_toml(tmp_path, precondition="touch precondition-ran")
    seen = []

    def begin(log):
        record = Path(f"/proc/self/fd/{log.fileno()}").resolve()
        seen.append((record, marker_lines(tmp_path), (tmp_path / "precondition-ran").exists()))

    a_job(tmp_path).run(lg_env, [], holding=hold, begin=begin)

    ((record, lines, hooked),) = seen
    assert record == next((tmp_path / "records").rglob("bench.log")).resolve(), "the run's log"
    assert lines == [f"run started kind=test ref=HEAD name=hand-zero-{head_sha(tmp_path)[:7]}"], (
        f"only the run started line is written before it: {lines}"
    )
    assert hooked is False, "no hook has run yet"


def _recording_post(tmp_path):
    """Return `(post, calls)`; each call records its argument and the marker lines so far."""
    calls = []

    def post(outcome, run_dir):
        calls.append((outcome, marker_lines(tmp_path), run_dir))

    return post, calls


def test_a_passing_run_posts_none_in_a_posted_stage_before_run_passed(lg_env, tmp_path):
    """A passing run calls post(None) inside `stage posted`, before `run passed`."""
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


def test_a_target_suite_failure_posts_the_failure_then_reraises_after_run_failed(lg_env, tmp_path):
    """A target-suite failure is posted inside `stage posted`, then `run failed`, then raised."""
    write_suite(tmp_path, "target_suite", passing=False)
    post, calls = _recording_post(tmp_path)

    with pytest.raises(candidate.CandidateFailure, match="target_suite failed") as raised:
        a_job(tmp_path).run(lg_env, [], holding=hold, post=post)

    assert len(calls) == 1
    assert calls[0][0] is raised.value
    assert calls[0][1][-1] == "stage posted started"
    lines = marker_lines(tmp_path)
    assert lines[-3] == "stage posted started"
    assert lines[-2] == "stage posted passed"
    assert lines[-1] == "run failed"


def test_stage_names_are_fixed_regardless_of_the_configured_suite_paths(lg_env, tmp_path):
    """Stage names in bench.log are the fixed host_suite/target_suite, not the configured paths."""
    write_bench_toml(tmp_path, host_suite="suites/host", target_suite="suites/target")
    write_suite(tmp_path, "suites/host", passing=True)
    write_suite(tmp_path, "suites/target", passing=True)
    bench = a_job(tmp_path)

    bench.run(lg_env, [], holding=hold)

    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    marker_lines = [
        line for line in log_text.splitlines() if line.startswith("bench: ") and " stage " in line
    ]
    assert any(line.endswith("stage host_suite started") for line in marker_lines)
    assert any(line.endswith("stage target_suite started") for line in marker_lines)
    assert not any("suites/host" in line or "suites/target" in line for line in marker_lines)


def test_a_keyboardinterrupt_during_a_hook_is_an_error_and_reraises(monkeypatch, tmp_path):
    """A KeyboardInterrupt during a hook is an error, reraised."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    real_step = candidate._run_step

    def fake_step(command, **kwargs):
        if command == "true":
            raise KeyboardInterrupt
        return real_step(command, **kwargs)

    monkeypatch.setattr(candidate, "_run_step", fake_step)
    bench = a_job(tmp_path)

    with pytest.raises(KeyboardInterrupt):
        bench.run("env.yaml", [], holding=hold)

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage precondition error reason=KeyboardInterrupt") for line in lines)
    assert lines[-1].endswith("run error")


def test_suite_records_land_in_the_run_folder_and_nowhere_else(monkeypatch, tmp_path):
    """Both suites' report.jsonl and run.json land in the run folder, with no sibling folders."""
    monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=60))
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
    monkeypatch, tmp_path
):
    """A suite's tests are queued, its bench_candidate fixture set up once, and output follows."""
    monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=60))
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
    assert all(
        q.split(" ", 2)[2].endswith("test_marked.py::" + q.rsplit("::", 1)[1]) for q in queued
    )
    setups = [m for m in marks if m.startswith("setup ")]
    assert setups == ["setup installs_candidate started"]
    started = [m for m in marks if m.startswith("test started ")]
    prints_id = queued[0].split(" ", 2)[2]
    assert started[0] == f"test started {prints_id}"
    started_at = next(
        i for i, line in enumerate(section) if line.endswith(f"test started {prints_id}")
    )
    assert section.index("distinctive-output-line") > started_at
    first_queued = next(i for i, line in enumerate(section) if " test queued " in line)
    setup_at = next(i for i, line in enumerate(section) if " setup " in line)
    assert first_queued < setup_at < started_at


@dataclass
class Posted:
    """One call to the recorder's `post`: what it was told and the folder it was given."""

    outcome: BaseException | None
    run_dir: Path


class PostRecorder:
    """The `post` and `holding` a run is given, both appending to one `events` list.

    Attributes:
        events (list[str]): `released` when a held phase ends, `posted` at each post, in order.
        phases (list[str]): `hold <phase>` as a phase is held and `release <phase>` as it ends,
            in order.
        posted (list[Posted]): Each post, in order.
        failures (list[OSError]): What the posts raised, in order; empty unless `raises` is set.
        raises (bool): Whether every post raises `OSError("post failed <n>")`.
    """

    def __init__(self):
        """Start with nothing recorded and posts that succeed."""
        self.events, self.posted, self.failures, self.raises = [], [], [], False
        self.phases = []

    def post(self, outcome, run_dir):
        """Record the call, then raise if `raises` is set."""
        self.events.append("posted")
        self.posted.append(Posted(outcome, run_dir))
        if self.raises:
            self.failures.append(OSError(f"post failed {len(self.posted)}"))
            raise self.failures[-1]

    @contextlib.contextmanager
    def holding(self, phase):
        """Hold nothing; note the hold, and the release when the phase's body ends."""
        self.phases.append(f"hold {phase}")
        try:
            yield
        finally:
            self.events.append("released")
            self.phases.append(f"release {phase}")


@contextlib.contextmanager
def cancelled(phase):
    """A `holding` whose wait is cancelled."""
    raise Cancelled(f"{phase} cancelled while waiting")
    yield


class TestAFaultPost:
    @pytest.fixture(autouse=True)
    def _setup(self, lg_env, tmp_path):
        self.lg_env, self.tmp_path = lg_env, tmp_path
        self.recorder = PostRecorder()

    def marker_lines(self):
        """The run's `bench:` lines, timestamps stripped."""
        return marker_lines(self.tmp_path)

    def run_a_fault(self, holding, post, **options):
        """Run a job whose precondition faults; the `BenchFailure` it raised."""
        write_bench_toml(self.tmp_path, precondition="exit 9")
        with pytest.raises(candidate.BenchFailure, match="precondition exited 9") as raised:
            a_job(self.tmp_path, **options).run(self.lg_env, [], holding=holding, post=post)
        return raised.value

    def test_a_hand_jobs_bench_fault_posts_nothing(self):
        self.run_a_fault(hold, None)

        lines = self.marker_lines()
        assert not any(line.startswith("stage posted") for line in lines), (
            f"a run with no post callable writes no posted stage: {lines}"
        )
        assert lines[-1] == "run error", f"the record ends with run error: {lines}"

    def test_a_ci_jobs_bench_fault_is_posted_with_the_fault_and_the_run_folder(self):
        fault = self.run_a_fault(self.recorder.holding, self.recorder.post)

        posted = self.recorder.posted
        assert len(posted) == 1, f"the fault is posted once: {posted}"
        assert posted[0].outcome is fault, f"post is given the fault: {posted[0].outcome!r}"
        assert posted[0].run_dir.parent == self.tmp_path / "records", (
            f"post is given the run's own folder: {posted[0].run_dir}"
        )
        assert self.marker_lines()[-3:] == [
            "stage posted started",
            "stage posted passed",
            "run error",
        ], f"the fault is posted in a posted stage before run error: {self.marker_lines()}"

    def test_a_fault_is_posted_after_the_place_is_released(self):
        self.run_a_fault(self.recorder.holding, self.recorder.post, skip_build=True)

        assert self.recorder.events == ["released", "posted"], (
            f"a fault raised while the board is held is posted after its release: "
            f"{self.recorder.events}"
        )

    def test_a_verdict_post_that_raises_is_followed_by_the_fault_post(self):
        self.recorder.raises = True

        with pytest.raises(OSError, match="post failed 1") as raised:
            a_job(self.tmp_path).run(
                self.lg_env, [], holding=self.recorder.holding, post=self.recorder.post
            )

        posted = self.recorder.posted
        assert [each.outcome for each in posted] == [None, self.recorder.failures[0]], (
            f"the verdict is posted, then the fault it raised: {posted}"
        )
        assert raised.value is self.recorder.failures[0], (
            f"the fault that propagates is the verdict post's, not the fault post's: "
            f"{raised.value!r}"
        )
        lines = self.marker_lines()
        assert [line.split(" reason=")[0] for line in lines[-5:]] == [
            "stage posted started",
            "stage posted error",
            "stage posted started",
            "stage posted error",
            "run error",
        ], f"each post gets its own posted stage, then run error: {lines}"

    def test_a_cancel_posts_nothing_and_writes_no_result_line(self):
        with pytest.raises(Cancelled):
            a_job(self.tmp_path).run(self.lg_env, [], holding=cancelled, post=self.recorder.post)

        assert self.recorder.posted == [], f"a cancel posts nothing: {self.recorder.posted}"
        lines = self.marker_lines()
        assert not any(re.fullmatch(r"run (passed|failed|error)", line) for line in lines), (
            f"a cancel writes no result line: {lines}"
        )


BUNDLE = f"update-bundle-{MACHINE}.raucb"
STEPS = ("precondition", "build", "bundle", "host_suite", "board precondition", "target_suite")
BUILDER = ["the precondition", "the build", "the bundle", "host_suite"]
BOARD = ["the precondition", "target_suite"]


class TestTheBuilderPhase:
    """README "The job", step 1 and the hook environment of "What a layer provides": the builder is
    held only while no image is kept, the build is kept once, and each phase's steps get their own
    environment.

    Every step is recorded, not run, and passes; `PostRecorder.holding` records each hold.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch, tmp_path):
        monkeypatch.chdir(tmp_path)
        self.tmp_path = tmp_path
        self.calls = _stub_subprocess(monkeypatch)
        write_bench_toml(
            tmp_path, precondition="the precondition", build="the build", bundle="the bundle"
        )
        self.recorder = PostRecorder()
        self.job = a_job(tmp_path, "HEAD", "replay", sha="deadbeef")
        self.image = self.job.image_dir
        self.partial = self.image.with_name(f"{self.image.name}.partial")

    def run(self, holding=None):
        """Run the job with the board's env file `<tmp_path>/env.yaml`, the recorder's holds by
        default."""
        self.job.run(str(self.tmp_path / "env.yaml"), [], holding=holding or self.recorder.holding)

    def ran(self):
        """Each hook's command and each suite's path, in the order they ran."""
        return [
            command if isinstance(command, str) else command[6] for command, _ in _steps(self.calls)
        ]

    def steps(self):
        """Each recorded hook and suite, by its name in `STEPS`, as `(command, env)`."""
        return dict(zip(STEPS, _steps(self.calls), strict=True))

    def files_in(self, folder):
        """The names in `folder`, sorted; None when it does not exist."""
        return sorted(each.name for each in folder.iterdir()) if folder.exists() else None

    @pytest.mark.parametrize(
        ("before", "holds_the_builder", "steps", "kept"),
        [
            pytest.param({"image": [BUNDLE]}, False, BOARD, [BUNDLE], id="kept with a bundle"),
            pytest.param({"image": ["other"]}, False, BOARD, ["other"], id="holds any file"),
            pytest.param({"image": []}, True, BUILDER + BOARD, [BUNDLE], id="empty"),
            pytest.param(
                {"partial": ["planted"]}, True, BUILDER + BOARD, [BUNDLE], id="a stale .partial"
            ),
        ],
    )
    def test_the_build_runs_holding_the_builder_only_when_no_image_is_kept(
        self, before, holds_the_builder, steps, kept
    ):
        for folder, names in before.items():
            path = {"image": self.image, "partial": self.partial}[folder]
            path.mkdir(parents=True)
            for name in names:
                (path / name).write_text(f"{folder} before the job\n")

        self.run()

        held = "hold builder" in self.recorder.phases
        assert held is holds_the_builder, f"the builder is held: {self.recorder.phases}"
        assert self.ran() == steps, f"the steps that ran are {steps}: {self.ran()}"
        assert self.files_in(self.image) == kept, f"the image folder holds {kept}"
        assert not self.partial.exists(), f"no partial image is left: {self.files_in(self.partial)}"

    def test_a_waiter_that_finds_the_image_kept_once_it_holds_the_builder_skips_its_build(self):
        @contextlib.contextmanager
        def another_job_keeps_the_image_while_this_one_waits(phase):
            if phase == "builder":
                self.image.mkdir(parents=True)
                (self.image / BUNDLE).touch()
            with self.recorder.holding(phase):
                yield

        self.run(another_job_keeps_the_image_while_this_one_waits)

        assert "hold builder" in self.recorder.phases, "the job waited for the builder"
        assert self.ran() == BOARD, f"only the board's steps run: {self.ran()}"
        assert "stage build skipped" in marker_lines(self.tmp_path), "the record says it skipped"

    def test_the_builder_is_released_before_the_board_is_held(self):
        self.run()

        assert self.recorder.phases == [
            "hold builder",
            "release builder",
            "hold board",
            "release board",
        ], f"one place at a time, the builder first: {self.recorder.phases}"

    @pytest.mark.parametrize(
        ("names", "environment", "options"),
        [
            pytest.param(
                ("precondition", "build", "bundle", "host_suite"),
                {"BENCH_HOLDS_BUILD": "1", "BENCH_MACHINE": MACHINE},
                {},
                id="builder steps",
            ),
            pytest.param(
                ("target_suite",),
                {"BENCH_HOLDS_BUILD": None, "BENCH_MACHINE": MACHINE, "BENCH_SET": "replay"},
                {"--lg-env": "env.yaml", "--bench-image": f"images/deadbeef/{MACHINE}/{BUNDLE}"},
                id="the target suite",
            ),
        ],
    )
    def test_each_phases_steps_get_that_phases_environment(self, names, environment, options):
        self.run()

        steps = self.steps()
        for name in names:
            command, env = steps[name]
            for variable, value in environment.items():
                assert env.get(variable) == value, (
                    f"{name} gets {variable}={value}, not {env.get(variable)!r}"
                )
            priority = env.get("BENCH_PRIORITY")
            assert float(priority) == -1, f"{name} gets the job's priority -1, not {priority!r}"
            for flag, path in options.items():
                assert flag in command, f"{name} is given {flag}: {command}"
                given = command[command.index(flag) + 1]
                assert given == str(self.tmp_path / path), f"{name} gets {flag} {path}: {command}"


def _a_faulting_host_suite(tree):
    """Write a host suite whose pytest exits 3, as pytest faulting does."""
    suite = tree / "host_suite"
    suite.mkdir(exist_ok=True)
    (suite / "test_one.py").write_text(
        "import pytest\n\n\ndef test_one():\n    pytest.exit('fault', returncode=3)\n"
    )


@pytest.mark.parametrize(
    ("breaks", "raised", "reason"),
    [
        pytest.param(
            lambda tree: write_bench_toml(tree, build="exit 3"),
            candidate.CandidateFailure,
            "build exited 3",
            id="build fails",
        ),
        pytest.param(
            lambda tree: write_suite(tree, "host_suite", passing=False),
            candidate.CandidateFailure,
            "host_suite failed",
            id="host suite fails",
        ),
        pytest.param(
            _a_faulting_host_suite,
            candidate.BenchFailure,
            "host_suite pytest exited 3",
            id="host suite faults",
        ),
    ],
)
def test_no_image_is_kept_unless_the_host_suite_passes(lg_env, tmp_path, breaks, raised, reason):
    """README "The job", step 1: a build is kept only once its host suite has passed."""
    breaks(tmp_path)
    job = a_job(tmp_path)

    with pytest.raises(raised, match=reason):
        job.run(lg_env, [], holding=hold)

    assert not job.image_dir.exists(), f"nothing is kept: {list(job.image_dir.parent.iterdir())}"


class Overran(Exception):
    """What ends a step's wait when its job overruns, as `SIGALRM`'s handler does in a job."""


def test_an_overrunning_steps_whole_group_gets_sigterm_and_is_gone_before_run_step_returns(
    monkeypatch, tmp_path
):
    """README "The job": a job that ends while a step runs stops the step first, `SIGTERM` to the
    step's processes, before it releases its place.

    The step is a real `sh` that starts a child in its process group; the child traps `TERM`,
    notes it, and takes half a second to exit. The step's wait ends in `Overran` once the child
    has set its trap. The group is given ten seconds to empty, not five minutes, so a defect fails
    the test promptly.
    """
    events, ready = tmp_path / "child.log", tmp_path / "child.pid"
    child = (
        f"trap 'echo term >> {events}; sleep 0.5; echo exit >> {events}; exit 0' TERM; "
        f"echo $$ > {ready}.new; mv {ready}.new {ready}; while :; do sleep 0.1; done"
    )

    class OverrunningPopen(subprocess.Popen):
        """A `Popen` whose first wait ends in `Overran` once the child is ready."""

        overran = False

        def wait(self, timeout=None):
            if not OverrunningPopen.overran:
                OverrunningPopen.overran = True
                for attempt in Retrying(
                    stop=stop_after_delay(10), wait=wait_fixed(0.02), reraise=True
                ):
                    with attempt:
                        assert ready.exists(), "the child has set its trap"
                raise Overran
            return super().wait(timeout)

    monkeypatch.setattr(subprocess, "Popen", OverrunningPopen)
    monkeypatch.setattr(candidate, "STOP_WAIT", 10)
    try:
        with pytest.raises(Overran):
            candidate._run_step(f"sh -c {shlex.quote(child)} & wait", shell=True, cwd=tmp_path)
        noted = events.read_text().split() if events.exists() else []
        pid = int(ready.read_text())
    finally:
        if ready.exists():
            with contextlib.suppress(ProcessLookupError, ValueError):
                os.kill(int(ready.read_text()), signal.SIGKILL)

    assert "term" in noted, f"the child, in the step's group, got SIGTERM: {noted}"
    assert "exit" in noted, f"the child had exited when the step returned: {noted}"
    assert not _alive(pid), f"no process of the step's group is left: {pid}"


class TestGit:
    """The git helpers `bench test`, the view and the job share: resolve, preview, fetch."""

    @pytest.fixture(autouse=True)
    def _repo(self, tmp_path):
        self.repo = tmp_path / "repo"
        self.repo.mkdir()
        repo_with_one_commit(self.repo)
        self.tmp_path = tmp_path

    def git_out(self, *args):
        """The output of a git command in the repo."""
        return subprocess.run(
            ["git", *args], cwd=self.repo, stdout=subprocess.PIPE, text=True, check=True
        ).stdout.strip()

    def stub_fetch(self, monkeypatch, calls=None, kwargs_seen=None, timeouts=None, hung=None):
        """Fake `subprocess.Popen` for `git fetch`; any other command fails the test.

        Returns:
            list: The `(pgid, signal)` of each `os.killpg` call.
        """

        def answer(command):
            if hung is not None and command[: len(hung)] == hung:
                return TIMES_OUT
            if command[:2] == ["git", "fetch"]:
                return "", "", 0
            raise AssertionError(f"unexpected command: {command}")

        return stub_popen(monkeypatch, answer, calls, kwargs_seen, timeouts)

    def test_resolve_takes_an_annotated_tag_to_the_commit_it_points_at(self):
        commit = self.git_out("rev-parse", "HEAD")
        self.git_out("tag", "-a", "-m", "release", "v1")
        assert self.git_out("rev-parse", "v1") != commit, "the tag is an object of its own"

        resolved = candidate.resolve(self.repo, "v1")

        assert resolved == commit, f"v1 resolves to the commit {commit}, not {resolved}"

    def test_a_failed_fetch_raises_bench_failure_with_the_first_stderr_line(self, monkeypatch):
        monkeypatch.setenv("LC_ALL", "C")
        sha = self.git_out("rev-parse", "HEAD")

        with pytest.raises(candidate.BenchFailure) as failure:
            candidate.fetch_from(self.repo, str(self.tmp_path / "no-such-remote.git"), sha)

        message = str(failure.value)
        assert message.startswith("git fetch: "), f"it names the command: {message!r}"
        assert "does not appear to be a git repository" in message, f"git's reason: {message!r}"
        assert "\n" not in message, f"only the first line: {message!r}"

    def test_a_timed_out_fetch_raises_bench_failure(self, monkeypatch):
        self.stub_fetch(monkeypatch, hung=["git", "fetch"])

        with pytest.raises(candidate.BenchFailure) as failure:
            candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert str(failure.value).startswith("git fetch: "), f"it names the command: {failure}"

    def test_a_failed_network_call_with_no_stderr_names_its_exit_status(self, monkeypatch):
        stub_popen(monkeypatch, lambda command: ("", "\n", 7))

        with pytest.raises(candidate.BenchFailure) as failure:
            candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert str(failure.value) == "git fetch: exit status 7", f"the exit status: {failure}"

    def test_a_timed_out_network_call_kills_git_and_every_process_it_started(self, monkeypatch):
        bin_dir, pid_file = self.tmp_path / "bin", self.tmp_path / "grandchild.pid"
        bin_dir.mkdir()
        fake_git = bin_dir / "git"
        fake_git.write_text(f"#!/bin/sh\nsleep 120 >/dev/null 2>&1 &\necho $! > {pid_file}\nwait\n")
        fake_git.chmod(0o755)
        monkeypatch.setenv("PATH", f"{bin_dir}:{os.environ['PATH']}")
        monkeypatch.setattr(candidate, "_NETWORK_TIMEOUT", 2)
        try:
            with pytest.raises(candidate.BenchFailure, match="timed out"):
                candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)
            grandchild = int(pid_file.read_text())

            for attempt in Retrying(stop=stop_after_delay(10), wait=wait_fixed(0.02), reraise=True):
                with attempt:
                    assert not _alive(grandchild), f"git's child {grandchild} is killed too"
        finally:
            if pid_file.exists():
                with contextlib.suppress(ProcessLookupError):
                    os.kill(int(pid_file.read_text()), signal.SIGKILL)

    def test_the_fetch_is_bounded_detached_never_prompting_and_captures_stderr(self, monkeypatch):
        calls, kwargs_seen, timeouts = [], [], []
        self.stub_fetch(monkeypatch, calls=calls, kwargs_seen=kwargs_seen, timeouts=timeouts)
        source, sha = self.tmp_path / "src", "0" * 40

        candidate.fetch_from(self.repo, str(source), sha)

        assert calls == [
            ["git", "fetch", "--no-write-fetch-head", "--no-auto-maintenance", str(source), sha]
        ], f"objects only, from the directory: {calls}"
        assert timeouts == [30], f"bounded at 30 s: {timeouts}"
        for kwargs in kwargs_seen:
            assert kwargs["start_new_session"] is True, "detached from the terminal"
            assert kwargs["env"]["GIT_TERMINAL_PROMPT"] == "0", "never prompting"
            assert kwargs["stdout"] == kwargs["stderr"] == subprocess.PIPE, "output captured"

    def test_every_git_call_is_detached_and_never_prompts(self, monkeypatch):
        seen = _real_run_spy(monkeypatch)
        network = []

        candidate.resolve(self.repo, "HEAD")
        candidate.preview(self.repo, "HEAD")
        self.stub_fetch(monkeypatch, kwargs_seen=network)
        candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert len(seen) >= 3, f"resolve and preview ran git: {seen}"
        for _, kwargs in [*seen, *((None, kwargs) for kwargs in network)]:
            assert kwargs["start_new_session"] is True, "detached from the terminal"
            assert kwargs["env"]["GIT_TERMINAL_PROMPT"] == "0", "never prompting"
            assert kwargs["stdout"] == kwargs["stderr"] == subprocess.PIPE, "output captured"

    def test_preview_of_a_clean_checkout_returns_sha_subject_and_clean(self):
        preview = candidate.preview(self.repo, "HEAD")

        expected = {"sha": self.git_out("rev-parse", "HEAD"), "subject": "first", "clean": True}
        assert preview == expected, f"the commit, its subject, a clean tree: {preview}"

    def test_preview_reports_the_subject_of_the_commit_the_ref_names_not_of_head(self):
        first = self.git_out("rev-parse", "HEAD")
        (self.repo / "tracked.txt").write_text("two\n")
        self.git_out("commit", "-q", "-am", "second")

        preview = candidate.preview(self.repo, first)

        assert (preview["sha"], preview["subject"]) == (first, "first"), f"{preview}"

    def test_preview_resolves_an_annotated_tag_to_the_commit(self):
        commit = self.git_out("rev-parse", "HEAD")
        self.git_out("tag", "-a", "-m", "release", "v1")

        preview = candidate.preview(self.repo, "v1")

        assert preview["sha"] == commit, f"v1 previews its commit {commit}: {preview}"

    @pytest.mark.parametrize(
        ("change", "clean"),
        [("modified", False), ("staged", False), ("untracked", True)],
    )
    def test_preview_is_clean_unless_a_tracked_file_changed(self, change, clean):
        if change == "untracked":
            (self.repo / "untracked.txt").write_text("x\n")
        else:
            (self.repo / "tracked.txt").write_text("changed\n")
        if change == "staged":
            self.git_out("add", "tracked.txt")

        preview = candidate.preview(self.repo, "HEAD")

        assert preview["clean"] is clean, f"a {change} file leaves clean {preview['clean']}"

    def test_preview_of_an_unresolvable_ref_raises_called_process_error(self):
        with pytest.raises(subprocess.CalledProcessError):
            candidate.preview(self.repo, "no-such-ref")

    def test_preview_checks_status_without_taking_git_locks(self, monkeypatch):
        seen = _real_run_spy(monkeypatch)

        candidate.preview(self.repo, "HEAD")

        status = next(command for command, _ in seen if "status" in command)
        assert status[:3] == ["git", "--no-optional-locks", "status"], f"no locks: {status}"
        assert "--porcelain" in status, f"machine-readable: {status}"

    def refs_and_fetch_head(self):
        """The repo's refs, and whether its `FETCH_HEAD` exists."""
        refs = self.git_out("for-each-ref")
        return refs, (self.repo / ".git" / "FETCH_HEAD").exists()

    def test_a_ref_resolves_in_the_source_directory_not_the_checkout(self):
        """README "Commands", `bench test -C`: a tag the checkout alone holds does not resolve."""
        source = self.tmp_path / "src"
        source_repo(source)
        self.git_out("tag", "only-here")

        with pytest.raises(subprocess.CalledProcessError):
            candidate.resolve(self.repo, "only-here", str(source))

    def test_a_relative_source_directory_is_taken_against_the_callers_directory(self, monkeypatch):
        unpushed = source_repo(self.tmp_path / "work" / "src")
        (self.tmp_path / "work" / "here").mkdir()
        monkeypatch.chdir(self.tmp_path / "work" / "here")

        candidate.fetch_from(self.repo, "../src", unpushed)

        assert has_commit(self.repo, unpushed), f"../src is the caller's sibling, at {unpushed}"

    def test_a_leading_tilde_in_the_source_directory_names_the_home_directory(self):
        unpushed = source_repo(self.tmp_path / "src")

        preview = candidate.preview(self.repo, "HEAD", "~/src")

        assert preview["sha"] == unpushed, f"~/src is HOME's, at {unpushed}: {preview}"

    def test_preview_of_a_source_directory_takes_the_commit_from_it_and_clean_from_the_checkout(
        self,
    ):
        unpushed = source_repo(self.tmp_path / "src")
        (self.repo / "tracked.txt").write_text("changed\n")

        preview = candidate.preview(self.repo, "HEAD", str(self.tmp_path / "src"))

        assert preview == {"sha": unpushed, "subject": "unpushed work", "clean": False}, (
            f"the directory's commit and subject, the checkout's dirty tree: {preview}"
        )

    def test_a_fetch_from_a_directory_writes_the_commit_and_no_ref_and_no_fetch_head(self):
        unpushed = source_repo(self.tmp_path / "src")
        before = self.refs_and_fetch_head()

        candidate.fetch_from(self.repo, str(self.tmp_path / "src"), unpushed)

        assert has_commit(self.repo, unpushed), f"the clone holds {unpushed}"
        assert self.refs_and_fetch_head() == before, "no ref and no FETCH_HEAD is written"


class TestTheTreeFunctions:
    """`make_worktree` and `checkout_commit`: the one path a job and `bench exec` share.

    `make_worktree` makes a place's tree as a detached worktree of the project's clone when it is
    missing; `checkout_commit` refuses a tree whose tracked files changed, then checks the commit
    out there. Both send git's output to the file they are given.
    """

    @pytest.fixture(autouse=True)
    def _clone(self, tmp_path):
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

    def add_tree_at_first(self):
        """Make the tree as a detached worktree of the clone at the first commit, as git does."""
        git(self.clone, "worktree", "add", "-q", "--detach", str(self.tree), self.first)

    def is_detached(self):
        """Whether the tree's HEAD names a commit, not a branch."""
        branch = subprocess.run(
            ["git", "symbolic-ref", "-q", "HEAD"], cwd=self.tree, capture_output=True
        )
        return branch.returncode != 0

    def git_output(self):
        """Everything written to the output file so far."""
        self.output.seek(0)
        return self.output.read()

    def test_a_missing_tree_is_made_as_a_detached_worktree_of_the_clone(self):
        assert not self.tree.exists(), "the tree is missing"

        candidate.make_worktree(self.clone, self.tree, self.output)

        trees = worktrees(self.clone)
        assert self.tree.resolve() in trees, f"{self.tree} is a worktree of the clone: {trees}"
        assert self.is_detached(), "the tree is detached, on no branch"

    def test_making_a_tree_sends_gits_output_to_the_file_and_none_to_the_terminal(self, capfd):
        candidate.make_worktree(self.clone, self.tree, self.output)

        terminal = capfd.readouterr()
        assert self.git_output(), "git's output lands in the file it is given"
        assert terminal.out == "", f"nothing on stdout: {terminal.out!r}"
        assert terminal.err == "", f"nothing on stderr: {terminal.err!r}"

    def test_a_present_tree_is_left_as_it_is(self):
        self.add_tree_at_first()
        (self.tree / "left.txt").write_text("a file the tree already had\n")
        before = worktrees(self.clone)

        candidate.make_worktree(self.clone, self.tree, self.output)

        assert worktrees(self.clone) == before, f"no tree is added: {worktrees(self.clone)}"
        assert (self.tree / "left.txt").exists(), "the tree keeps what it held"
        assert head_sha(self.tree) == self.first, "the tree stays at its commit"

    def test_the_commit_is_checked_out_in_the_tree(self):
        self.add_tree_at_first()

        candidate.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.second, f"the tree is at {self.second}, not {head}"

    def test_checking_out_sends_gits_output_to_the_file_and_none_to_the_terminal(self, capfd):
        self.add_tree_at_first()

        candidate.checkout_commit(self.tree, self.second, self.output)

        terminal = capfd.readouterr()
        assert self.git_output(), "git's output lands in the file it is given"
        assert terminal.out == "", f"nothing on stdout: {terminal.out!r}"
        assert terminal.err == "", f"nothing on stderr: {terminal.err!r}"

    @pytest.mark.parametrize("change", ["modified", "staged"])
    def test_a_tree_with_a_changed_tracked_file_is_refused_and_left_at_its_commit(self, change):
        self.add_tree_at_first()
        (self.tree / "tracked.txt").write_text("changed\n")
        if change == "staged":
            git(self.tree, "add", "tracked.txt")

        with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
            candidate.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.first, f"a {change} tree is not checked out: it is at {head}"

    def test_an_untracked_file_does_not_refuse_the_checkout(self):
        self.add_tree_at_first()
        (self.tree / "untracked.txt").write_text("a file git does not track\n")

        candidate.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.second, f"the tree is at {self.second}, not {head}"


def _alive(pid):
    """Whether `pid` is a running process; a zombie awaiting its reaper is not."""
    try:
        with open(f"/proc/{pid}/stat") as stat:
            return stat.read().rsplit(")", 1)[1].split()[0] != "Z"
    except (FileNotFoundError, ProcessLookupError):
        return False


def _real_run_spy(monkeypatch):
    """Wrap `subprocess.Popen` so it records `(command, kwargs)` and still runs for real.

    Returns:
        list[tuple[list[str], dict]]: Every call, in order.
    """
    real_popen = subprocess.Popen
    seen = []

    def spy(command, **kwargs):
        seen.append((command, kwargs))
        return real_popen(command, **kwargs)

    monkeypatch.setattr(subprocess, "Popen", spy)
    return seen


def _tree_with(tmp_path, *names):
    """A tree under `tmp_path` holding each of `names` as a file whose content is its own name, and
    an empty folder to keep them in."""
    tree, kept = tmp_path / "tree", tmp_path / "kept"
    tree.mkdir()
    for name in names:
        (tree / name).parent.mkdir(parents=True, exist_ok=True)
        (tree / name).write_text(f"{name}\n")
    kept.mkdir()
    return tree, kept


def _kept_names(kept):
    return sorted(p.name for p in kept.iterdir())


PUBLISHED = "build/tmp/deploy/images/board"


def test_keep_bundles_keeps_the_bundle_published_for_the_machine(tmp_path):
    """Only a `*.raucb` in `deploy/images/<machine>` is kept: not a RAUC fixture file, another
    machine's folder, a file of another type in the folder, or a bundle one level down."""
    tree, kept = _tree_with(
        tmp_path,
        f"{PUBLISHED}/update-bundle-board.raucb",
        "tests/fixtures/rauc/update-bundle-board.raucb",
        f"{PUBLISHED}/update-bundle-board.manifest",
        "build/tmp/deploy/images/other/update-bundle-other.raucb",
        f"{PUBLISHED}/sub/nested-board.raucb",
    )

    candidate.keep_bundles(tree, "board", kept)

    assert _kept_names(kept) == ["update-bundle-board.raucb"], (
        "the one bundle published for the machine is kept, by its basename"
    )


def test_a_work_directory_copy_of_another_content_is_ignored(tmp_path):
    """A work directory holds a bundle under the same name from another commit's build; only the
    published folder counts."""
    work = "build/tmp/work/board/update-bundle/1.0/deploy-update-bundle"
    tree, kept = _tree_with(
        tmp_path, f"{PUBLISHED}/update-bundle-board.raucb", f"{work}/update-bundle-board.raucb"
    )
    (tree / work / "update-bundle-board.raucb").write_text("older commit\n")

    candidate.keep_bundles(tree, "board", kept)

    assert (kept / "update-bundle-board.raucb").read_text() == (
        f"{PUBLISHED}/update-bundle-board.raucb\n"
    ), "the published bundle is kept, not the work directory's"


def test_one_bundle_under_two_names_is_kept_once(tmp_path):
    """Yocto's deploy folder holds a bundle and a symlink to it under another name; one is kept."""
    tree, kept = _tree_with(tmp_path, f"{PUBLISHED}/update-bundle-board-20261208.raucb")
    published = tree / PUBLISHED
    (published / "update-bundle-board.raucb").symlink_to("update-bundle-board-20261208.raucb")

    candidate.keep_bundles(tree, "board", kept)

    assert len(_kept_names(kept)) == 1, "the same content is kept once"
    assert not next(kept.iterdir()).is_symlink(), "the copy is the file, not the link"


def test_bundles_of_different_content_fail_as_the_candidates_and_copy_nothing(tmp_path):
    """The layer installs one bundle; two contents published for the machine fail the job."""
    tree, kept = _tree_with(tmp_path, f"{PUBLISHED}/one.raucb", f"{PUBLISHED}/two.raucb")

    with pytest.raises(candidate.CandidateFailure, match="2 different bundles for board"):
        candidate.keep_bundles(tree, "board", kept)

    assert _kept_names(kept) == [], "nothing is copied"


@pytest.mark.parametrize(
    "names",
    [
        [],
        ["tests/good-bundle.raucb"],
        ["build/tmp/deploy/images/other/update-bundle-other.raucb"],
        [f"{PUBLISHED}/update-bundle-board.txt"],
    ],
    ids=["empty tree", "fixture outside deploy/images", "another machine", "not a bundle"],
)
def test_no_published_bundle_fails_as_the_candidates(tmp_path, names):
    """Zero matches is the candidate's failure."""
    tree, kept = _tree_with(tmp_path, *names)

    with pytest.raises(candidate.CandidateFailure, match="publishes no .raucb file"):
        candidate.keep_bundles(tree, "board", kept)
