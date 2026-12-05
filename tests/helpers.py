"""Helpers shared by the runner tests.

A throwaway git repo, a bench.toml, suites and the run's bench.log markers.
"""

import contextlib
import enum
import os
import re
import subprocess
import sys
from collections.abc import Callable
from pathlib import Path
from typing import Any, Literal, Self

import pytest

from wisebench.lab import bench_test


def isolate_home(env: pytest.MonkeyPatch, home: Path) -> None:
    """Make `home` the HOME every process of the test sees, mise's included.

    Args:
        env: Restores both variables at teardown.
        home: The directory to use as HOME.
    """
    env.setenv("HOME", str(home))
    # A nested `mise exec` under another HOME strips the PATH entries the parent mise listed
    # there, uv among them; without the parent's diff it strips nothing.
    env.delenv("__MISE_DIFF", raising=False)


def clone_root(tmp_path: Path) -> Path:
    """The fake state folder the `bench_clone` fixture makes under `tmp_path`.

    Args:
        tmp_path: The test's own temporary directory.

    Returns:
        The folder's path.
    """
    return tmp_path / "bench"


def git(repo: Path, *args: str) -> None:
    """Run `git <args>` in `repo`; a nonzero exit fails the test.

    Args:
        repo: The working directory.
        *args: The arguments of `git`.
    """
    subprocess.run(["git", *args], cwd=repo, check=True, capture_output=True)


def repo_with_one_commit(path: Path) -> None:
    """Make `path` a git repository holding one commit, `tracked.txt`.

    Args:
        path: An existing directory.
    """
    git(path, "init", "-q")
    git(path, "config", "user.email", "bench@example.invalid")
    git(path, "config", "user.name", "bench")
    (path / "tracked.txt").write_text("one\n")
    git(path, "add", "tracked.txt")
    git(path, "commit", "-q", "-m", "first")


def source_repo(path: Path, subject: str = "unpushed work") -> str:
    """A repo at `path` with a first commit and a tip commit `subject` that no other repo holds.

    Args:
        path: Where the repository goes; made here.
        subject: The tip commit's subject.

    Returns:
        The tip commit's sha.
    """
    path.mkdir(parents=True)
    repo_with_one_commit(path)
    (path / "unpushed.txt").write_text(f"{subject}\n")
    git(path, "add", "unpushed.txt")
    git(path, "commit", "-q", "-m", subject)
    return head_sha(path)


def head_sha(repo: Path) -> str:
    """The commit `repo`'s HEAD names.

    Args:
        repo: The repository.

    Returns:
        The sha.
    """
    return subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=repo, check=True, capture_output=True, text=True
    ).stdout.strip()


