"""`proxy.Proxy` and the `proxy` fixture, with `mitmdump` and its flow reader mocked."""

import hashlib
import json
import socket
import subprocess
import time
from collections.abc import Iterator
from pathlib import Path

import pytest

from wisebench.fixtures import proxy


class MockProcess:
    """A `Popen` mock: it may listen on the `--listen-port` it is given, exit, or hang when told to stop.

    It records what is done to it.
    """

    def __init__(self, listens: bool = False, exit_status: int | None = None, hangs: bool = False) -> None:
        """Start with no calls recorded.

        Args:
            listens: Accept connections on the `--listen-port` of the command line it is launched with.
            exit_status: The status `poll` reports; `None` while running.
            hangs: A timed `wait` raises `subprocess.TimeoutExpired`, as a process that ignores terminate.
        """
        self.calls: list[str] = []
        self.argv: list[str] = []
        self.listens = listens
        self.returncode = exit_status
        self.hangs = hangs
        self.listener: socket.socket | None = None

    def launch(self, argv: list[str], **_kwargs: object) -> "MockProcess":
        """Stand in for `subprocess.Popen`: listen if told to, and keep the command line.

        Args:
            argv: The command line.
            **_kwargs: Ignored.

        Returns:
            MockProcess: This mock.
        """
        self.argv = argv
        if self.listens:
            self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            self.listener.bind(("127.0.0.1", int(argv[argv.index("--listen-port") + 1])))
            self.listener.listen()
        return self

    def option(self, name: str) -> str:
        """The value after `name` on the command line.

        Args:
            name: The option, such as `--listen-port`.

        Returns:
            str: Its value.
        """
        return self.argv[self.argv.index(name) + 1]

    def poll(self) -> int | None:
        """The exit status, or `None` while running.

        Returns:
            int | None: The status.
        """
        return self.returncode

    def terminate(self) -> None:
        """Record the terminate."""
        self.calls.append("terminate")

    def kill(self) -> None:
        """Record the kill."""
        self.calls.append("kill")

    def wait(self, timeout: float | None = None) -> None:
        """Record the wait; a timed one raises when `hangs` is set.

        Args:
            timeout: The bound of a timed wait.

        Raises:
            subprocess.TimeoutExpired: `hangs` is set and `timeout` is given.
        """
        self.calls.append("wait")
        if self.hangs and timeout is not None:
            raise subprocess.TimeoutExpired("mitmdump", timeout)

    def close(self) -> None:
        """Stop listening."""
        if self.listener is not None:
            self.listener.close()


class TestStarting:
    """ADR 0002 rev 1, replay with mitmproxy: `start` raises `OSError` when mitmdump cannot serve.

    It leaves no process behind.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
        """Give the test an empty `PATH` folder and a `Proxy` over files in its temporary folder.

        Args:
            tmp_path: The test's temporary folder.
            monkeypatch: pytest's monkeypatch fixture.

        Yields:
            None: While the test runs; the mock process stops listening at the end.
        """
        self.folder, self.monkeypatch = tmp_path, monkeypatch
        self.process = MockProcess()
        self.bin = tmp_path / "bin"
        self.bin.mkdir()
        monkeypatch.setenv("PATH", str(self.bin))
        self.server = proxy.Proxy(tmp_path / "recording.har", tmp_path / "proxy.log", tmp_path / "proxy.flows")
        yield
        self.process.close()

    def launch(self, process: MockProcess) -> MockProcess:
        """Make `Popen` launch `process`, with mitmdump on `PATH`.

        Args:
            process: The mock the next `Popen` returns.

        Returns:
            MockProcess: `process`.
        """
        self.put_mitmdump_on_path()
        self.process = process
        self.monkeypatch.setattr(subprocess, "Popen", process.launch)
        return process

    def put_mitmdump_on_path(self) -> None:
        """An executable `mitmdump` on `PATH`; it is never run, `Popen` being the mock."""
        mitmdump = self.bin / "mitmdump"
        mitmdump.write_text("#!/bin/sh\nexit 1\n")
        mitmdump.chmod(0o755)

    def test_start_kills_a_process_that_never_starts_listening(self) -> None:
        """`start` gives up at the listen bound and kills, then reaps, the process."""
        process = self.launch(MockProcess())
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

    def test_start_listens_on_the_port_it_picked_and_passes_mitmdump_the_recording_and_flow_file(self) -> None:
        """`start` sets `port` to the loopback port it hands mitmdump, with the recording and flow file named."""
        process = self.launch(MockProcess(listens=True))

        self.server.start()

        assert process.argv[0] == str(self.bin / "mitmdump"), f"mitmdump is the one on PATH: {process.argv}"
        assert process.option("--server-replay") == str(self.folder / "recording.har"), f"{process.argv}"
        assert process.option("--save-stream-file") == str(self.folder / "proxy.flows"), f"{process.argv}"
        assert process.option("--listen-host") == "127.0.0.1", f"{process.argv}"
        assert self.server.port == int(process.option("--listen-port")) > 0, f"port {self.server.port}"

    def test_start_raises_when_the_process_exits_before_listening_and_reaps_it(self) -> None:
        """`start` names mitmdump's exit status and kills, then reaps, the process."""
        process = self.launch(MockProcess(exit_status=3))

        with pytest.raises(OSError) as raised:
            self.server.start()

        assert str(raised.value) == "mitmdump exited 3", f"the error reads {raised.value}"
        assert process.calls == ["kill", "wait"], f"the process is killed, then reaped: {process.calls}"

    def test_stop_terminates_and_waits_for_a_process_that_exits(self) -> None:
        """A process that exits when terminated is waited for and not killed."""
        process = self.launch(MockProcess(listens=True))
        self.server.start()

        self.server.stop()

        assert process.calls == ["terminate", "wait"], f"calls: {process.calls}"

    def test_stop_kills_and_reaps_a_process_that_ignores_terminate(self) -> None:
        """A process still running after the bound is killed, then reaped."""
        process = self.launch(MockProcess(listens=True, hangs=True))
        self.server.start()

        self.server.stop()

        assert process.calls == ["terminate", "wait", "kill", "wait"], f"calls: {process.calls}"

    def test_stop_before_start_is_refused(self) -> None:
        """`stop` on a `Proxy` never started fails with its message."""
        with pytest.raises(AssertionError, match="stop called before start"):
            self.server.stop()


