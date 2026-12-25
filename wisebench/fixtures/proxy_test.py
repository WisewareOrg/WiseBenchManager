"""`proxy.Proxy.start` where mitmdump is missing or never listens, and `stop` where it ignores SIGTERM."""

import os
import subprocess
import sys
import time
from pathlib import Path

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
    """The `proxy` fixture's teardown ends a mitmdump that ignores SIGTERM.

    The mitmdump is a script that listens as the real one does and ignores SIGTERM; `stop` waits
    its five seconds for it, so this case takes that long. The call is defensive code of ADR 0002
    rev 1's teardown: a left-over mitmdump holds the port and the flow file.
    """

    def test_stop_kills_and_reaps_a_process_that_does_not_exit_when_terminated(
        self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
    ) -> None:
        """`stop` ends, and reaps, a mitmdump that outlives its terminate.

        Args:
            tmp_path: The test's temporary folder.
            monkeypatch: pytest's monkeypatch fixture.
        """
        bin_folder = tmp_path / "bin"
        bin_folder.mkdir()
        pid_file = tmp_path / "pid"
        mitmdump = bin_folder / "mitmdump"
        mitmdump.write_text(
            f"#!{sys.executable}\n"
            "import pathlib, os, signal, socket, sys, time\n"
            "signal.signal(signal.SIGTERM, signal.SIG_IGN)\n"
            "port = int(sys.argv[sys.argv.index('--listen-port') + 1])\n"
            "server = socket.create_server(('127.0.0.1', port))\n"
            f"pathlib.Path({str(pid_file)!r}).write_text(str(os.getpid()))\n"
            "time.sleep(60)\n"
        )
        mitmdump.chmod(0o755)
        monkeypatch.setenv("PATH", str(bin_folder))
        server = proxy.Proxy(tmp_path / "recording.har", tmp_path / "proxy.log", tmp_path / "proxy.flows")
        server.start()
        pid = int(pid_file.read_text())

        server.stop()

        with pytest.raises(ProcessLookupError):
            os.kill(pid, 0)