def worktrees(clone: Path) -> set[Path]:
    """The resolved paths of every tree `clone` has, itself included.

    Args:
        clone: The clone.

    Returns:
        The paths.
    """
    listed = subprocess.run(
        ["git", "-C", str(clone), "worktree", "list", "--porcelain"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    return {
        Path(line.removeprefix("worktree ")).resolve() for line in listed.splitlines() if line.startswith("worktree ")
    }


def has_commit(repo: Path, sha: str) -> bool:
    """Whether `repo` holds the commit `sha`.

    Args:
        repo: The repository.
        sha: The commit.

    Returns:
        True if it does.
    """
    return subprocess.run(["git", "cat-file", "-e", f"{sha}^{{commit}}"], cwd=repo, capture_output=True).returncode == 0


def write_bench_toml(
    repo: Path,
    *,
    precondition: str = "true",
    build: str = "true",
    bundle: str = "true",
    host_suite: str = "host_suite",
    target_suite: str = "target_suite",
) -> None:
    """Write `repo/bench.toml` with the three hooks and the two suites.

    Args:
        repo: The layer's directory.
        precondition: The `precondition` hook's command.
        build: The `build` hook's command.
        bundle: The `bundle` hook's command.
        host_suite: The host suite's directory.
        target_suite: The target suite's directory.
    """
    (repo / "bench.toml").write_text(f"""
[hooks]
precondition = "{precondition}"
build = "{build}"
bundle = "{bundle}"

[tests]
host_suite = "{host_suite}"
target_suite = "{target_suite}"
""")


def settings_file() -> Path:
    """The bench's own settings file under the test's HOME.

    Returns:
        Its path.
    """
    return Path.home() / ".config" / "wisebench" / "bench.toml"


def add_settings(table: str) -> None:
    """Add `table` to the settings file, unless a table of that header is there already.

    Args:
        table: The TOML text of one table, its header on the first line.
    """
    path = settings_file()
    path.parent.mkdir(parents=True, exist_ok=True)
    text = path.read_text() if path.exists() else ""
    if table.strip().splitlines()[0] not in text:
        path.write_text(text + table)


def run_unit_settings(unit: str = "bench-run") -> str:
    """The settings `[run]` table naming `unit`.

    Args:
        unit: The unit's name.

    Returns:
        The table's text.
    """
    return f'\n[run]\nunit = "{unit}"\n'


def write_lg_env(repo: Path) -> str:
    """Write a minimal, valid labgrid env file; no target named `main`.

    Args:
        repo: The directory it goes in.

    Returns:
        The file's path.
    """
    path = repo / "env.yaml"
    path.write_text("targets: {}\n")
    return str(path)


def write_suite(repo: Path, name: str, *, passing: bool = True) -> None:
    """Write a suite at `repo/name` holding one test, passing or failing; rewriting replaces it.

    Args:
        repo: The layer's directory.
        name: The suite's directory.
        passing: Whether its test passes.
    """
    suite = repo / name
    suite.mkdir(parents=True, exist_ok=True)
    pyproject = repo / "pyproject.toml"
    if not pyproject.exists():
        pyproject.write_text('[project]\nname = "layer"\nversion = "0"\n')
    body = "assert True" if passing else "assert False"
    (suite / "test_one.py").write_text(f"def test_one():\n    {body}\n")


def marker_lines(tmp_path: Path) -> list[str]:
    """Return the run's `bench:` lines from bench.log, timestamp stripped.

    Args:
        tmp_path: The directory whose `records` hold the one `bench.log`.

    Returns:
        The lines.
    """
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    return [re.sub(r"^bench: \S+ ", "", line) for line in log_text.splitlines() if line.startswith("bench: ")]


class Sentinel(enum.Enum):
    """The one outcome that is no `(stdout, stderr, returncode)` tuple.

    Attributes:
        TIMES_OUT: The command's `communicate` times out once.
    """

    TIMES_OUT = enum.auto()


TIMES_OUT = Sentinel.TIMES_OUT


class FakePopen:
    """A `subprocess.Popen` stand-in for `bench_test._git`: scripted output, a pid no process has.

    `communicate(timeout=...)` returns the scripted `(stdout, stderr)`, or, for `TIMES_OUT`,
    raises `TimeoutExpired` once and then returns empty output, as a reaped child does.

    Attributes:
        args: The argv the process was started with.
        command: The same argv.
        outcome: The scripted result.
        timeouts: Each `communicate` call's `timeout` is appended, if a list was given.
        pid: A pid no process has.
        returncode: The return code once the output was read; None before.
        expired: Whether the scripted timeout has been raised.
    """

    args: list[str]
    command: list[str]
    outcome: tuple[str, str, int] | Literal[Sentinel.TIMES_OUT]
    timeouts: list[float | None] | None
    pid: int
    returncode: int | None
    expired: bool

    _pids = iter(range(4_300_000, 5_000_000))

    def __init__(
        self,
        command: list[str],
        outcome: tuple[str, str, int] | Literal[Sentinel.TIMES_OUT],
        timeouts: list[float | None] | None = None,
    ) -> None:
        """Script `outcome`, a `(stdout, stderr, returncode)` tuple or `TIMES_OUT`.

        Args:
            command: The argv the process was started with.
            outcome: The scripted result.
            timeouts: Each `communicate` call's `timeout` is appended.
        """
        self.args = self.command = command
        self.outcome, self.timeouts = outcome, timeouts
        self.pid = next(self._pids)
        self.returncode = None
        self.expired = False

    def communicate(self, input: str | None = None, timeout: float | None = None) -> tuple[str, str]:
        """The scripted output; the timeout asked for is recorded.

        Args:
            input: Ignored.
            timeout: Seconds the caller allows; recorded.

        Returns:
            The scripted `(stdout, stderr)`; empty once a scripted timeout was raised.

        Raises:
            subprocess.TimeoutExpired: The outcome is `TIMES_OUT` and this is the first call.
        """
        if self.timeouts is not None:
            self.timeouts.append(timeout)
        if self.outcome is TIMES_OUT:
            if not self.expired:
                self.expired = True
                assert timeout is not None, "a scripted timeout expires a call that sets one"
                raise subprocess.TimeoutExpired(self.command, timeout)
            self.returncode = -9
            return "", ""
        stdout, stderr, self.returncode = self.outcome
        return stdout, stderr

    def wait(self, timeout: float | None = None) -> int | None:
        """The return code.

        Args:
            timeout: Ignored.

        Returns:
            The return code, None until the output was read.
        """
        return self.returncode

    def poll(self) -> int | None:
        """The return code, None until the output was read.

        Returns:
            The return code.
        """
        return self.returncode

    def kill(self) -> None:
        """Nothing to kill."""

    def __enter__(self) -> Self:
        """Context-manager use, as `subprocess.run` makes of Popen.

        Returns:
            This process.
        """
        return self

    def __exit__(self, *exc: object) -> None:
        """Nothing to release.

        Args:
            *exc: The exception, if any, that ended the block.
        """


def stub_popen(
    monkeypatch: pytest.MonkeyPatch,
    answer: Callable[[list[str]], tuple[str, str, int] | Literal[Sentinel.TIMES_OUT]],
    calls: list[list[str]] | None = None,
    kwargs_seen: list[dict[str, Any]] | None = None,
    timeouts: list[float | None] | None = None,
) -> list[tuple[int, int]]:
    """Replace `subprocess.Popen` with `FakePopen`s scripted by `answer`.

    `os.killpg` is replaced by a recorder too, so no test can signal a real process group.

    Args:
        monkeypatch: Restores both at teardown.
        answer: Called with the command; returns `(stdout, stderr, returncode)` or `TIMES_OUT`, or
            fails the test for a command it does not expect.
        calls: Each command is appended.
        kwargs_seen: Each Popen call's keyword arguments are appended.
        timeouts: The `timeout` of each `communicate` call is appended.

    Returns:
        The `(pgid, signal)` of each `os.killpg` call.
    """
    killed: list[tuple[int, int]] = []

    def popen(command: list[str], **kwargs: Any) -> FakePopen:
        """The `FakePopen` the `answer` scripts for `command`.

        Args:
            command: The argv.
            **kwargs: The keyword arguments `Popen` was called with.

        Returns:
            The scripted process.
        """
        if calls is not None:
            calls.append(command)
        if kwargs_seen is not None:
            kwargs_seen.append(kwargs)
        return FakePopen(command, answer(command), timeouts)

    monkeypatch.setattr(subprocess, "Popen", popen)
    monkeypatch.setattr(os, "killpg", lambda pgid, sig: killed.append((pgid, sig)))
    return killed


def stop_argv(unit: str) -> list[str]:
    """The argv that stops `unit`'s timer.

    Args:
        unit: The unit's name.

    Returns:
        The argv.
    """
    return ["systemctl", "--user", "stop", f"{unit}.timer"]


def start_argv(unit: str) -> list[str]:
    """The argv that starts `unit`'s timer.

    Args:
        unit: The unit's name.

    Returns:
        The argv.
    """
    return ["systemctl", "--user", "start", f"{unit}.timer"]


def hold(phase: str) -> contextlib.AbstractContextManager[None]:
    """A `holding` that holds nothing: the place is the test's, as a job's would be.

    Args:
        phase: `builder` or `board`, as the run names what it holds.

    Returns:
        A context that does nothing.
    """
    return contextlib.nullcontext()


def a_job(
    checkout: Path,
    ref: str = "HEAD",
    set_name: str | None = None,
    *,
    sha: str | None = None,
    runs_environment_method: bool = False,
    **options: Any,
) -> bench_test.BenchTest:
    """A `BenchTest` as a job builds it, its builder the same repository as `checkout`.

    Both trees exist, so the job makes none; its clone is a path nothing lives at.

    Args:
        checkout: The board's checkout, and the builder's tree.
        ref: The ref the record shows.
        set_name: The replay set.
        sha: The commit; None takes `checkout`'s HEAD.
        runs_environment_method: Whether the job's own `_environment` method runs. By
            default it is replaced by a stand-in returning the test's own interpreter, as the
            lock-less repositories the unit tests make cannot be synced. When it runs, whether
            anything is really synced or probed depends on what answers the subprocess calls.
        **options: `skip_build`, `kind` or `pr`, as the job passes them.

    Returns:
        The run; its records go in `checkout/records`.
    """
    sha = sha or head_sha(checkout)
    job = bench_test.BenchTest(
        checkout,
        ref,
        set_name,
        result_dir=checkout / "records",
        builder=checkout,
        clone=checkout / "no-clone",
        image_dir=checkout / "images" / sha / "raspberrypi0-wifi",
        machine="raspberrypi0-wifi",
        priority=-1,
        name=f"hand-zero-{sha[:7]}",
        sha=sha,
        **options,
    )
    if not runs_environment_method:
        job._environment = lambda *args, **kwargs: sys.executable
    return job
