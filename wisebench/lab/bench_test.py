"""BenchTest: one run of a ref, started by `bench test` or by the CI tick, in one `run()`."""

import contextlib
import os
import shutil
import signal
import subprocess
import time
from collections.abc import Callable, Generator, Mapping
from contextlib import contextmanager
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, BinaryIO

from wisebench.fixtures.plugin import (
    BENCH_CANDIDATE_OPTION,
    BENCH_RECORD_DIR,
    BENCH_SET,
    BENCH_SHA,
    BENCH_SKIP_BUILD,
    BENCH_TREE,
    TIMESTAMP,
    write_mark,
)
from wisebench.lab.config import Config
from wisebench.lab.labgrid_adapter import Cancelled

_NETWORK_TIMEOUT = 30
STOP_WAIT = 300
BENCH_IMAGE_DIR = "BENCH_IMAGE_DIR"
BENCH_MACHINE = "BENCH_MACHINE"
BENCH_PRIORITY = "BENCH_PRIORITY"
BENCH_HOLDS_BUILD = "BENCH_HOLDS_BUILD"


class BenchFailure(Exception):
    """A failure that is this runner's own.

    A precondition hook, pytest faulting, or a fixture erroring during setup or teardown.
    """


class CandidateFailure(Exception):
    """A failure that is the candidate's: a `build`/`bundle` hook, or a test's own call failing."""


def _git(args: list[str], cwd: str | Path, network: bool = False) -> str:
    """Run one git command in `cwd`, silent and detached from the terminal.

    Args:
        args: The command line after `git`.
        cwd: The tree to run it in.
        network: Whether the command reaches another repository (`origin`, or the
            directory `bench test -C` names). A network call is bounded by `_NETWORK_TIMEOUT`; a
            timeout kills git and every process it started. Its failure or timeout is raised as
            `BenchFailure("git <command>: <first stderr line>")`.

    Returns:
        The command's standard output.

    Raises:
        BenchFailure: A network call failed or timed out.
        subprocess.CalledProcessError: Any other call failed.
    """
    with subprocess.Popen(
        ["git", *args],
        cwd=cwd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        start_new_session=True,
        env={**os.environ, "GIT_TERMINAL_PROMPT": "0"},
    ) as process:
        try:
            out, err = process.communicate(timeout=_NETWORK_TIMEOUT if network else None)
        except subprocess.TimeoutExpired as exc:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(process.pid, signal.SIGKILL)
            process.communicate()
            raise BenchFailure(f"git {args[0]}: timed out after {_NETWORK_TIMEOUT}s") from exc
    if process.returncode:
        if network:
            lines = err.strip().splitlines()
            raise BenchFailure(f"git {args[0]}: {lines[0] if lines else f'exit status {process.returncode}'}")
        raise subprocess.CalledProcessError(process.returncode, ["git", *args], out, err)
    return out


def make_clone(clone: Path, repo: str | None) -> None:
    """Clone the project into `clone` with no checkout, if `clone` does not exist.

    A clone that failed or timed out raises `BenchFailure`, as `_git` does.

    Args:
        clone: Where the project's one clone goes.
        repo: The GitHub repository as "owner/name", cloned over ssh.
    """
    if not clone.exists():
        _git(
            ["clone", "--no-checkout", f"git@github.com:{repo}.git", str(clone)],
            clone.parent,
            network=True,
        )


def fetch_origin(clone: Path) -> None:
    """Fetch `origin` into the clone.

    `--no-auto-maintenance` keeps it from starting a background gc that would hold ref locks. A
    fetch that failed or timed out raises `BenchFailure`, as `_git` does.

    Args:
        clone: The project's clone.
    """
    _git(["fetch", "--no-auto-maintenance", "origin"], clone, network=True)


