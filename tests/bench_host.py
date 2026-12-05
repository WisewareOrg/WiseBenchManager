"""A bench host for whole jobs: a real labgrid coordinator, a toy layer, the bench's state folder.

Nothing labgrid-shaped is faked. The coordinator is labgrid's own, on a free local port, read and
driven through `labgrid-client` as the owner would. The toy layer is a git repository whose hooks
and suites append one JSON line per step to a log outside every tree. The bench runs as its
installed `bench` command against a copy of the package outside the state folder, so the
detached job it starts runs the code under test.
"""

import contextlib
import functools
import inspect
import json
import os
import shutil
import signal
import socket
import subprocess
import sys
import uuid
from collections.abc import Callable, Generator
from dataclasses import dataclass
from pathlib import Path
from types import FunctionType
from typing import Any, Self

import pytest
from helpers import git, head_sha, repo_with_one_commit, worktrees
from tenacity import (
    RetryCallState,
    Retrying,
    retry_if_exception_type,
    retry_if_result,
    stop_after_delay,
    wait_fixed,
)

import wisebench
from wisebench.lab import bench_run, check

BIN = Path(sys.executable).parent
MACHINE = "raspberrypi0-wifi"
GITHUB_REPO = "acme/layer"


def _package_dir() -> Path:
    """The directory of the package under test, as the import system found it.

    Returns:
        The `wisebench` package's directory.
    """
    spec = wisebench.__spec__
    assert spec is not None, "wisebench is an imported module"
    assert spec.origin is not None, "wisebench is imported from a file"
    return Path(spec.origin).parent


def eventually(seconds: float = 30) -> Retrying:
    """A tenacity loop that retries an `AssertionError` every 0.1 s for `seconds`, then reraises.

    Args:
        seconds: How long to keep retrying.

    Returns:
        The loop, to iterate over.
    """
    return Retrying(
        stop=stop_after_delay(seconds),
        wait=wait_fixed(0.1),
        retry=retry_if_exception_type(AssertionError),
        reraise=True,
    )


def until[T](read: Callable[[], T], holds: Callable[[T], bool], seconds: float) -> T:
    """Call `read` every 0.1 s until its result `holds`, for at most `seconds`; the last result.

    Args:
        read: Reads the value.
        holds: Whether a value is the one waited for.
        seconds: How long to keep reading.

    Returns:
        The last value `read` returned.
    """

    def last(state: RetryCallState) -> T:
        """The last attempt's result, once the time is up.

        Args:
            state: The retry's state at the stop.

        Returns:
            What `read` returned the last time.
        """
        assert state.outcome is not None, "a retry that gave up has an outcome"
        return state.outcome.result()

    waiting = Retrying(
        stop=stop_after_delay(seconds),
        wait=wait_fixed(0.1),
        retry=retry_if_result(lambda result: not holds(result)),
        retry_error_callback=last,
    )
    return waiting(read)


@dataclass(frozen=True)
class Reservation:
    """One reservation as `labgrid-client reservations` lists it.

    Attributes:
        token: The reservation's token.
        user: The user part of its owner, `<host>/<user>`.
        state: `waiting`, `allocated`, `acquired`, ...
        prio: Its priority; labgrid lists it only when it is not 0.
        filters: Its `main` filter, key to value.
        created: When it was made, as labgrid prints it; sorts in time order.
    """

    token: str
    user: str
    state: str
    prio: float
    filters: dict[str, str]
    created: str