class TestReadingFlows:
    """`served` and `killed` read the HAR and the flow file with `flows.py`, in the interpreter beside mitmdump.

    Attributes:
        RECORDED: The rows `flows.py` prints for the HAR.
        SAVED: The rows `flows.py` prints for the flow file.
    """

    RECORDED = [
        {"method": "GET", "url": "http://a.test/1", "is_replay": None},
        {"method": "GET", "url": "http://a.test/2", "is_replay": None},
    ]
    SAVED = [
        {"method": "GET", "url": "http://a.test/1", "is_replay": "response"},
        {"method": "GET", "url": "http://a.test/1", "is_replay": "response"},
        {"method": None, "url": "tcp://b.test:443", "is_replay": None},
        {"method": "GET", "url": "http://a.test/other", "is_replay": "response"},
        {"method": "GET", "url": "http://a.test/2", "is_replay": None},
    ]

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        """Put a `mitmdump` on `PATH` and make `flows.py` runs answer from the HAR and flow file mocks.

        Args:
            tmp_path: The test's temporary folder.
            monkeypatch: pytest's monkeypatch fixture.
        """
        self.bin = tmp_path / "bin"
        self.bin.mkdir()
        mitmdump = self.bin / "mitmdump"
        mitmdump.write_text("#!/bin/sh\n")
        mitmdump.chmod(0o755)
        monkeypatch.setenv("PATH", str(self.bin))
        self.har, self.saved = tmp_path / "r.har", tmp_path / "p.flows"
        self.server = proxy.Proxy(self.har, tmp_path / "p.log", self.saved)
        self.commands: list[list[str]] = []
        self.failure: subprocess.CalledProcessError | None = None

        def run(command: list[str], **_kwargs: object) -> subprocess.CompletedProcess[str]:
            """Answer a `flows.py` run with the rows of the file it is given.

            Args:
                command: The command line.
                **_kwargs: Ignored.

            Returns:
                subprocess.CompletedProcess[str]: The mock reader's output.

            Raises:
                subprocess.CalledProcessError: `failure` is set.
            """
            self.commands.append(command)
            if self.failure is not None:
                raise self.failure
            rows = self.RECORDED if command[-1] == str(self.har) else self.SAVED
            return subprocess.CompletedProcess(command, 0, stdout="".join(json.dumps(r) + "\n" for r in rows))

        monkeypatch.setattr(subprocess, "run", run)

    def test_served_counts_each_recorded_request_by_its_replayed_responses_alone(self) -> None:
        """A recorded request is counted once per `response` replay; an unserved one is 0, an unrecorded one absent."""
        served = self.server.served()

        assert served == {("GET", "http://a.test/1"): 2, ("GET", "http://a.test/2"): 0}, f"served {served}"

    def test_killed_lists_every_flow_that_was_not_a_response_replay_by_url_in_file_order(self) -> None:
        """A flow not replayed from the recording is named by its URL, or `tcp://<host>:<port>`, in file order."""
        assert self.server.killed() == ["tcp://b.test:443", "http://a.test/2"]

    def test_the_flow_file_is_read_as_growing_and_the_har_is_not(self) -> None:
        """The flow file, which mitmdump may still write, is read with `--growing`; the HAR is not."""
        self.server.served()

        har_run, flows_run = self.commands
        assert har_run[1:2] == ["-I"] and "--growing" not in har_run, f"the HAR is read plain: {har_run}"
        assert flows_run[-2:] == ["--growing", str(self.saved)], f"the flow file is read growing: {flows_run}"
        assert Path(har_run[0]) == self.bin / "python", f"the interpreter is the one beside mitmdump: {har_run}"
        assert Path(har_run[2]) == Path(proxy.__file__).with_name("flows.py"), f"{har_run}"

    def test_a_failed_read_raises_the_process_error(self) -> None:
        """A `flows.py` that exits non-zero raises `CalledProcessError` from `killed`."""
        self.failure = subprocess.CalledProcessError(1, "python")

        with pytest.raises(subprocess.CalledProcessError):
            self.server.killed()


