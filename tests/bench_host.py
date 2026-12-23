"""A bench host for whole jobs: a real labgrid coordinator, a layer mock, the bench's state folder.

Nothing labgrid-shaped is mocked. The coordinator is labgrid's own, on a free local port, read and
driven through `labgrid-client` as the owner would. The layer mock is a git repository whose hooks
and suites append one JSON line per step to a log outside every tree. The bench runs as its
installed `bench` command against a copy of the package outside the state folder, so the
detached job it starts runs the code under test.
"""

import contextlib
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
import uuid
from collections.abc import Callable, Generator, Iterator
from dataclasses import dataclass
from pathlib import Path
from types import SimpleNamespace

import pytest

import wisebench
from tests.helpers import (
    MACHINE,
    git,
    head_sha,
    repo_with_one_commit,
    until,
    worktrees,
)
from wisebench.lab import bench_run, labgrid_adapter

BIN = Path(sys.executable).parent


def installed_origin() -> Path:
    """The installed `wisebench/__init__.py`, which the autouse fixture's decoy `__file__` does not change.

    Returns:
        The path the import system found the package at.
    """
    spec = wisebench.__spec__
    assert spec is not None and spec.origin is not None, "wisebench was imported through the import system"
    return Path(spec.origin)


LAYER_MOCK = Path(__file__).parent / "layer_mock"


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
    filters: dict
    created: str


class Coordinator:
    """A running `labgrid-coordinator`, driven through `labgrid-client`.

    Attributes:
        GRACE: The seconds it waits, asked to stop, for a session still open to end.
    """

    GRACE = 5

    def __init__(self, process: "subprocess.Popen[bytes]") -> None:
        """Hold the coordinator's process; its address is read once it prints it.

        Args:
            process: The running `labgrid-coordinator`.
        """
        self.process = process
        self.address = ""

    @classmethod
    @contextlib.contextmanager
    def started(cls, directory: Path) -> Generator["Coordinator"]:
        """Start a coordinator in `directory` on a port it binds itself; stop it on exit.

        It is ready once it prints the address it listens on.

        Args:
            directory: Where its working files and log go; made here.

        Yields:
            Coordinator: The running coordinator.
        """
        directory.mkdir(parents=True)
        log_path = directory / "coordinator.log"
        with log_path.open("w") as log:
            process = subprocess.Popen(
                [BIN / "labgrid-coordinator", "-l", "127.0.0.1:0"],
                cwd=directory,
                stdout=log,
                stderr=subprocess.STDOUT,
            )
            running = cls(process)
            try:
                listening = until(
                    lambda: re.search(r"^listening on (\S+)$", log_path.read_text(), re.M),
                    bool,
                    20,
                )
                assert listening, f"the coordinator says where it listens: {log_path.read_text()}"
                running.address = listening[1]
                yield running
            finally:
                try:
                    labgrid_adapter.close()
                finally:
                    took = running.terminate()
            assert took < cls.GRACE, f"the coordinator took {took:.1f} s to stop: a client still holds a session"

    def terminate(self) -> float:
        """Stop the coordinator as its owner does, with SIGTERM; the seconds it took to exit.

        It waits up to `GRACE` for an open session to end; past twice that it is killed.

        Returns:
            The seconds it took to exit.
        """
        since = time.monotonic()
        self.process.terminate()
        try:
            self.process.wait(2 * self.GRACE)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()
        return time.monotonic() - since

    def stop(self) -> None:
        """Stop the coordinator, as a crash would."""
        self.process.kill()
        self.process.wait()

    def client(self, *args: str, user: str = "owner") -> str:
        """Run `labgrid-client <args>` as `user`; its stdout. Fails the test on a nonzero exit.

        Args:
            *args: The `labgrid-client` arguments.
            user: The labgrid user it runs as.

        Returns:
            Its stdout.
        """
        env = {**os.environ, "LG_COORDINATOR": self.address, "LG_USERNAME": user}
        return subprocess.run(
            [BIN / "labgrid-client", *args], env=env, capture_output=True, text=True, check=True
        ).stdout

    def create_place(self, name: str, **tags: str) -> None:
        """Create a place, tagged as given, as the owner does with `create` and `set-tags`.

        Args:
            name: The place's name.
            **tags: The place's tags.
        """
        self.client("-p", name, "create")
        if tags:
            self.client("-p", name, "set-tags", *(f"{key}={value}" for key, value in tags.items()))

    def hold(self, place: str, user: str = "someone") -> None:
        """Acquire `place` as `user`, someone who is not the bench.

        Args:
            place: The place's name.
            user: The holder.
        """
        self.client("-p", place, "acquire", user=user)

    def release(self, place: str, user: str = "someone") -> None:
        """Release `place`, held by `user`.

        Args:
            place: The place's name.
            user: The holder.
        """
        self.client("-p", place, "release", user=user)

    def holder(self, place: str) -> str | None:
        """The `<host>/<user>` holding `place`, or None.

        Args:
            place: The place's name.

        Returns:
            The holder, or None.

        Raises:
            RuntimeError: `show` prints no `acquired` line.
        """
        for line in self.client("-p", place, "show").splitlines():
            key, _, value = line.strip().partition(": ")
            if key == "acquired":
                return None if value == "None" else value
        raise RuntimeError(f"`show` of {place} has no acquired line")

    def reservations(self) -> list[Reservation]:
        """Every reservation the coordinator holds, as `Reservation`s.

        Returns:
            The reservations.
        """
        found: list[dict] = []
        fields: dict = {}
        section = None
        for line in self.client("reservations").splitlines():
            if line.startswith("Reservation '"):
                token = line.removeprefix("Reservation '").removesuffix("':")
                fields, section = {"filters": {}, "token": token}, None
                found.append(fields)
                continue
            key, _, value = line.strip().partition(":")
            value = value.strip()
            if line.startswith("  ") and not line.startswith("    "):
                section = key
            if key == "main" and section == "filters":
                fields["filters"] = dict(pair.split("=", 1) for pair in value.split())
            elif key in ("owner", "state", "prio", "created"):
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

    def reservations_once(self, holds: Callable[[list[Reservation]], object], seconds: float = 30) -> list[Reservation]:
        """Wait up to `seconds` for the reservations to satisfy `holds`; the last ones read.

        Args:
            holds: The condition on the reservations read.
            seconds: The longest it waits.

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


_LAYER_MOCK_PYPROJECT = """[project]
name = "layer"
version = "0"
requires-python = ">=3.13"