class Coordinator:
    """A running `labgrid-coordinator`, driven through `labgrid-client`.

    Attributes:
        address: `host:port` it listens on.
        process: The `labgrid-coordinator` process.
    """

    address: str
    process: subprocess.Popen[bytes]

    def __init__(self, address: str, process: subprocess.Popen[bytes]) -> None:
        """A coordinator already started.

        Args:
            address: `host:port` it listens on.
            process: The `labgrid-coordinator` process.
        """
        self.address = address
        self.process = process

    @classmethod
    @contextlib.contextmanager
    def started(cls, directory: Path) -> Generator[Self]:
        """Start a coordinator in `directory` on a free port; stop it on exit.

        Args:
            directory: Where it runs and writes `coordinator.log`; made here.

        Yields:
            Self: The running coordinator.
        """
        directory.mkdir(parents=True)
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        address = f"127.0.0.1:{port}"
        with (directory / "coordinator.log").open("w") as log:
            process = subprocess.Popen(
                [BIN / "labgrid-coordinator", "-l", address],
                cwd=directory,
                stdout=log,
                stderr=subprocess.STDOUT,
            )
            running = cls(address, process)
            try:
                for attempt in eventually(20):
                    with attempt:
                        assert running.answers(), f"the coordinator at {running.address} answers"
                yield running
            finally:
                process.terminate()
                try:
                    process.wait(5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()

    def stop(self) -> None:
        """Stop the coordinator, as a crash would."""
        self.process.kill()
        self.process.wait()

    def client(self, *args: str, user: str = "owner") -> str:
        """Run `labgrid-client <args>` as `user`; its stdout. Fails the test on a nonzero exit.

        Args:
            *args: The arguments of `labgrid-client`.
            user: The `LG_USERNAME` it runs as.

        Returns:
            Its stdout.
        """
        env = {**os.environ, "LG_COORDINATOR": self.address, "LG_USERNAME": user}
        return subprocess.run(
            [BIN / "labgrid-client", *args], env=env, capture_output=True, text=True, check=True
        ).stdout

    def answers(self) -> bool:
        """Whether the coordinator answers a `places` call.

        Returns:
            True if `labgrid-client places` exits 0.
        """
        try:
            self.client("places")
        except subprocess.CalledProcessError:
            return False
        return True

    def create_place(self, name: str, **tags: str) -> None:
        """Create a place, tagged as given, as the owner does with `create` and `set-tags`.

        Args:
            name: The place's name.
            **tags: Its tags, key to value.
        """
        self.client("-p", name, "create")
        if tags:
            self.client("-p", name, "set-tags", *(f"{key}={value}" for key, value in tags.items()))

    def hold(self, place: str, user: str = "someone") -> None:
        """Acquire `place` as `user`, someone who is not the bench.

        Args:
            place: The place's name.
            user: Who acquires it.
        """
        self.client("-p", place, "acquire", user=user)

    def release(self, place: str, user: str = "someone") -> None:
        """Release `place`, held by `user`.

        Args:
            place: The place's name.
            user: Who holds it.
        """
        self.client("-p", place, "release", user=user)

    def holder(self, place: str) -> str | None:
        """The `<host>/<user>` holding `place`, or None.

        Args:
            place: The place's name.

        Returns:
            The holder, or None when the place is free.

        Raises:
            RuntimeError: `show` of the place printed no `acquired` line.
        """
        for line in self.client("-p", place, "show").splitlines():
            key, _, value = line.strip().partition(": ")
            if key == "acquired":
                return None if value == "None" else value
        raise RuntimeError(f"`show` of {place} has no acquired line")

    def reservations(self) -> list[Reservation]:
        """Every reservation the coordinator holds, as `Reservation`s.

        Returns:
            The reservations, in the order `labgrid-client reservations` lists them.
        """
        found: list[dict[str, Any]] = []
        fields: dict[str, Any] | None = None
        section: str | None = None
        for line in self.client("reservations").splitlines():
            if line.startswith("Reservation '"):
                fields = {"filters": {}}
                section = None
                found.append(fields)
                continue
            key, _, value = line.strip().partition(":")
            value = value.strip()
            if line.startswith("  ") and not line.startswith("    "):
                section = key
            if key == "main" and section == "filters":
                assert fields is not None, "a reservation field follows its header"
                fields["filters"] = dict(pair.split("=", 1) for pair in value.split())
            elif key in ("owner", "token", "state", "prio", "created"):
                assert fields is not None, "a reservation field follows its header"
                fields[key] = value
        return [
            Reservation(
                token=each["token"],
                user=each["owner"].split("/", 1)[1],
                state=each["state"],
                prio=float(each.get("prio", "0")),
                filters=each["filters"],
                created=each["created"],
            )
            for each in found
        ]

    def reservations_once(self, holds: Callable[[list[Reservation]], bool], seconds: float = 30) -> list[Reservation]:
        """Wait up to `seconds` for the reservations to satisfy `holds`; the last ones read.

        Args:
            holds: Whether the reservations read are the ones waited for.
            seconds: How long to keep reading.

        Returns:
            The last reservations read.
        """
        return until(self.reservations, holds, seconds)

    def cancel(self, token: str) -> None:
        """Cancel a reservation by its token, as the owner cancels a job.

        Args:
            token: The reservation's token.
        """
        self.client("cancel-reservation", token)


_TOY_PYPROJECT = """[project]
name = "layer"
version = "0"
requires-python = ">=3.13"

[dependency-groups]
dev = ["wisebench", "pytest"]

[tool.uv]
package = false

[tool.uv.sources]
wisebench = {{ git = "{url}", tag = "{tag}" }}
"""


def _toy_uv(*args: str, cwd: Path, offline: bool, cache: Path) -> None:
    """Run `mise exec -- uv <args>` in `cwd`, against `cache`.

    Args:
        *args: The arguments of `uv`.
        cwd: The directory it runs in.
        offline: Whether it runs with `UV_OFFLINE=1`.
        cache: The uv cache directory.
    """
    env = {**os.environ, "UV_CACHE_DIR": str(cache)}
    if offline:
        env["UV_OFFLINE"] = "1"
    subprocess.run(["mise", "exec", "--", "uv", *args], cwd=cwd, env=env, check=True, capture_output=True)


class ToyWorld:
    """What every toy layer pins, made once per test session: the session's only network phase.

    A scratch WiseBenchManager repository holds the package under test, tagged `v9.9.9` and,
    on a later commit, `v9.9.10`. A template project depends on it by tag; `uv lock` and one
    `uv sync --locked` there read PyPI once and fill `cache` with every wheel and the build
    environment, so each toy layer's job syncs `UV_OFFLINE=1` from it. The `v9.9.10` lock is made
    offline from that cache.

    Attributes:
        cache: The uv cache the jobs read.
        wisebench: The scratch WiseBenchManager repository.
        pyprojects: Each tag's `pyproject.toml` text, which `ToyLayer` commits.
        locks: Each tag's `uv.lock` text, which `ToyLayer` commits.
    """

    cache: Path
    wisebench: Path
    pyprojects: dict[str, str]
    locks: dict[str, str]

    def __init__(self, root: Path) -> None:
        """Make the world: the scratch repository, the template projects and the filled cache.

        Args:
            root: An empty directory the world is made in.
        """
        self.cache = root / "uv-cache"
        self.wisebench = root / "wisebench"
        package = _package_dir()
        self.wisebench.mkdir()
        shutil.copytree(
            package,
            self.wisebench / "wisebench",
            ignore=shutil.ignore_patterns("__pycache__"),
        )
        shutil.copy(package.parent / "pyproject.toml", self.wisebench / "pyproject.toml")
        repo_with_one_commit(self.wisebench)
        git(self.wisebench, "add", "-A")
        git(self.wisebench, "commit", "-q", "-m", "the package under test")
        git(self.wisebench, "tag", "v9.9.9")
        (self.wisebench / "bump.txt").write_text("bump\n")
        git(self.wisebench, "add", "bump.txt")
        git(self.wisebench, "commit", "-q", "-m", "a bump")
        git(self.wisebench, "tag", "v9.9.10")
        self.pyprojects, self.locks = {}, {}
        for tag, offline in (("v9.9.9", False), ("v9.9.10", True)):
            template = root / f"template-{tag}"
            template.mkdir()
            self.pyprojects[tag] = _TOY_PYPROJECT.format(url=f"file://{self.wisebench}", tag=tag)
            (template / "pyproject.toml").write_text(self.pyprojects[tag])
            _toy_uv("lock", cwd=template, offline=offline, cache=self.cache)
            if not offline:
                _toy_uv("sync", "--locked", cwd=template, offline=False, cache=self.cache)
            self.locks[tag] = (template / "uv.lock").read_text()


@dataclass(frozen=True)
class Step:
    """One logged step of the toy layer.

    Attributes:
        step: `precondition`, `build`, `bundle`, `host_suite` or `target_suite`.
        cwd: The directory it ran in.
        head: The commit checked out there.
        env: The `BENCH_*` variables it saw, and `TOY_MISE` if the layer's `mise.toml` applied.
        args: A suite's pytest arguments; empty for a hook.
        time: When it ran, in seconds since the epoch.
    """

    step: str
    cwd: str
    head: str
    env: dict[str, str]
    args: list[str]
    time: float


class ToyLayer:
    """A layer repository whose hooks and suites log each step and do what a control file says.

    Every step appends `{step, cwd, head, env, args}` to `log`: `env` holds the `BENCH_*`
    variables it saw, `args` the pytest arguments of a suite. `control` maps a step to `fail`
    (a hook exits 1, a suite's test fails), `fault` (a suite's pytest exits 3) or `overrun` (a
    suite's test sends the job, its pytest's parent, the `SIGALRM` a hold past its limit gets,
    then sleeps), `killed` (a suite's test kills the job with `SIGKILL`, then passes), `hang`
    (a suite's test sleeps a minute) or `overrun with a child` (the first time only: the step
    starts a child that logs `term <time>` and, a second later, `exit <time>` to `child.log` on
    `SIGTERM`, then sends the job `SIGALRM` and sleeps); every other step passes. The bundle
    hook writes `candidate.raucb` into `BENCH_IMAGE_DIR`. The layer is a locked uv project whose
    `dev` group pins `wisebench` by `tag = "v9.9.9"` from the session's `ToyWorld`; `bump_pin`
    commits the pin at `v9.9.10`.

    Attributes:
        origin: The repository.
        sha: Its first commit with the toy's hooks and suites.
        world: The session's, whose pins the layer commits.
    """

    origin: Path
    sha: str
    world: ToyWorld

    def __init__(self, directory: Path, world: ToyWorld) -> None:
        """Make the repository, with its hooks, suites and one commit.

        Args:
            directory: Where the repository, `origin`, and the log and control files go.
            world: The session's, which holds the pin the layer commits.
        """
        self.world = world
        self.origin = directory / "origin"
        self.log = directory / "steps.jsonl"
        self.control = directory / "control.json"
        self.origin.mkdir(parents=True)
        repo_with_one_commit(self.origin)
        tools = self.origin / "tools"
        tools.mkdir()
        (tools / "step.py").write_text(
            _STEP.format(log=str(self.log), control=str(self.control), job=bench_run.__name__)
        )
        hook = f"{sys.executable} tools/step.py"
        (self.origin / "bench.toml").write_text(
            "[hooks]\n"
            f'precondition = "{hook} precondition"\n'
            f'build = "{hook} build"\n'
            f'bundle = "{hook} bundle && touch \\"$BENCH_IMAGE_DIR/candidate.raucb\\""\n'
            "[tests]\n"
            'host_suite = "host_suite"\n'
            'target_suite = "target_suite"\n'
        )
        (self.origin / "mise.toml").write_text('[env]\nTOY_MISE = "applied"\n')
        (self.origin / "pyproject.toml").write_text(world.pyprojects["v9.9.9"])
        (self.origin / "uv.lock").write_text(world.locks["v9.9.9"])
        (self.origin / ".gitignore").write_text(".venv/\n")
        for suite in ("host_suite", "target_suite"):
            (self.origin / suite).mkdir()
            (self.origin / suite / f"test_{suite}.py").write_text(_SUITE.format(step=suite))
        git(self.origin, "add", ".")
        git(self.origin, "commit", "-q", "-m", "toy layer")
        self.sha = head_sha(self.origin)

    def commit(self, subject: str) -> str:
        """Add a commit to the layer; its sha.

        Args:
            subject: The commit's subject.

        Returns:
            The new commit's sha.
        """
        with (self.origin / "commits.txt").open("a") as commits:
            commits.write(f"{subject}\n")
        git(self.origin, "add", "commits.txt")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def bump_pin(self, subject: str) -> str:
        """Commit the pin moved to `tag = "v9.9.10"`, with its lock, as `subject`; its sha.

        Args:
            subject: The commit's subject.

        Returns:
            The new commit's sha.
        """
        (self.origin / "pyproject.toml").write_text(self.world.pyprojects["v9.9.10"])
        (self.origin / "uv.lock").write_text(self.world.locks["v9.9.10"])
        git(self.origin, "add", "pyproject.toml", "uv.lock")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def set_hook(self, name: str, command: str, subject: str) -> str:
        """Replace hook `name`'s command in `bench.toml` and commit it as `subject`; its sha.

        Args:
            name: The hook's name.
            command: Its new command.
            subject: The commit's subject.

        Returns:
            The new commit's sha.
        """
        toml = self.origin / "bench.toml"
        lines = toml.read_text().splitlines(keepends=True)
        replaced = [f'{name} = "{command}"\n' if line.startswith(f"{name} = ") else line for line in lines]
        assert replaced != lines, f"bench.toml has no hook {name}"
        toml.write_text("".join(replaced))
        git(self.origin, "add", "bench.toml")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def clone_to(self, path: Path) -> None:
        """Clone the layer to `path`: a working copy of the owner's, apart from the bench's.

        Args:
            path: Where the clone goes.
        """
        path.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(["git", "clone", "-q", str(self.origin), str(path)], check=True, capture_output=True)

    def make(self, **outcomes: str) -> None:
        """Make the named steps `fail` or `fault` in every run from here on.

        Args:
            **outcomes: Each step's outcome, as the control file names it.
        """
        self.control.write_text(json.dumps(outcomes))

    def child_events(self) -> list[tuple[str, float]]:
        """The `(event, time)` lines the `overrun with a child` step's child logged.

        Returns:
            The events, in order; empty if the child logged none.
        """
        log = self.log.with_name("child.log")
        if not log.exists():
            return []
        lines = [line.split() for line in log.read_text().splitlines()]
        return [(event, float(when)) for event, when in lines]

    def steps(self) -> list[Step]:
        """Every step logged so far, in order, as `Step`s.

        Returns:
            The steps.
        """
        if not self.log.exists():
            return []
        return [Step(**json.loads(line)) for line in self.log.read_text().splitlines()]


_STEP = '''"""Log one step of the toy layer, and do what the control file says."""
import json
import os
import signal
import subprocess
import sys
import time
from pathlib import Path

LOG = Path({log!r})
CONTROL = Path({control!r})


def record(step, args=()):
    head = subprocess.run(
        ["git", "rev-parse", "HEAD"], capture_output=True, text=True
    ).stdout.strip()
    seen = ("TOY_MISE",)
    env = {{
        key: value for key, value in os.environ.items() if key.startswith("BENCH_") or key in seen
    }}
    with LOG.open("a") as log:
        line = {{
            "step": step, "cwd": os.getcwd(), "head": head, "env": env, "args": list(args),
            "time": time.time(),
        }}
        log.write(json.dumps(line) + "\\n")
    outcome = json.loads(CONTROL.read_text()).get(step, "pass") if CONTROL.exists() else "pass"
    if outcome == "overrun":
        os.kill(os.getppid(), signal.SIGALRM)
        time.sleep(60)
    if outcome == "killed":
        os.kill(os.getppid(), signal.SIGKILL)
    if outcome == "hang":
        time.sleep(60)
    if outcome == "overrun with a child":
        outcome = "pass"
        once = LOG.with_name("overran")
        if not once.exists():
            once.touch()
            subprocess.Popen(["sh", "-c", CHILD.format(log=LOG.with_name("child.log"))])
            time.sleep(0.5)
            os.kill(job(), signal.SIGALRM)
            time.sleep(60)
    return outcome


CHILD = (
    "trap 'echo term $(date +%s.%N) >> {{log}}; sleep 1; echo exit $(date +%s.%N) >> {{log}}; "
    "exit 0' TERM; while :; do sleep 0.1; done"
)


def job():
    """The pid of the job above this step: the nearest ancestor running the job module."""
    pid = os.getppid()
    while pid > 1:
        if b"{job}" in Path(f"/proc/{{pid}}/cmdline").read_bytes():
            return pid
        pid = int(Path(f"/proc/{{pid}}/stat").read_text().rsplit(")", 1)[1].split()[1])
    raise RuntimeError("no job above this step")


if __name__ == "__main__":
    sys.exit(0 if record(sys.argv[1]) == "pass" else 1)
'''

_SUITE = """import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "tools"))
from step import record


def test_{step}(request):
    outcome = record("{step}", request.config.invocation_params.args)
    if outcome == "fault":
        pytest.exit("toy fault", returncode=3)
    assert outcome == "pass"
"""


class BenchHost:
    """The bench's state folder, the `bench` command, and the jobs it starts.

    A copy of the package under test, kept apart from the state folder, is found first through
    `PYTHONPATH`, so a job the bench starts in the background runs it. `systemctl` on the bench's
    `PATH` is a stub logging its arguments, so no job reaches the host's timers. Jobs sync the
    toy layer's environment offline from the session's uv cache. Every process
    the bench starts carries a marker in its environment; `jobs()` finds them by it. All three
    are set in this process's environment, so a job the bench starts from inside the test
    process, as a tick does, carries them too.

    Attributes:
        layer: The toy layer a test makes the bench's repository from; set by the one that needs it.
    """

    layer: ToyLayer

    def __init__(self, root: Path, scratch: Path, monkeypatch: pytest.MonkeyPatch, world: ToyWorld) -> None:
        """Set up the bench's environment: the package copy, the stubs and the markers.

        Args:
            root: The bench's state folder.
            scratch: A directory outside the state folder for the stubs, their logs and the package
                copy.
            monkeypatch: Restores the environment at teardown.
            world: The session's, whose uv cache the jobs read.
        """
        self.root = root
        name, value = "WISEBENCH_TEST_JOB", uuid.uuid4().hex
        self.marker = f"{name}={value}"
        package = _package_dir()
        copy = scratch / "job-package"
        shutil.copytree(
            package,
            copy / "wisebench",
            dirs_exist_ok=True,
            ignore=shutil.ignore_patterns("__pycache__"),
        )
        stubs = scratch / "stub-bin"
        stubs.mkdir()
        self.systemctl = stubs / "systemctl"
        self.systemctl_log = scratch / "systemctl.log"
        self.systemctl.write_text(f'#!/bin/sh\necho "$*" >> {self.systemctl_log}\n')
        self.systemctl.chmod(0o755)
        job_process = Path(__file__).parent / "job_process"
        monkeypatch.setenv("PYTHONPATH", os.pathsep.join([str(copy), str(job_process)]))
        monkeypatch.setenv("PATH", f"{stubs}{os.pathsep}{os.environ['PATH']}")
        monkeypatch.setenv(name, value)
        monkeypatch.setenv("UV_CACHE_DIR", str(world.cache))
        monkeypatch.setenv("UV_OFFLINE", "1")

    def board(self, name: str) -> Path:
        """The folder of board `name`.

        Args:
            name: The board's name.

        Returns:
            The folder.
        """
        return self.root / "boards" / name

    def open_board(self, name: str) -> None:
        """Give board `name` its access file, naming its place; the bench makes the rest.

        Args:
            name: The board's name.
        """
        board = self.board(name)
        board.mkdir(parents=True)
        (board / "env.yaml").write_text(
            f"targets:\n  main:\n    resources:\n      RemotePlace:\n        name: {name}\n"
        )

    def add_board(self, name: str, layer: ToyLayer) -> None:
        """Open board `name`, with the project clone and the board's worktree of it made.

        Args:
            name: The board's name.
            layer: The layer the clone is made from.
        """
        self.open_board(name)
        self.add_worktree(layer, self.board(name) / "checkout")

    def add_builder(self, layer: ToyLayer) -> None:
        """Make the project clone and `builder/`, its worktree.

        Args:
            layer: The layer the clone is made from.
        """
        self.add_worktree(layer, self.root / "builder")

    @property
    def clone(self) -> Path:
        """`<state>/clone`, the one clone of the project."""
        return self.root / "clone"

    def add_clone(self, layer: ToyLayer) -> None:
        """Make the project clone of `layer`, with no tree checked out, unless it is there.

        Args:
            layer: The layer the clone is made from.
        """
        if not self.clone.exists():
            subprocess.run(
                ["git", "clone", "-q", "--no-checkout", str(layer.origin), str(self.clone)],
                check=True,
                capture_output=True,
            )

    def add_worktree(self, layer: ToyLayer, path: Path) -> None:
        """Make the clone of `layer` if it is missing, then a detached worktree of it at `path`.

        Args:
            layer: The layer the clone is made from.
            path: Where the worktree goes.
        """
        self.add_clone(layer)
        subprocess.run(
            ["git", "-C", str(self.clone), "worktree", "add", "-q", "--detach", str(path)],
            check=True,
            capture_output=True,
        )

    def serve_origin_as_github(self, layer: ToyLayer, repo: str = GITHUB_REPO) -> None:
        """Make git read the ssh URL of `repo` on GitHub from `layer`'s origin.

        The bench clones `git@github.com:<repo>.git`; git's own `url.insteadOf`, set in the test's
        HOME, sends that URL to the local origin.

        Args:
            layer: The layer whose origin answers.
            repo: The GitHub repository, `owner/name`.
        """
        gitconfig = Path.home() / ".gitconfig"
        gitconfig.write_text(f'[url "{layer.origin}"]\n\tinsteadOf = git@github.com:{repo}.git\n')

    def worktrees(self) -> set[Path]:
        """The paths of every tree the clone has, itself included, as `git worktree list` says.

        Returns:
            The resolved paths.
        """
        return worktrees(self.clone)

    def image(self, sha: str, machine: str = MACHINE) -> Path:
        """The folder a finished image of `sha` for `machine` is kept in.

        Args:
            sha: The commit the image was built from.
            machine: The board type.

        Returns:
            The folder.
        """
        return self.root / "images" / sha / machine

    def records(self, board: str) -> list[Path]:
        """Every run's `bench.log` in board `board`'s records.

        Args:
            board: The board's name.

        Returns:
            The paths, sorted.
        """
        return sorted((self.board(board) / "records").glob("*/bench.log"))

    def disabled(self, board: str) -> Path:
        """Board `board`'s `DISABLED` file.

        Args:
            board: The board's name.

        Returns:
            The path, whether or not the file exists.
        """
        return self.board(board) / "records" / "DISABLED"

    def hold_record(self, place: str) -> str | None:
        """The text of `place`'s hold record, `<state>/holds/<place>`; None when there is none.

        Args:
            place: The place's name.

        Returns:
            The record's text, or None.
        """
        record = self.root / "holds" / place
        return record.read_text() if record.exists() else None

    def hold_records(self) -> list[str]:
        """The places whose hold record is in `<state>/holds/`, sorted.

        Returns:
            The places' names.
        """
        return sorted(path.name for path in (self.root / "holds").glob("*"))

    def make_systemctl_fail(self) -> None:
        """Make every `systemctl` call a job makes log its arguments and exit 1."""
        self.systemctl.write_text(f'#!/bin/sh\necho "$*" >> {self.systemctl_log}\necho "no $1" >&2\nexit 1\n')

    def systemctl_calls(self) -> list[str]:
        """The arguments of every `systemctl` call a job made, one string each.

        Returns:
            The calls, in order.
        """
        if not self.systemctl_log.exists():
            return []
        return self.systemctl_log.read_text().splitlines()

    def run(self, *args: str) -> subprocess.CompletedProcess[str]:
        """Run the installed `bench` command with `args`; the finished `CompletedProcess`.

        Args:
            *args: The arguments of `bench`.

        Returns:
            The finished process, its output as text.
        """
        return subprocess.run(
            [BIN / "bench", *args],
            cwd=self.root.parent,
            capture_output=True,
            text=True,
            timeout=60,
        )

    def jobs(self) -> list[int]:
        """The pids of every live process the bench started.

        Returns:
            The pids.
        """
        needle = self.marker.encode() + b"\0"
        found = []
        for proc in Path("/proc").iterdir():
            if not proc.name.isdigit():
                continue
            try:
                if needle in (proc / "environ").read_bytes():
                    found.append(int(proc.name))
            except OSError:
                continue
        return found

    def jobs_after_waiting(self, seconds: float = 60) -> list[int]:
        """Wait up to `seconds` for every process the bench started to end; those still alive.

        Args:
            seconds: How long to wait.

        Returns:
            The pids still alive.
        """
        return until(self.jobs, lambda alive: not alive, seconds)

    def job_pids(self) -> list[int]:
        """The pids of the live jobs themselves, `python -m <the job module>`.

        Returns:
            The pids.
        """
        found = []
        for pid in self.jobs():
            try:
                argv = Path(f"/proc/{pid}/cmdline").read_bytes().split(b"\0")
            except OSError:
                continue
            if bench_run.__name__.encode() in argv:
                found.append(pid)
        return found

    def job_arguments(self) -> list[dict[str, Any]]:
        """The arguments of each live job, decoded from the JSON its command line carries.

        Returns:
            One decoded argument object per job.
        """
        found = []
        for pid in self.jobs():
            try:
                argv = Path(f"/proc/{pid}/cmdline").read_bytes().split(b"\0")[:-1]
            except OSError:
                continue
            if bench_run.__name__.encode() in argv:
                found.append(json.loads(argv[-1]))
        return found

    def kill_jobs(self) -> None:
        """Kill every process the bench started and is still alive."""
        for pid in self.jobs():
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)