def _run_step(*args: Any, **kwargs: Any) -> int:
    """Run a hook or suite in its own process group and wait for it.

    If an exception ends the wait (`SIGALRM`, `SIGTERM`), the group gets `SIGTERM`, then up to
    `STOP_WAIT` seconds to empty, then `SIGKILL`, before the exception goes on, so that a job
    releases its place only once nothing its step started is still running.

    Args:
        *args: For `subprocess.Popen`.
        **kwargs: For `subprocess.Popen`.

    Returns:
        The step's exit status.

    Raises:
        BaseException: What ended the wait, after the group is stopped.
    """
    with subprocess.Popen(*args, start_new_session=True, **kwargs) as process:
        try:
            return process.wait()
        except BaseException:
            try:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(process.pid, signal.SIGTERM)
                deadline = time.monotonic() + STOP_WAIT
                while time.monotonic() < deadline and _group_alive(process):
                    time.sleep(0.1)
            finally:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(process.pid, signal.SIGKILL)
            raise


def _candidate_env(env: Mapping[str, str]) -> dict[str, str]:
    """Return `env` without `PYTHONPATH`, as the candidate's environment commands get it.

    A path on it would precede the locked environment's own packages.

    Args:
        env: The environment of a hook or suite.

    Returns:
        `env` without `PYTHONPATH`.
    """
    return {name: value for name, value in env.items() if name != "PYTHONPATH"}


def _group_alive(process: subprocess.Popen[Any]) -> bool:
    """Whether any process of the step's group is left; the step itself is reaped.

    Args:
        process: The step.

    Returns:
        True if any process of its group is left.
    """
    process.poll()
    try:
        os.killpg(process.pid, 0)
    except ProcessLookupError:
        return False
    return True


def _source_dir(source: str | None) -> Path | None:
    """The directory `source` names: `~` expanded, made absolute against the working directory.

    Args:
        source: The directory as typed, or None.

    Returns:
        The absolute directory; None when `source` is None.
    """
    if source is None:
        return None
    return Path(os.path.abspath(os.path.expanduser(source)))


def resolve(tree: Path, ref: str, source: str | None = None) -> str:
    """Resolve `ref` to the commit sha it names.

    A `ref` that does not resolve to a commit there raises `subprocess.CalledProcessError`.

    Args:
        tree: The clone or worktree to resolve in when `source` is None.
        ref: The git ref, as typed.
        source: A directory to resolve `ref` in, as typed (`~` is expanded and a
            relative path is taken against the working directory); None resolves in `tree`.

    Returns:
        The commit sha.
    """
    return _git(["rev-parse", "--verify", f"{ref}^{{commit}}"], _source_dir(source) or tree).strip()


def top_level(directory: str) -> str:
    """The top level of the git checkout that contains `directory`.

    A `directory` that is not inside a git checkout raises `subprocess.CalledProcessError`.

    Args:
        directory: A directory inside the checkout.

    Returns:
        The checkout's top-level directory.
    """
    return _git(["rev-parse", "--show-toplevel"], directory).strip()


def preview(checkout: Path, ref: str, source: str | None = None) -> dict[str, Any]:
    """Describe what a job of `ref` would run, without starting it.

    A `ref` that does not resolve to a commit there raises `subprocess.CalledProcessError`.

    Args:
        checkout: The board's checkout, where the job tests.
        ref: The git ref, as typed.
        source: A directory to resolve `ref` in, as typed; nothing is fetched from it.
            None resolves in `checkout`.

    Returns:
        `{sha, subject, clean}`: the commit `ref` resolves to, its subject line, and whether
        `checkout` has no uncommitted change to a tracked file (untracked files are ignored).
    """
    directory = _source_dir(source) or checkout
    sha = resolve(checkout, ref, source)
    subject = _git(["log", "-1", "--format=%s", sha], directory).strip()
    status = _git(["--no-optional-locks", "status", "--porcelain", "--untracked-files=no"], checkout)
    return {"sha": sha, "subject": subject, "clean": not status.strip()}


