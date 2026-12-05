"""Isolates every test's HOME and fakes the bench's state folder; a real coordinator on request."""

import subprocess
import time
from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest
from bench_host import Coordinator, ToyWorld
from helpers import clone_root, isolate_home

import wisebench


@pytest.fixture(autouse=True)
def _isolated_home(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    """Point HOME at `tmp_path` for the duration of one test.

    Args:
        monkeypatch: Restores the real HOME at teardown.
        tmp_path: The test's own temporary directory.
    """
    isolate_home(monkeypatch, tmp_path)


@pytest.fixture(scope="session")
def toy_world(tmp_path_factory: pytest.TempPathFactory) -> ToyWorld:
    """What every toy layer pins, made once per session: the session's only network phase.

    The world is made under its own HOME, as session fixtures run before `_isolated_home`.

    Args:
        tmp_path_factory: Makes the world's directory.

    Returns:
        The session's world.
    """
    root = tmp_path_factory.mktemp("toy-world")
    (root / "home").mkdir()
    with pytest.MonkeyPatch.context() as env:
        isolate_home(env, root / "home")
        return ToyWorld(root)


@pytest.fixture(autouse=True)
def bench_clone(monkeypatch: pytest.MonkeyPatch, tmp_path: Path, _isolated_home: None) -> SimpleNamespace:
    """Make a fake state folder and name it in the fake settings file, for every test.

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
        A namespace holding `root`, `elsewhere` (the working directory) and `bench_env` (the path of
        the fake `bench.env`).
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
    bench_env.write_text("# the fake bench.env\n")
    (bench_env.parent / "bench.toml").write_text(f'[state]\nfolder = "{root}"\n')
    monkeypatch.setattr(wisebench, "__file__", str(decoy / "__init__.py"))
    monkeypatch.chdir(elsewhere)
    return SimpleNamespace(
        root=root,
        elsewhere=elsewhere,
        bench_env=bench_env,
    )


@pytest.fixture
def job_record_dir(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> Path:
    """Run as the job process does: `BENCH_RECORD_DIR` names a fresh folder, which is returned.

    Args:
        monkeypatch: Restores the environment at teardown.
        tmp_path: The record folder is made under it.

    Returns:
        The record folder, not yet created.
    """
    record_dir = tmp_path / "record"
    monkeypatch.setenv("BENCH_RECORD_DIR", str(record_dir))
    return record_dir


ALLOWED_VERBS = ("is-active", "stop", "start")


class Systemctl:
    """The recorded `systemctl` calls and the answers they get.

    Attributes:
        calls: The argv of each call, in order.
        invocations: The argv and keyword arguments of each call.
    """

    calls: list[list[str]]
    invocations: list[tuple[list[str], dict[str, Any]]]

    def __init__(self) -> None:
        """An empty recorder; every verb answers by default."""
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

    def run(self, command: list[str], **kwargs: Any) -> subprocess.CompletedProcess[str | bytes]:
        """Record the call and answer it; the stand-in for `subprocess.run`.

        Args:
            command: The argv; its third word is the verb.
            **kwargs: The keyword arguments `subprocess.run` was called with.

        Returns:
            The scripted result, its output text when `text` was asked for, else bytes.

        Raises:
            AssertionError: The verb is not one of `is-active`, `stop` and `start`.
            raises: The exception the test scripted for the verb with `answer`.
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
    """Answer every `systemctl` call through `subprocess.run` with a recording fake.

    The real binary never runs. By default `is-active` exits 3 and every other call exits 0;
    `answer` overrides a verb. Other commands run as before. A test that stubs `subprocess.run`
    further must pass `systemctl` commands on to the `subprocess.run` it finds in place.

    Args:
        monkeypatch: Restores `subprocess.run` at teardown.

    Returns:
        The recorder.
    """
    fake = Systemctl()
    real_run = subprocess.run

    def run(command: list[str], *args: Any, **kwargs: Any) -> subprocess.CompletedProcess[Any]:
        """Answer a `systemctl` command with the recorder; run any other as `subprocess.run` did.

        Args:
            command: The argv.
            *args: The other positional arguments of `subprocess.run`.
            **kwargs: Its keyword arguments.

        Returns:
            The recorder's answer, or the real result.
        """
        if Path(command[0]).name == "systemctl":
            return fake.run(command, **kwargs)
        return real_run(command, *args, **kwargs)

    monkeypatch.setattr(subprocess, "run", run)
    return fake


@pytest.fixture
def local_zone(monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
    """Pin the process time zone to UTC+3, so the local clock text a screen shows is fixed.

    Args:
        monkeypatch: Restores the environment at teardown.

    Yields:
        None: While the time zone is pinned.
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