REAL_CHECK = type("RealCheck", (), dict(vars(check.Check)))


class GitHub:
    """The merge queue and the check runs on its commits, as the tick's `Check` sees them.

    In this process; `serve_jobs` fakes `complete` in the jobs the bench starts too.

    Attributes:
        entries: The merge queue, `{pr, title, sha}` each.
        runs: `(sha, check name)` of every check run on a commit.
        started: `(sha, check name)` of every check run `start` made; its id is its place in
            `runs`, counted from 1.
        completed: `(check name, check_id, conclusion, title, summary)` of every `complete`.
    """

    entries: list[dict[str, Any]]
    runs: list[tuple[str, str]]
    started: list[tuple[str, str]]
    completed: list[tuple[str, int, str, str, str]]

    def __init__(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """Replace `Check`'s methods with the fakes.

        Args:
            monkeypatch: Restores `Check` at teardown.
        """
        self.entries, self.runs, self.started, self.completed = [], [], [], []
        self.monkeypatch = monkeypatch
        self.rules: Path | None = None
        github = self

        def __init__(
            self: Any, repo: str, app_id: int, private_key: str | os.PathLike[str], check: str, machine: str
        ) -> None:
            """Name the check run, as the real `Check` does.

            Args:
                self: The `Check` being built.
                repo: The repository, `owner/name`.
                app_id: The GitHub App's id.
                private_key: The App's key.
                check: The check run's base name.
                machine: The board type.
            """
            self.name = f"{check} ({machine})"

        def merge_queue(self: Any) -> list[dict[str, Any]]:
            """The merge queue the test set.

            Args:
                self: The `Check`.

            Returns:
                A copy of each entry.
            """
            return [dict(entry) for entry in github.entries]

        def posted(self: Any, sha: str) -> bool:
            """Whether a check run of this name is on `sha`.

            Args:
                self: The `Check`.
                sha: The commit.

            Returns:
                True if one was posted.
            """
            return (sha, self.name) in github.runs

        def start(self: Any, sha: str) -> int:
            """Post a check run on `sha`.

            Args:
                self: The `Check`.
                sha: The commit.

            Returns:
                The run's id, its place in `runs`, counted from 1.
            """
            github.runs.append((sha, self.name))
            github.started.append((sha, self.name))
            return len(github.runs)

        def complete(self: Any, check_id: int, conclusion: str, title: str, summary: str) -> None:
            """Record the verdict.

            Args:
                self: The `Check`.
                check_id: The run's id.
                conclusion: `success` or `failure`.
                title: The verdict's title.
                summary: The verdict's text.
            """
            github.completed.append((self.name, check_id, conclusion, title, summary))

        for fake in (__init__, merge_queue, posted, start, complete):
            monkeypatch.setattr(check.Check, fake.__name__, _bound_to_the_real(fake), raising=False)

    def serve_jobs(self, directory: Path, pause: float = 0, fails: str | None = None) -> None:
        """Fake GitHub inside the jobs the bench starts from here on, as `job_process` describes.

        Args:
            directory: Where the rules file and the record of completions go.
            pause: Seconds each `complete` waits before it answers.
            fails: What a `complete` raises after its pause; None answers.
        """
        self.rules = directory / "github.json"
        self.rules.write_text(json.dumps({"pause": pause, "fails": fails}))
        self.monkeypatch.setenv("WISEBENCH_FAKE_GITHUB", str(self.rules))

    def completed_in_jobs(self) -> list[tuple[Any, ...]]:
        """`(check name, check_id, conclusion, title, summary)` of every `complete` a job made.

        Returns:
            The calls, in order, as the jobs logged them.
        """
        log = Path(f"{self.rules}.completed")
        if not log.exists():
            return []
        return [tuple(json.loads(line)) for line in log.read_text().splitlines()]


def _bound_to_the_real(fake: FunctionType) -> Callable[..., Any]:
    """`fake`, refusing any call the real `Check` method of its name would refuse.

    Args:
        fake: The stand-in for a `Check` method.

    Returns:
        The stand-in, checking each call's arguments against the real method's signature.
    """
    real = inspect.signature(getattr(REAL_CHECK, fake.__name__))

    @functools.wraps(fake)
    def bound(*args: Any, **kwargs: Any) -> Any:
        """Check the arguments against the real signature, then call the stand-in.

        Args:
            *args: The call's positional arguments.
            **kwargs: The call's keyword arguments.

        Returns:
            What the stand-in returns.
        """
        real.bind(*args, **kwargs)
        return fake(*args, **kwargs)

    return bound