def fetch_from(clone: Path, source: str, sha: str) -> None:
    """Fetch a commit from a directory into the clone, writing objects only.

    No ref and no `FETCH_HEAD`, so it cannot contend with a git call of a job using the clone;
    `--no-auto-maintenance` keeps it from starting a background gc that would hold ref locks. A
    fetch that failed or timed out raises `BenchFailure`, as `_git` does.

    Args:
        clone: The project's clone.
        source: The directory the commit is in, as typed.
        sha: The commit.
    """
    _git(
        ["fetch", "--no-write-fetch-head", "--no-auto-maintenance", str(_source_dir(source)), sha],
        clone,
        network=True,
    )


def make_worktree(clone: Path, tree: Path, output: BinaryIO) -> None:
    """Make `tree` as a detached worktree of the clone, unless it exists.

    A worktree git failed to make raises `subprocess.CalledProcessError`.

    Args:
        clone: The project's clone.
        tree: The place's working tree.
        output: Where git's output goes.
    """
    if tree.exists():
        return
    subprocess.run(
        ["git", "worktree", "add", "--detach", str(tree)],
        cwd=clone,
        stdout=output,
        stderr=subprocess.STDOUT,
        check=True,
    )


def checkout_commit(tree: Path, sha: str, output: BinaryIO) -> None:
    """Refuse a dirty tree, then check out a commit in it.

    A checkout that failed, as when `tree` lacks the commit, raises `subprocess.CalledProcessError`.

    Args:
        tree: The tree to check the commit out in.
        sha: The commit.
        output: Where git's output goes.

    Raises:
        RuntimeError: The tree has modified or staged tracked files.
    """
    status = subprocess.run(
        ["git", "status", "--porcelain"],
        cwd=tree,
        stdout=subprocess.PIPE,
        stderr=output,
        text=True,
        check=True,
    ).stdout
    dirty = [line for line in status.splitlines() if not line.startswith("??")]
    if dirty:
        raise RuntimeError(f"tree is dirty: {dirty}")
    subprocess.run(
        ["git", "checkout", sha],
        cwd=tree,
        stdout=output,
        stderr=subprocess.STDOUT,
        check=True,
    )


