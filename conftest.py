"""Isolates every test's HOME and mocks the bench's state folder; a real coordinator on request."""

import os
import subprocess
import time
from collections.abc import Callable, Iterator
from pathlib import Path
from types import SimpleNamespace
from typing import cast
from unittest import mock

import pytest

import wisebench
from tests.bench_host import Coordinator, LayerProject
from tests.helpers import clone_root, isolate_home


@pytest.fixture(autouse=True)
def _environment() -> Iterator[None]:
    """Put the whole process environment back when the test ends, whatever set or removed what."""
    with mock.patch.dict(os.environ):
        yield


@pytest.fixture(autouse=True)
def _nested_pytest_in_file_order(_environment: None) -> None:
    """Run the pytest a job starts, as a child process of a test, in file order.

    The suites a job runs with this interpreter would otherwise load `pytest-randomly` from it.
    This does not reach a pytester run, nor a child of one: pytester clears `PYTEST_ADDOPTS`, and
    `SuiteCase` switches pytest-randomly off in its folder's ini instead.

    Args:
        _environment: Orders this fixture after the environment is saved.
    """
    os.environ["PYTEST_ADDOPTS"] = "-p no:randomly"


@pytest.fixture(autouse=True)
def _isolated_home(_environment: None, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Point HOME at `tmp_path` for the duration of one test.

    Args:
        _environment: Orders this fixture after the environment is saved.
        monkeypatch: Restores the real HOME at teardown.
        tmp_path: The test's own temporary directory.
    """
    isolate_home(monkeypatch, tmp_path)


@pytest.fixture(scope="session")
def layer_project(tmp_path_factory: pytest.TempPathFactory) -> LayerProject:
    """The locked uv project every layer mock commits, with a filled uv cache.

    Made once per pytest session, which under xdist is once per worker: each worker's only network
    phase. It is made under its own HOME, as session fixtures run before `_isolated_home`.

    Args:
        tmp_path_factory: Makes the project's directory.

    Returns:
        The session's project.
    """
    root = tmp_path_factory.mktemp("layer-project")
    (root / "home").mkdir()
    with pytest.MonkeyPatch.context() as env:
        isolate_home(env, root / "home")
        return LayerProject(root)


@pytest.fixture(autouse=True)
def bench_clone(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, _isolated_home: None) -> SimpleNamespace:
    """Make a mock state folder and name it in the mock settings file, for every test.

    HOME is `tmp_path`; its `~/.config/wisebench/bench.toml` holds `[state] folder` naming the
    state folder, and `~/.config/wisebench/bench.env` is empty. `wisebench.__file__` points into
    an empty decoy package folder outside the state folder, so a state folder found from the
    install path is the decoy and the test fails. The state folder is empty: the bench makes the
    project clone and the worktrees, or a test's `BenchHost` does. The working directory is an
    unrelated empty directory.

    Args:
        monkeypatch: Restores `wisebench.__file__` and the working directory.
        tmp_path: The test's own temporary directory.
        _isolated_home: Orders this fixture after HOME is set.

    Returns:
        `root`, `elsewhere` (the working
        directory) and `bench_env` (the path of the mock `bench.env`).
    """
    root = clone_root(tmp_path)
    root.mkdir()
    decoy = tmp_path / "package" / "wisebench"
    decoy.mkdir(parents=True)
    (decoy / "__init__.py").write_text("")
    elsewhere = tmp_path / "elsewhere"
    elsewhere.mkdir()
    bench_env = tmp_path / ".config" / "wisebench" / "bench.env"
    bench_env.parent.mkdir(parents=True)
    bench_env.write_text("# the mock bench.env\n")
    (bench_env.parent / "bench.toml").write_text(f'[state]\nfolder = "{root}"\n')
    monkeypatch.setattr(wisebench, "__file__", str(decoy / "__init__.py"))
    monkeypatch.chdir(elsewhere)
    return SimpleNamespace(
        root=root,
        elsewhere=elsewhere,
        bench_env=bench_env,
    )


ALLOWED_VERBS = ("is-active", "stop", "start")


class Systemctl:
    """The recorded `systemctl` calls and the answers they get.

    `calls` holds the argv of each call, in order; `invocations` the argv and keyword arguments of each.
    """

    def __init__(self) -> None:
        """Start with no calls recorded and no answers set."""
        self.calls = []
        self.invocations = []
        self._answers = {}

    def answer(self, verb: str, returncode: int = 0, stderr: str = "", raises: BaseException | None = None) -> None:
        """Set what every later `systemctl --user <verb> ...` call returns or raises.

        Args:
            verb: The systemctl verb, such as "stop".
            returncode: The exit code.
            stderr: The captured stderr text.
            raises: Raised instead of returning.
        """
        self._answers[verb] = (returncode, stderr, raises)

    def forget(self) -> None:
        """Forget every call recorded and every answer set, as a fresh mock."""
        self.calls.clear()
        self.invocations.clear()
        self._answers.clear()

    def run(self, command: list[str], **kwargs: object) -> subprocess.CompletedProcess:
        """Record the call and answer it; the mock of `subprocess.run`.

        Args:
            command: The argv of the call.
            **kwargs: The keyword arguments of the call.

        Returns:
            The completed process the verb's answer describes.

        Raises:
            AssertionError: The verb is not one of `is-active`, `stop` and `start`.
            raises: The exception `answer` set for the verb, if any.
        """
        self.calls.append(list(command))
        self.invocations.append((list(command), kwargs))
        if command[2] not in ALLOWED_VERBS:
            raise AssertionError(f"unexpected systemctl verb {command[2]!r}: {list(command)}")
        default = (3, "", None) if command[2] == "is-active" else (0, "", None)
        returncode, stderr, raises = self._answers.get(command[2], default)
        if raises is not None:
            raise raises
        text = kwargs.get("text") or kwargs.get("universal_newlines")
        empty = "" if text else b""
        return subprocess.CompletedProcess(
            command, returncode, stdout=empty, stderr=stderr if text else stderr.encode()
        )


@pytest.fixture(autouse=True)
def systemctl(monkeypatch: pytest.MonkeyPatch) -> Systemctl:
    """Answer every `systemctl` call through `subprocess.run` with a recording mock.

    The real binary never runs. By default `is-active` exits 3 and every other call exits 0;
    `answer` overrides a verb. Other commands run as before. A test that mocks `subprocess.run`
    further must pass `systemctl` commands on to the `subprocess.run` it finds in place.

    Args:
        monkeypatch: Restores `subprocess.run` at teardown.

    Returns:
        The recorder.
    """
    systemctl = Systemctl()
    real_run = cast(Callable[..., subprocess.CompletedProcess], subprocess.run)

    def run(command: list[str], *args: object, **kwargs: object) -> subprocess.CompletedProcess:
        """Answer `systemctl` commands with the recorder and pass any other command on.

        Args:
            command: The argv of the call.
            *args: The remaining positional arguments of `subprocess.run`.
            **kwargs: The keyword arguments of `subprocess.run`.

        Returns:
            The completed process.
        """
        if Path(command[0]).name == "systemctl":
            return systemctl.run(command, **kwargs)
        return real_run(command, *args, **kwargs)

    monkeypatch.setattr(subprocess, "run", run)
    return systemctl


@pytest.fixture
def local_zone(monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
    """Pin the process time zone to UTC+3, so the local clock text a screen shows is fixed.

    Args:
        monkeypatch: Restores the environment at teardown.

    Yields:
        None: While the zone is pinned.
    """
    monkeypatch.setenv("TZ", "ABC-3")
    time.tzset()
    yield
    monkeypatch.undo()
    time.tzset()


@pytest.fixture
def coordinator(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Iterator[Coordinator]:
    """A real `labgrid-coordinator` on a free local port, named to the bench by `LG_COORDINATOR`.

    Args:
        tmp_path: Its working directory goes in here.
        monkeypatch: Restores `LG_COORDINATOR` at teardown.

    Yields:
        Coordinator: The running coordinator; it is stopped at teardown.
    """
    with Coordinator.started(tmp_path / "coordinator") as running:
        monkeypatch.setenv("LG_COORDINATOR", running.address)
        yield running