[dependency-groups]
dev = ["wisebench", "pytest"]

[tool.uv]
package = false

[tool.uv.sources]
wisebench = {{ path = "{checkout}" }}
"""


class HostCase:
    """A bench host on a real coordinator, with the builder's place, a layer mock and the bench.

    Every job the bench started is killed when the test ends.

    A subclass's own autouse fixture takes `_host` and adds its boards and settings.

    The fixture sets `coordinator` (the worker's), `root` (the bench's state folder), `bench_env` (the
    owner's `bench.env`), `tmp` (the test's own temporary directory), `monkeypatch` (the test's),
    `layer` (the `LayerMock`), `bench` (the `BenchHost`) and `cleanup` (an `ExitStack` closed when the
    test ends, after `bench.kill_jobs`'s turn).
    """

    @pytest.fixture
    def _host(
        self,
        bench_clone: SimpleNamespace,
        coordinator: Coordinator,
        tmp_path: Path,
        monkeypatch: pytest.MonkeyPatch,
        layer_project: "LayerProject",
    ) -> Iterator[None]:
        """Make the host's coordinator place, layer mock and bench; kill the bench's jobs at teardown.

        Args:
            bench_clone: The mock state folder and settings file.
            coordinator: The running coordinator.
            tmp_path: The test's own temporary directory.
            monkeypatch: The test's.
            layer_project: The session's locked project.

        Yields:
            None: While the host is up.
        """
        self.coordinator, self.root, self.bench_env = (
            coordinator,
            bench_clone.root,
            bench_clone.bench_env,
        )
        self.tmp, self.monkeypatch = tmp_path, monkeypatch
        coordinator.create_place("build")
        self.layer = LayerMock(tmp_path / "layer", layer_project)
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, layer_project)
        with contextlib.ExitStack() as self.cleanup:
            self.cleanup.callback(self.bench.kill_jobs)
            yield

    def assert_one_record(self, board: str) -> Path:
        """Assert `board` holds exactly one run's record; that run's `bench.log`.

        Args:
            board: The board's name.

        Returns:
            The run's `bench.log`.
        """
        records = self.bench.records(board)
        assert len(records) == 1, f"the job leaves one record in {board}: {records}"
        return records[0]

    def assert_nothing_left(self, board: str) -> None:
        """Assert no reservation waits, neither `build` nor `board` is held, and no hold record.

        Args:
            board: The board's name.
        """
        left = self.coordinator.reservations()
        assert left == [], f"no reservation is left: {left}"
        for place in ("build", board):
            holder = self.coordinator.holder(place)
            assert holder is None, f"{place} is released, not held by {holder}"
        held = self.bench.hold_records()
        assert held == [], f"no hold record is left: {held}"


class LayerProject:
    """The locked uv project every layer mock commits, with the uv cache its jobs sync from.

    Made once per pytest session, which under xdist is once per worker: each worker's only network
    phase. The project pins `wisebench` from this checkout as a non-editable uv path source, with
    pytest in its `dev` group. `uv lock` and one `uv sync --locked` read PyPI once and fill `cache`
    with every wheel and the build environment, so each job syncs `UV_OFFLINE=1` from it. That
    environment must be built on the interpreter running the tests, or the session fails here.

    `cache` is the uv cache the jobs read; `pyproject` and `lock` are the `pyproject.toml` and
    `uv.lock` text, which `LayerMock` commits.
    """

    def __init__(self, root: Path) -> None:
        """Make the locked project and fill the uv cache.

        Args:
            root: An empty directory the project is made in.
        """
        self.cache = root / "uv-cache"
        template = root / "template"
        template.mkdir()
        checkout = installed_origin().parent.parent
        self.pyproject = _LAYER_MOCK_PYPROJECT.format(checkout=checkout)
        (template / "pyproject.toml").write_text(self.pyproject)
        env = {**os.environ, "UV_CACHE_DIR": str(self.cache)}
        for args in (("lock",), ("sync", "--locked")):
            subprocess.run(
                ["mise", "exec", "--", "uv", *args],
                cwd=template,
                env=env,
                check=True,
                capture_output=True,
            )
        self.lock = (template / "uv.lock").read_text()
        built_on = template / ".venv" / "bin" / "python"
        assert os.path.samefile(built_on, sys.executable), (
            f"the layer's environment is built on {built_on.resolve()}, not the interpreter "
            f"running the tests, {Path(sys.executable).resolve()}: a test's HOME hid the one uv "
            "would pick"
        )


class LayerMock:
    """A layer repository whose hooks and suites log each step and do what a control file says.

    Every step appends `{step, cwd, head, env, args}` to `log`: `env` holds the `BENCH_*`
    variables it saw, `args` the pytest arguments of a suite. `control` maps a step to `fail`
    (a hook exits 1, a suite's test fails), `fault` (a suite's pytest exits 3), `overrun` (a
    suite's test sends the job, its pytest's parent, the `SIGALRM` a hold past its limit gets,
    then sleeps) or `hang` (a suite's test sleeps a minute); every other step passes. The bundle
    hook publishes `update-bundle-<machine>.raucb` under `build/deploy/images/<machine>` in its own
    working directory and knows nothing of where the bench keeps images; a suite logs its
    `bench_image` fixture. The hooks run `layer_mock/step.py`; each suite is `layer_mock/suite.py`.
    The layer is a locked uv project whose `dev` group pins
    `wisebench` from the checkout under test.

    `origin` is the repository; `sha` its first commit with the layer mock's hooks and suites.
    """

    def __init__(self, directory: Path, project: LayerProject) -> None:
        """Make the layer repository and commit the mock's hooks and suites.

        Args:
            directory: Where the repository, `origin`, and the log and control files go.
            project: The session's locked project, which the layer commits.
        """
        self.origin = directory / "origin"
        self.log = directory / "steps.jsonl"
        self.control = directory / "control.json"
        self.origin.mkdir(parents=True)
        repo_with_one_commit(self.origin)
        tools = self.origin / "tools"
        tools.mkdir()
        shutil.copy(LAYER_MOCK / "step.py", tools / "step.py")
        (tools / "layer_mock.json").write_text(json.dumps({"log": str(self.log), "control": str(self.control)}))
        hook = f"{sys.executable} tools/step.py"
        published, bundle = f"build/deploy/images/{MACHINE}", f"update-bundle-{MACHINE}.raucb"
        (self.origin / "bench.toml").write_text(
            "[hooks]\n"
            f'precondition = "{hook} precondition"\n'
            f'build = "{hook} build"\n'
            f'bundle = "{hook} bundle && mkdir -p {published} && touch {published}/{bundle}"\n'
            "[tests]\n"
            'host_suite = "host_suite"\n'
            'target_suite = "target_suite"\n'
        )
        (self.origin / "mise.toml").write_text('[env]\nLAYER_MOCK_MISE = "applied"\n')
        (self.origin / "pyproject.toml").write_text(project.pyproject)
        (self.origin / "uv.lock").write_text(project.lock)
        (self.origin / ".gitignore").write_text(".venv/\n")
        for suite in ("host_suite", "target_suite"):
            (self.origin / suite).mkdir()
            shutil.copy(LAYER_MOCK / "suite.py", self.origin / suite / f"test_{suite}.py")
        git(self.origin, "add", ".")
        git(self.origin, "commit", "-q", "-m", "layer mock")
        self.sha = head_sha(self.origin)

    def commit(self, subject: str) -> str:
        """Add a commit to the layer; its sha.

        Args:
            subject: The commit's subject.

        Returns:
            The commit's sha.
        """
        with (self.origin / "commits.txt").open("a") as commits:
            commits.write(f"{subject}\n")
        git(self.origin, "add", "commits.txt")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def set_hook(self, name: str, command: str, subject: str) -> str:
        """Replace hook `name`'s command in `bench.toml` and commit it as `subject`; its sha.

        Args:
            name: The hook's name.
            command: The hook's new command.
            subject: The commit's subject.

        Returns:
            The commit's sha.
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
            **outcomes: Each step's name and its outcome.
        """
        self.control.write_text(json.dumps(outcomes))

    def steps(self, name: str | None = None) -> list["Step"]:
        """Every step logged so far, or only those called `name`, in order, as `Step`s.

        Args:
            name: Only the steps of this name, or None for every step.

        Returns:
            The logged steps.
        """
        if not self.log.exists():
            return []
        logged = [Step(**json.loads(line)) for line in self.log.read_text().splitlines()]
        return [each for each in logged if name in (None, each.step)]


@dataclass(frozen=True)
class Step:
    """One logged step of the layer mock.

    Attributes:
        step: `precondition`, `build`, `bundle`, `host_suite` or `target_suite`.
        cwd: The directory it ran in.
        head: The commit checked out there.
        env: The `BENCH_*` variables it saw, and `LAYER_MOCK_MISE` if the layer's
            `mise.toml` applied.
        args: A suite's pytest arguments; empty for a hook.
        time: When it ran, in seconds since the epoch.
        module: For a suite, the file the `wisebench` pytest plugin was imported from.
        image: The suite's `bench_image` fixture, the image file it was given; None
            when it was given none, and for a hook.
    """

    step: str
    cwd: str
    head: str
    env: dict
    args: list
    time: float
    module: str = ""
    image: str | None = None


class BenchHost:
    """The bench's state folder, the `bench` command, and the jobs it starts.

    A copy of the package under test, kept apart from the state folder, is found first through
    `PYTHONPATH`, so a job the bench starts in the background runs it. `systemctl` on the bench's
    `PATH` is a mock logging its arguments, so no job reaches the host's timers. Jobs sync the
    layer mock's environment offline from the session's uv cache. Every process
    the bench starts carries a marker in its environment; `jobs()` finds them by it. All three
    are set in this process's environment, so a job the bench starts from inside the test
    process, as a tick does, carries them too.
    """

    def __init__(self, root: Path, scratch: Path, monkeypatch: pytest.MonkeyPatch, project: LayerProject) -> None:
        """Copy the package under test and mock `systemctl`, then set the job environment.

        Args:
            root: The bench's state folder.
            scratch: A directory outside the state folder for the mocks, their logs and
                the package copy.
            monkeypatch: Restores the environment at teardown.
            project: The session's, whose uv cache the jobs read.
        """
        self.root = root
        name, value = "WISEBENCH_TEST_JOB", uuid.uuid4().hex
        self.marker = f"{name}={value}"
        package = installed_origin().parent
        copy = scratch / "job-package"
        shutil.copytree(
            package,
            copy / "wisebench",
            dirs_exist_ok=True,
            ignore=shutil.ignore_patterns("__pycache__"),
        )
        mocks = scratch / "mock-bin"
        mocks.mkdir()
        self.systemctl = mocks / "systemctl"
        self.systemctl_log = scratch / "systemctl.log"
        self.systemctl.write_text(f'#!/bin/sh\necho "$*" >> {self.systemctl_log}\n')
        self.systemctl.chmod(0o755)
        job_process = Path(__file__).parent / "job_process"
        monkeypatch.setenv("PYTHONPATH", os.pathsep.join([str(copy), str(job_process)]))
        monkeypatch.setenv("PATH", f"{mocks}{os.pathsep}{os.environ['PATH']}")
        monkeypatch.setenv(name, value)
        monkeypatch.setenv("UV_CACHE_DIR", str(project.cache))
        monkeypatch.setenv("UV_OFFLINE", "1")

    def board(self, name: str) -> Path:
        """The folder of board `name`.

        Args:
            name: The board's name.

        Returns:
            Its folder.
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

    def add_board(self, name: str, layer: LayerMock) -> None:
        """Open board `name`, with the project clone and the board's worktree of it made.

        Args:
            name: The board's name.
            layer: The layer to clone.
        """
        self.open_board(name)
        self.add_worktree(layer, self.board(name) / "checkout")

    def add_builder(self, layer: LayerMock) -> None:
        """Make the project clone and `builder/`, its worktree.

        Args:
            layer: The layer to clone.
        """
        self.add_worktree(layer, self.root / "builder")

    @property
    def clone(self) -> Path:
        """`<state>/clone`, the one clone of the project.

        Returns:
            Its path.
        """
        return self.root / "clone"

    def add_clone(self, layer: LayerMock) -> None:
        """Make the project clone of `layer`, with no tree checked out, unless it is there.

        Args:
            layer: The layer to clone.
        """
        if not self.clone.exists():
            subprocess.run(
                ["git", "clone", "-q", "--no-checkout", str(layer.origin), str(self.clone)],
                check=True,
                capture_output=True,
            )

    def add_worktree(self, layer: LayerMock, path: Path) -> None:
        """Make the clone of `layer` if it is missing, then a detached worktree of it at `path`.

        Args:
            layer: The layer to clone.
            path: Where the worktree goes.
        """
        self.add_clone(layer)
        subprocess.run(
            ["git", "-C", str(self.clone), "worktree", "add", "-q", "--detach", str(path)],
            check=True,
            capture_output=True,
        )

    def worktrees(self) -> set[Path]:
        """The paths of every tree the clone has, itself included, as `git worktree list` says.

        Returns:
            The paths.
        """
        return worktrees(self.clone)

    def image(self, sha: str, machine: str = MACHINE) -> Path:
        """The folder a finished image of `sha` for `machine` is kept in.

        Args:
            sha: The commit's sha.
            machine: The machine's name.

        Returns:
            The folder.
        """
        return self.root / "images" / sha / machine

    def keep_image(self, sha: str, machine: str = MACHINE) -> None:
        """Make the kept image of `sha` for `machine`, with the bundle the layer mock publishes.

        Args:
            sha: The commit's sha.
            machine: The machine's name.
        """
        folder = self.image(sha, machine)
        folder.mkdir(parents=True)
        (folder / f"update-bundle-{machine}.raucb").touch()

    def records(self, board: str) -> list[Path]:
        """Every run's `bench.log` in board `board`'s records.

        Args:
            board: The board's name.

        Returns:
            The `bench.log` paths, sorted.
        """
        return sorted((self.board(board) / "records").glob("*/bench.log"))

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
            The place names.
        """
        return sorted(path.name for path in (self.root / "holds").glob("*"))

    def systemctl_calls(self) -> list[str]:
        """The arguments of every `systemctl` call a job made, one string each.

        Returns:
            The argument strings.
        """
        if not self.systemctl_log.exists():
            return []
        return self.systemctl_log.read_text().splitlines()

    def run(self, *args: str) -> subprocess.CompletedProcess[str]:
        """Run the installed `bench` command with `args`; the finished `CompletedProcess`.

        Args:
            *args: The `bench` arguments.

        Returns:
            The finished process.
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
            seconds: The longest it waits.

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

    def kill_jobs(self) -> None:
        """Kill every process the bench started and is still alive."""
        for pid in self.jobs():
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)