class BenchTest:
    """One run of a ref: the trees, ref, replay set name and skip-build flag.

    Attributes:
        checkout: The tree to test in: the board's worktree of the clone.
        result_dir: The records directory the run's folder goes in.
        ref: The name the record shows for the commit.
        set_name: The replay set name; blank when none.
        skip_build: Skip `build`, `bundle` and the host suite.
        kind: `"test"` or `"run"`, for the run-started line only.
        pr: The PR a CI job names.
        sha: The commit to build and test.
        builder: The tree the builder phase runs in.
        clone: The project's clone.
        image_dir: Where the finished image is kept.
        machine: The board's `machine=` tag.
        priority: The job's labgrid priority.
        name: The job's labgrid name.
    """

    checkout: Path
    result_dir: Path
    ref: str
    set_name: str
    skip_build: bool
    kind: str
    pr: int | None
    sha: str
    builder: Path
    clone: Path
    image_dir: Path
    machine: str
    priority: float
    name: str

    def __init__(
        self,
        checkout: Path,
        ref: str,
        set_name: str | None,
        *,
        result_dir: Path,
        builder: Path,
        clone: Path,
        image_dir: Path,
        machine: str,
        priority: float,
        name: str,
        sha: str,
        skip_build: bool = False,
        kind: str = "test",
        pr: int | None = None,
    ) -> None:
        """Bind one run to a checkout, a git ref, a replay set name and whether to skip the build.

        Args:
            checkout: The tree to test in: the board's worktree of the clone.
            ref: The name the record shows for the commit.
            set_name: The replay set name from `--set`, or None.
            result_dir: The records directory the run's folder goes in.
            builder: The tree the builder phase runs in, with `BENCH_HOLDS_BUILD=1`.
            clone: The project's clone; a tree that does not exist is made as its
                worktree when its phase begins.
            image_dir: Where the finished image is kept, `BENCH_IMAGE_DIR` for the
                target suite. When it exists the build is not run again; the target suite still
                gets the commit.
            machine: The board's `machine=` tag, `BENCH_MACHINE`.
            priority: The job's labgrid priority, `BENCH_PRIORITY`.
            name: The job's labgrid name, on the run-started line as `name=<name>`.
            sha: The commit to build and test.
            skip_build: Skip `build`, `bundle` and the host suite; the target suite runs
                with `bench_candidate` `None`, against the board as it is.
            kind: `"test"` or `"run"`, for the run-started line only.
            pr: The PR a CI job names, appended to the run-started line as `pr=<n>`
                when given.
        """
        self.checkout = checkout
        self.result_dir = Path(result_dir)
        self.ref = ref
        self.set_name = set_name or ""
        self.skip_build = skip_build
        self.kind = kind
        self.pr = pr
        self.sha = sha
        self.builder = builder
        self.clone = clone
        self.image_dir = image_dir
        self.machine = machine
        self.priority = priority
        self.name = name

    def run(
        self,
        lg_env: str,
        pytest_args: list[str],
        holding: Callable[[str], contextlib.AbstractContextManager[None]],
        post: Callable[[CandidateFailure | None, Path], None] | None = None,
        begin: Callable[[BinaryIO], None] | None = None,
    ) -> None:
        """Check out the ref, run the hooks, then run both suites, logging every stage.

        Every hook and suite inherits `BENCH_SHA`, `BENCH_TREE`, `BENCH_SET`, `BENCH_IMAGE_DIR`,
        `BENCH_MACHINE` and `BENCH_PRIORITY`, and `BENCH_SKIP_BUILD` when skipping the build; the
        builder phase's steps also get `BENCH_HOLDS_BUILD`, and each suite gets `BENCH_RECORD_DIR`
        and `PYTHONUNBUFFERED` (see `_run_suite`). Unless skipping the build, or the image is kept,
        including by a job that finished it while this one waited for the builder, the builder
        phase runs in `builder`: `precondition`, `build`, `bundle` and the host suite. The board
        phase then runs in `checkout`: `precondition` and the target suite, which gets the commit as
        `--bench-candidate` unless the build was skipped. Every hook's and suite's output, and a
        `bench:` marker line per stage, land in `<result_dir>/<stamp>/bench.log`; nothing prints
        to the terminal. A precondition hook or pytest itself faulting, including a fixture erroring
        during setup or teardown, raises `BenchFailure`. Any other step raising (a dirty tree, git
        itself), or `post` raising (the run ends as `run error`), propagates unwrapped.

        Args:
            lg_env: Path to the labgrid env file (`--lg-env`).
            pytest_args: Arguments after `--`, passed to the target suite only.
            holding: Called with `"builder"` and with `"board"`;
                its context wraps that phase.
            post: Called in a
                `posted` stage when the run passes (with `None`) or a `CandidateFailure` ends it
                (with that failure), and with the run's own folder, before the `run passed|failed`
                line; the failure is then re-raised. A verdict of the board phase is posted
                while the board is still held; one of the builder phase, after the builder is
                released.
                None runs no `posted` stage. A `post` that raises ends the run as `run error`.
            begin: Called with the log right after the
                run-started line, before anything else.

        Raises:
            CandidateFailure: A `build`/`bundle` hook, or a test's own call (pytest exit 1),
                failed.
            Cancelled: `holding` raised it: the run ends with no `run <outcome>` line.
        """
        run_dir, log = self._open_log(self.result_dir)
        outcome = "error"
        try:
            try:
                pr = f" pr={self.pr}" if self.pr is not None else ""
                name = f" name={self.name}"
                self._mark(log, f"run started kind={self.kind} ref={self.ref}{pr}{name}")
                if begin is not None:
                    begin(log)
                builds = not self.skip_build and not self.image_dir.exists()
                if builds:
                    try:
                        with holding("builder"):
                            builds = self._build(log, run_dir)
                    except CandidateFailure as failure:
                        self._post(log, post, failure, run_dir)
                        raise
                with holding("board"):
                    try:
                        self._test_on_board(log, run_dir, lg_env, pytest_args, builds)
                    except CandidateFailure as failure:
                        self._post(log, post, failure, run_dir)
                        raise
                    self._post(log, post, None, run_dir)
            except CandidateFailure:
                outcome = "failed"
                raise
            outcome = "passed"
        except Cancelled:
            outcome = None
            raise
        finally:
            if outcome is not None:
                self._mark(log, f"run {outcome}")
            log.close()

    def _build(self, log: BinaryIO, run_dir: Path) -> bool:
        """Build in the builder's tree, holding the builder, unless the image is there by now.

        The image is made in `<image folder>.partial` and renamed only when the host suite has
        passed, so no folder that reads as a kept image is ever left half made.

        Args:
            log: The run's bench.log.
            run_dir: The run's folder.

        Returns:
            Whether it built; False when another job finished the image while this one waited.
        """
        if self.image_dir.exists():
            return False
        partial = self.image_dir.with_name(f"{self.image_dir.name}.partial")
        shutil.rmtree(partial, ignore_errors=True)
        partial.mkdir(parents=True)
        _, config, env, python = self._prepare(log, self.builder, partial, holds_build=True)
        with self._stage(log, "build"):
            self._run_hook(config.hooks["build"], env, self.builder, "build", log)
        with self._stage(log, "bundle"):
            self._run_hook(config.hooks["bundle"], env, self.builder, "bundle", log)
        with self._stage(log, "host_suite"):
            self._run_suite("host_suite", run_dir, config.host_suite, env, [], log, python)
        partial.rename(self.image_dir)
        return True

    def _test_on_board(self, log: BinaryIO, run_dir: Path, lg_env: str, pytest_args: list[str], built: bool) -> None:
        """Run `precondition` and the target suite in the board's checkout, holding the board.

        Args:
            log: The run's bench.log.
            run_dir: The run's folder.
            lg_env: Path to the labgrid env file.
            pytest_args: Arguments for the target suite.
            built: The builder phase ran; otherwise its stages are marked skipped.
        """
        commit, config, env, python = self._prepare(log, self.checkout, self.image_dir, holds_build=False)
        if not built:
            for stage in ("build", "bundle", "host_suite"):
                self._mark(log, f"stage {stage} skipped")
        candidate_args = [] if self.skip_build else [BENCH_CANDIDATE_OPTION, commit]
        target_args = ["--lg-env", lg_env, *candidate_args, *pytest_args]
        with self._stage(log, "target_suite"):
            self._run_suite("target_suite", run_dir, config.target_suite, env, target_args, log, python)

    def _prepare(
        self, log: BinaryIO, tree: Path, image_dir: Path, holds_build: bool
    ) -> tuple[str, Config, dict[str, str], str]:
        """Make `tree` if missing, check out the commit in it, load the layer's configuration there.

        Then make the tree's own environment (`_environment`), and run the layer's `precondition`
        hook.

        Args:
            log: The run's bench.log.
            tree: The builder or the board's checkout.
            image_dir: `BENCH_IMAGE_DIR` for the steps run in `tree`.
            holds_build: The steps run holding the builder: `BENCH_HOLDS_BUILD=1`.

        Returns:
            The commit, the configuration, the
            environment of every hook and suite run in `tree`, and the interpreter of the tree's
            own environment.
        """
        env = {
            **os.environ,
            BENCH_SHA: self.sha,
            BENCH_TREE: str(tree),
            BENCH_SET: self.set_name,
            BENCH_IMAGE_DIR: str(image_dir),
            BENCH_MACHINE: self.machine,
            BENCH_PRIORITY: str(self.priority),
        }
        if self.skip_build:
            env[BENCH_SKIP_BUILD] = "true"
        if holds_build:
            env[BENCH_HOLDS_BUILD] = "1"
        with self._stage(log, "checkout") as info:
            make_worktree(self.clone, tree, log)
            checkout_commit(tree, self.sha, log)
            config = Config.load(tree / "bench.toml")
            python = self._environment(log, tree, env)
            info["sha"] = self.sha
        with self._stage(log, "precondition"):
            self._run_hook(config.hooks["precondition"], env, tree, "precondition", log)
        return self.sha, config, env, python

    def _environment(self, log: BinaryIO, tree: Path, env: dict[str, str]) -> str:
        """Sync the tree's locked environment, and check that its pytest starts.

        Both run under `mise exec`, in `tree`, with `env` minus `PYTHONPATH`. A sync or a probe that
        exited nonzero raises `CandidateFailure`.

        Args:
            log: The run's bench.log.
            tree: The builder or the board's checkout.
            env: The environment of the hooks run in `tree`.

        Returns:
            The interpreter of the tree's own environment, `<tree>/.venv/bin/python`.
        """
        env = _candidate_env(env)
        python = str(tree / ".venv" / "bin" / "python")
        self._sync(log, tree, env)
        self._probe(log, tree, env, python)
        return python

    def _sync(self, log: BinaryIO, tree: Path, env: dict[str, str]) -> None:
        """Run `uv sync --locked` in `tree`, its output appended to `log`.

        Args:
            log: The run's bench.log.
            tree: The builder or the board's checkout.
            env: The environment, without `PYTHONPATH`.

        Raises:
            CandidateFailure: It exited nonzero.
        """
        command = ["mise", "exec", "--", "uv", "sync", "--locked"]
        code = _run_step(command, cwd=tree, env=env, stdout=log, stderr=subprocess.STDOUT)
        if code:
            raise CandidateFailure(f"the candidate's environment did not sync: exited {code}")

    def _probe(self, log: BinaryIO, tree: Path, env: dict[str, str], python: str) -> None:
        """Run `pytest --help` of the tree's environment, which loads every plugin.

        Its stdout is discarded and its stderr appended to `log`.

        Args:
            log: The run's bench.log.
            tree: The builder or the board's checkout.
            env: The environment, without `PYTHONPATH`.
            python: The interpreter of the tree's own environment.

        Raises:
            CandidateFailure: It exited nonzero.
        """
        command = [
            "mise",
            "exec",
            "--",
            python,
            "-m",
            "pytest",
            "--rootdir",
            str(tree),
            "-o",
            "addopts=",
            "--help",
        ]
        code = _run_step(command, cwd=tree, env=env, stdout=subprocess.DEVNULL, stderr=log)
        if code:
            raise CandidateFailure(f"pytest did not start in the candidate's environment: exited {code}")

    def _post(
        self,
        log: BinaryIO,
        post: Callable[[CandidateFailure | None, Path], None] | None,
        failure: CandidateFailure | None,
        run_dir: Path,
    ) -> None:
        """Call `post(failure, run_dir)` inside the `posted` stage; nothing when `post` is None.

        Args:
            log: The run's bench.log.
            post: The caller's posting step, or None.
            failure: What failed the candidate; None if it passed.
            run_dir: The run's folder.
        """
        if post is None:
            return
        with self._stage(log, "posted"):
            post(failure, run_dir)

    def _open_log(self, result_dir: Path) -> tuple[Path, BinaryIO]:
        """Create `result_dir/<stamp>/bench.log`, retrying with `-2`, `-3` on a collision.

        Args:
            result_dir: The records directory the run's folder goes in.

        Returns:
            The run's folder and its log, opened append-binary.
        """
        stamp = datetime.now(UTC).strftime(TIMESTAMP)
        suffix = 1
        while True:
            run_dir = Path(result_dir) / (stamp if suffix == 1 else f"{stamp}-{suffix}")
            try:
                run_dir.mkdir(parents=True)
                break
            except FileExistsError:
                suffix += 1
        return run_dir, open(run_dir / "bench.log", "ab+")

    def _mark(self, log: BinaryIO, text: str) -> None:
        """Append one `bench: <iso> <text>` line to the log.

        A leading newline goes first if the log doesn't already end in one.

        Args:
            log: The run's bench.log.
            text: The marker's text after the timestamp.
        """
        write_mark(log.fileno(), text)

    @contextmanager
    def _stage(self, log: BinaryIO, name: str) -> Generator[dict[str, str]]:
        """Bracket one stage with `started`/`passed`/`failed`/`error` lines.

        Args:
            log: The run's bench.log.
            name: The stage's name.

        Yields:
            dict[str, str]: A dict the body may set `sha` on, appended to the `passed` line.

        Raises:
            BaseException: Whatever the body raised, after logging it as the stage's
                failed/error line.
        """
        info: dict[str, str] = {}
        self._mark(log, f"stage {name} started")
        try:
            yield info
        except BaseException as exc:
            outcome = "failed" if isinstance(exc, CandidateFailure) else "error"
            reason = str(exc).splitlines()[0] if str(exc) else type(exc).__name__
            self._mark(log, f"stage {name} {outcome} reason={reason}")
            raise
        else:
            sha = f" sha={info['sha']}" if "sha" in info else ""
            self._mark(log, f"stage {name} passed{sha}")

    def _run_hook(self, command: str, env: dict[str, str], tree: Path, name: str, log: BinaryIO) -> None:
        """Run one configured hook in `tree`, its output appended to `log`.

        Args:
            command: The hook's shell command line.
            env: The subprocess environment.
            tree: The working directory.
            name: The hook's name, for the raised failure's message; `precondition` fails as
                the bench's, `build` and `bundle` as the candidate's.
            log: The run's bench.log.

        Raises:
            BenchFailure: `precondition` exited nonzero.
            CandidateFailure: `build` or `bundle` exited nonzero.
        """
        code = _run_step(command, shell=True, cwd=tree, env=env, stdout=log, stderr=subprocess.STDOUT)
        if code and name == "precondition":
            raise BenchFailure(f"{name} exited {code}")
        if code:
            raise CandidateFailure(f"{name} exited {code}")

    def _run_suite(
        self,
        stage: str,
        run_dir: Path,
        suite: str,
        env: dict[str, str],
        extra_args: list[str],
        log: BinaryIO,
        python: str,
    ) -> None:
        """Run pytest on one suite directory of `BENCH_TREE`, its output appended to `log`.

        The suite's records go in `<run folder>/<stage>/` (`BENCH_RECORD_DIR`).
        The suite runs unbuffered and with `--capture=tee-sys`, so its output reaches `log` live.

        Args:
            stage: The stage's name, which names the suite's record folder.
            run_dir: The run's folder; the suite's records go in `run_dir/<stage>/`.
            suite: The suite's path, relative to `BENCH_TREE`, the tree it runs in and
                pytest's rootdir; the checkout when the environment names none.
            env: The subprocess environment.
            extra_args: Extra pytest arguments, after the fixed ones.
            log: The run's bench.log.
            python: The interpreter of the tree's own environment, which runs pytest under
                `mise exec`.

        Raises:
            CandidateFailure: pytest exited 1 -- a test's own call failed.
            BenchFailure: pytest exited anything else nonzero -- interrupted, internal error,
                usage error, no tests collected, or a fixture erroring during setup or teardown
                (`plugin.py` substitutes its own exit status whenever the session reports an
                error).
        """
        tree = Path(env.get(BENCH_TREE, self.checkout))
        command = [
            "mise",
            "exec",
            "--",
            python,
            "-m",
            "pytest",
            suite,
            "--rootdir",
            str(tree),
            "-o",
            "addopts=",
            "--capture=tee-sys",
            *extra_args,
        ]
        suite_env = {
            **_candidate_env(env),
            "PYTHONUNBUFFERED": "1",
            BENCH_RECORD_DIR: str((run_dir / stage).resolve()),
        }
        code = _run_step(command, cwd=tree, env=suite_env, stdout=log, stderr=subprocess.STDOUT)
        if code == 1:
            raise CandidateFailure(f"{suite} failed")
        if code != 0:
            raise BenchFailure(f"{suite} pytest exited {code}")