class StartedProxy:
    """A `Proxy` mock the `proxy` fixture drives: it records what it was given and answers `served` and `killed`.

    Attributes:
        made: Every instance made.
        fail_with: What `start` raises, if set.
        log_text: What `start` writes to the log, if set.
    """

    made: list["StartedProxy"] = []
    fail_with: OSError | None = None
    log_text: str | None = None

    def __init__(self, har: str, log_path: Path, flows_path: Path) -> None:
        """Record the arguments.

        Args:
            har: The recording.
            log_path: Where mitmdump's output goes.
            flows_path: Where mitmdump's flows go.
        """
        self.har, self.log_path, self.flows_path = har, log_path, flows_path
        self.stopped = False
        StartedProxy.made.append(self)

    def start(self) -> None:
        """Write the log if `log_text` is set, then raise `fail_with` if it is set.

        Raises:
            OSError: `fail_with` is set.
        """
        if StartedProxy.log_text is not None:
            self.log_path.write_text(StartedProxy.log_text)
        if StartedProxy.fail_with is not None:
            raise StartedProxy.fail_with

    def stop(self) -> None:
        """Record the stop."""
        self.stopped = True

    def served(self) -> dict[tuple[str, str], int]:
        """Three requests served.

        Returns:
            dict[tuple[str, str], int]: Two recorded requests.
        """
        return {("GET", "u"): 2, ("GET", "v"): 1}

    def killed(self) -> list[str]:
        """Two flows killed.

        Returns:
            list[str]: Their URLs.
        """
        return ["x", "y"]


class TestTheProxyFixture:
    """The `proxy` fixture starts mitmdump on the recording, records its counts, and ends the session if it fails."""

    @pytest.fixture(autouse=True)
    def _setup(self, pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
        """Mock `Proxy` and write the inner suite's recording, with the plugin loaded by its entry point.

        Args:
            pytester: Runs the inner suite in process.
            monkeypatch: Restores `Proxy` and the environment.
            tmp_path: Holds the recording.
        """
        StartedProxy.made = []
        StartedProxy.fail_with = None
        StartedProxy.log_text = None
        monkeypatch.setattr(proxy, "Proxy", StartedProxy)
        monkeypatch.delenv("BENCH_RECORD_DIR", raising=False)
        self.pytester = pytester
        self.har = tmp_path / "recording.har"
        self.har.write_bytes(b"the recording")
        pytester.makeini("[pytest]\naddopts = -p no:randomly\n")
        pytester.makepyfile(
            test_inner=f"""
            import pytest

            @pytest.mark.parametrize("proxy", [{str(self.har)!r}], indirect=True, ids=["rec"])
            def test_x(proxy):
                assert proxy is not None

            @pytest.mark.parametrize("proxy", [{str(self.har)!r}], indirect=True, ids=["rec"])
            def test_y(proxy):
                assert proxy is not None
            """
        )

    def test_it_starts_a_proxy_per_use_on_the_recording_and_records_its_digest_and_counts_at_teardown(self) -> None:
        """Each use gets its own log and flow file, is stopped at the end, and records the digest and counts."""
        reprec = self.pytester.inline_run()

        teardowns = [r for r in reprec.getreports("pytest_runtest_logreport") if r.when == "teardown"]
        properties = [dict(r.user_properties) for r in teardowns]
        digest = hashlib.sha256(b"the recording").hexdigest()
        assert properties == [{"recording_sha256": digest, "served_count": 3, "killed_count": 2}] * 2, f"{properties}"
        first, second = StartedProxy.made
        assert [p.log_path.name for p in (first, second)] == ["proxy-test_x-0.log", "proxy-test_y-1.log"]
        assert [p.flows_path.name for p in (first, second)] == ["proxy-test_x-0.flows", "proxy-test_y-1.flows"]
        assert str(first.har) == str(self.har), f"it replays the recording the test named: {first.har}"
        assert first.stopped and second.stopped, "each proxy is stopped at teardown"

    @pytest.mark.parametrize("log", [None, "first line\nlast line\n"], ids=["no log", "a log"])
    def test_a_proxy_that_fails_to_start_ends_the_session_naming_the_test_and_the_log(self, log: str | None) -> None:
        """A start failure ends the session with exit status 2, the reason, and the log's text when there is one.

        Args:
            log: What mitmdump wrote before failing, or `None` if it wrote nothing.
        """
        StartedProxy.fail_with = OSError("mitmdump exited 1")
        StartedProxy.log_text = log

        result = self.pytester.runpytest_inprocess()

        output = result.stdout.str()
        assert result.ret == 2, f"the session ends with exit status 2: {result.ret}"
        assert "proxy: test_inner.py::test_x[rec]: mitmdump exited 1" in output, f"the reason is named: {output}"
        assert ("first line\nlast line" in output) is (log is not None), f"the log is shown only if written: {output}"
        assert "test_y" not in output.split("mitmdump exited 1", 1)[1], f"no later test runs: {output}"
