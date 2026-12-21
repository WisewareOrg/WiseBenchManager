"""`proxy.Proxy.start` where mitmdump is missing or never listens, and the import boundary."""

import subprocess
import sys
import time

import pytest

from wisebench.fixtures import proxy


class NeverListens:
    """A `Popen` mock that never exits and never accepts a connection; it records what is done."""

    def __init__(self):
        self.calls = []

    def poll(self):
        """Still running."""
        return None

    def kill(self):
        """Record the kill."""
        self.calls.append("kill")

    def wait(self, *_args, **_kwargs):
        """Record the wait."""
        self.calls.append("wait")


class TestStarting:
    """ADR 0002, replay with mitmproxy: `start` raises `OSError` when mitmdump cannot serve.

    It leaves no process behind.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path, monkeypatch):
        self.folder, self.monkeypatch = tmp_path, monkeypatch
        self.bin = tmp_path / "bin"
        self.bin.mkdir()
        monkeypatch.setenv("PATH", str(self.bin))
        self.server = proxy.Proxy(
            tmp_path / "recording.har", tmp_path / "proxy.log", tmp_path / "proxy.flows"
        )

    def put_mitmdump_on_path(self):
        """An executable `mitmdump` on `PATH`; it is never run, `Popen` being the mock."""
        mitmdump = self.bin / "mitmdump"
        mitmdump.write_text("#!/bin/sh\nexit 1\n")
        mitmdump.chmod(0o755)

    def test_start_kills_a_process_that_never_starts_listening(self):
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
        assert process.calls == ["kill", "wait"], (
            f"the process is killed, then reaped: {process.calls}"
        )

    def test_start_without_mitmdump_on_path_raises_the_message_naming_mise_toml(self):
        with pytest.raises(OSError) as raised:
            self.server.start()

        expected = "mitmdump is not on PATH: declare mitmproxy in the project's mise.toml"
        said = str(raised.value)
        assert said == expected, f"the error reads {said!r}, not {expected!r}"


class TestTheImportBoundary:
    """ADR 0002, replay with mitmproxy: mitmproxy runs only as processes of its own environment."""

    def test_the_runner_and_its_plugin_import_without_mitmproxy(self):
        blocked = "import sys; sys.modules['mitmproxy'] = None; import wisebench.fixtures.plugin"

        result = subprocess.run([sys.executable, "-c", blocked], capture_output=True, text=True)

        assert result.returncode == 0, f"the plugin imports without mitmproxy: {result.stderr}"
