"""`proxy.Proxy.start` where mitmdump is missing or never listens."""

import subprocess
import time
from pathlib import Path
from unittest import mock

import pytest

from wisebench.fixtures import proxy


class NeverListens:
    """A `Popen` mock that never exits and never accepts a connection; it records what is done."""

    def __init__(self) -> None:
        """Start with no calls recorded."""
        self.calls = []

    def poll(self) -> None:
        """Still running."""
        return None

    def kill(self) -> None:
        """Record the kill."""
        self.calls.append("kill")

    def wait(self, *_args: object, **_kwargs: object) -> None:
        """Record the wait.

        Args:
            *_args: Ignored.
            **_kwargs: Ignored.
        """
        self.calls.append("wait")


class TestStarting:
    """ADR 0002 rev 1, replay with mitmproxy: `start` raises `OSError` when mitmdump cannot serve.

    It leaves no process behind.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        """Give the test an empty `PATH` folder and a `Proxy` over files in its temporary folder.

        Args:
            tmp_path: The test's temporary folder.
            monkeypatch: pytest's monkeypatch fixture.
        """
        self.folder, self.monkeypatch = tmp_path, monkeypatch
        self.bin = tmp_path / "bin"
        self.bin.mkdir()
        monkeypatch.setenv("PATH", str(self.bin))
        self.server = proxy.Proxy(tmp_path / "recording.har", tmp_path / "proxy.log", tmp_path / "proxy.flows")

    def put_mitmdump_on_path(self) -> None:
        """An executable `mitmdump` on `PATH`; it is never run, `Popen` being the mock."""
        mitmdump = self.bin / "mitmdump"
        mitmdump.write_text("#!/bin/sh\nexit 1\n")
        mitmdump.chmod(0o755)

    def test_start_kills_a_process_that_never_starts_listening(self) -> None:
        """`start` gives up at the listen bound and kills, then reaps, the process."""
        self.put_mitmdump_on_path()
        process = NeverListens()
        self.monkeypatch.setattr(subprocess, "Popen", lambda *_args, **_kwargs: process)
        self.monkeypatch.setattr(proxy, "_LISTEN_TIMEOUT", 0.3)
        self.monkeypatch.setattr(proxy, "_LISTEN_INTERVAL", 0.05)
        since = time.monotonic()

        with pytest.raises(OSError):
            self.server.start()

        took = time.monotonic() - since
        assert took < 2, f"it gives up at the listen bound of 0.3 s, not {took:.1f} s"
        assert process.calls == ["kill", "wait"], f"the process is killed, then reaped: {process.calls}"

    def test_start_without_mitmdump_on_path_raises_the_message_naming_mise_toml(self) -> None:
        """`start` without mitmdump on `PATH` raises the message that names mise.toml."""
        with pytest.raises(OSError) as raised:
            self.server.start()

        expected = "mitmdump is not on PATH: declare mitmproxy in the project's mise.toml"
        said = str(raised.value)
        assert said == expected, f"the error reads {said!r}, not {expected!r}"


class TestStopping:
    """The `proxy` fixture's teardown ends a mitmdump that ignores SIGTERM."""

    def test_stop_kills_and_reaps_a_process_that_does_not_exit_when_terminated(self, tmp_path: Path) -> None:
        """`stop` kills, then reaps, a process that outlives its terminate.

        Args:
            tmp_path: The test's temporary folder.
        """
        server = proxy.Proxy(tmp_path / "recording.har", tmp_path / "proxy.log", tmp_path / "proxy.flows")
        process = mock.Mock(spec=subprocess.Popen)
        process.wait.side_effect = [subprocess.TimeoutExpired("mitmdump", 5), 0]
        server._process = process

        server.stop()

        assert [call[0] for call in process.method_calls] == ["terminate", "wait", "kill", "wait"], (
            f"terminated, waited out, killed, reaped: {process.method_calls}"
        )
