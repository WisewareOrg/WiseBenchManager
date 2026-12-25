"""`Proxy` against a real mitmdump replaying a recorded HAR, and the `proxy` fixture around it."""

import contextlib
import hashlib
import inspect
import json
import socket
import subprocess
import urllib.error
import urllib.request
from collections.abc import Iterator
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import pytest

from tests.contract.pytester_suite import SuiteCase
from wisebench.fixtures import proxy

HIT_URL = "http://example.invalid/hello"
HIT_BODY = "hello-body"
MISS_URL = "http://example.invalid/missing"

HTTPS_HIT_URL = "https://wisebench-proxy-test.invalid/hello"
HTTPS_HIT_BODY = "hello-from-replay"
HTTPS_MISS_URL = "https://wisebench-proxy-test.invalid/missing"

BOTH_METHODS_URL = "http://example.invalid/submit"
GET_RESPONSE = "from-get"
POST_RESPONSE = "from-post"

REFUSED = (urllib.error.URLError, ConnectionError)


def har_entry(url: str, body: str, method: str = "GET", request_body: str | None = None) -> dict[str, Any]:
    """One HAR entry: `method` of `url`, with `request_body` if given, answered 200 `body`.

    Args:
        url: The requested URL.
        body: The response's body text.
        method: The request's method.
        request_body: The request's body text; None for no body.

    Returns:
        The entry.
    """
    request = {"method": method, "url": url, "httpVersion": "HTTP/1.1", "headers": []}
    if request_body is not None:
        request["postData"] = {"text": request_body}
    return {
        "startedDateTime": datetime.now(UTC).isoformat(),
        "time": 0,
        "request": request,
        "response": {
            "status": 200,
            "httpVersion": "HTTP/1.1",
            "headers": [{"name": "Content-Type", "value": "text/plain"}],
            "content": {"text": body},
        },
    }


HIT = [har_entry(HIT_URL, HIT_BODY)]
GET_AND_POST = [
    har_entry(BOTH_METHODS_URL, GET_RESPONSE),
    har_entry(BOTH_METHODS_URL, POST_RESPONSE, method="POST", request_body="field=value"),
]


def port_of(server: proxy.Proxy) -> int:
    """The port a started `server` listens on.

    Args:
        server: A proxy `start` has run on.

    Returns:
        Its port.
    """
    assert server.port is not None, "start has run, so the port is set"
    return server.port


def fetch(port: int, url: str | urllib.request.Request) -> str:
    """The body of `url` (a URL or a `Request`), fetched through the proxy on `port`, as text.

    Args:
        port: The proxy's port.
        url: The URL, or a `Request`, to fetch.

    Returns:
        The response body.
    """
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({"http": f"http://127.0.0.1:{port}"}))
    return opener.open(url, timeout=5).read().decode()


def non_http_flow(port: int) -> str:
    """Tunnel bytes that are neither HTTP nor TLS through the proxy on `port`; their destination.

    A loopback listener takes the tunnel's far end, so the flow completes and is saved.

    Args:
        port: The proxy's port.

    Returns:
        The tunnel's destination, as `tcp://host:port`.
    """
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.settimeout(5)
        listener.bind(("127.0.0.1", 0))
        listener.listen(1)
        target = f"127.0.0.1:{listener.getsockname()[1]}"
        with socket.create_connection(("127.0.0.1", port), timeout=5) as client:
            client.sendall(f"CONNECT {target} HTTP/1.1\r\nHost: {target}\r\n\r\n".encode())
            reply = client.recv(4096)
            assert b"200" in reply, f"the proxy opens the tunnel: {reply!r}"
            client.sendall(b"not-http-or-tls\n")
            accepted, _ = listener.accept()
            with accepted:
                accepted.settimeout(5)
                accepted.recv(4096)
    return f"tcp://{target}"


def write_har(path: Path, entries: list[dict[str, Any]]) -> Path:
    """Write a HAR file of `entries` at `path`; the path.

    Args:
        path: Where the file goes.
        entries: The HAR entries.

    Returns:
        `path`.
    """
    path.write_text(json.dumps({"log": {"version": "1.2", "entries": entries}}))
    return path


class ProxyCase:
    """A folder for recordings, logs and flow files; every proxy started is stopped at teardown."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
        """Make the folder, log and flow-file paths, and open the stack that stops each proxy started.

        Args:
            tmp_path: The test's own temporary directory.
            monkeypatch: Patches the environment and restores it at teardown.
        """
        self.folder = tmp_path
        self.monkeypatch = monkeypatch
        self.log = tmp_path / "proxy.log"
        self.flows = tmp_path / "proxy.flows"
        with contextlib.ExitStack() as cleanup:
            self.cleanup = cleanup
            yield

    def recording(self, entries: list[dict[str, Any]], name: str = "recording.har") -> Path:
        """A HAR file of `entries` in the folder.

        Args:
            entries: The HAR entries.
            name: The file's name.

        Returns:
            The HAR file's path.
        """
        return write_har(self.folder / name, entries)

    def started(self, entries: list[dict[str, Any]] = HIT) -> proxy.Proxy:
        """A running `Proxy` replaying a recording of `entries`, stopped at teardown.

        Args:
            entries: The HAR entries replayed.

        Returns:
            The started proxy.
        """
        server = proxy.Proxy(self.recording(entries), self.log, self.flows)
        server.start()
        self.cleanup.callback(server.stop)
        return server


class TestTheReplay(ProxyCase):
    """ADR 0002 rev 1, replay with mitmproxy: a recorded request is served; anything else is killed.

    `served()` and `killed()` read mitmdump's own flow file back.
    """

    def test_start_serves_the_recorded_response(self) -> None:
        """Start serves the recorded response."""
        server = self.started()

        body = fetch(port_of(server), HIT_URL)

        served, killed = server.served(), server.killed()
        assert body == HIT_BODY, f"the recorded body is served: {body!r}"
        assert served == {("GET", HIT_URL): 1}, f"served once: {served}"
        assert killed == [], f"nothing killed: {killed}"

    def test_a_recorded_request_replays_every_time_it_is_repeated(self) -> None:
        """A recorded request replays every time it is repeated."""
        server = self.started()

        bodies = [fetch(port_of(server), HIT_URL) for _ in range(2)]

        served = server.served()
        assert bodies == [HIT_BODY, HIT_BODY], f"each repeat is served: {bodies}"
        assert served == {("GET", HIT_URL): 2}, f"served twice: {served}"

    def test_killed_names_a_request_outside_the_recording(self) -> None:
        """Killed names a request outside the recording."""
        server = self.started()

        for _ in range(2):
            with pytest.raises(REFUSED):
                fetch(port_of(server), MISS_URL)

        killed, served = server.killed(), server.served()
        assert killed == [MISS_URL, MISS_URL], f"each miss is named by its URL: {killed}"
        assert served == {("GET", HIT_URL): 0}, f"nothing served: {served}"

    def test_https_replay_needs_no_reachable_upstream(self) -> None:
        """Https replay needs no reachable upstream."""
        server = self.started([har_entry(HTTPS_HIT_URL, HTTPS_HIT_BODY)])
        curl = ["curl", "-s", "-k", "--proxy", f"http://127.0.0.1:{server.port}"]

        hit = subprocess.run([*curl, HTTPS_HIT_URL], capture_output=True, text=True, timeout=5)
        miss = subprocess.run([*curl, HTTPS_MISS_URL], capture_output=True, timeout=5)
        server.stop()

        killed, served = server.killed(), server.served()
        assert hit.stdout == HTTPS_HIT_BODY, f"the recorded body is served: {hit.stdout!r}"
        assert miss.returncode != 0, f"the miss's connection is killed: curl {miss.returncode}"
        assert killed == [HTTPS_MISS_URL], f"the miss is named: {killed}"
        assert served == {("GET", HTTPS_HIT_URL): 1}, f"the hit is served once: {served}"

    def test_killed_names_a_tcp_flow_the_proxy_could_not_classify_as_http(self) -> None:
        """Killed names a tcp flow the proxy could not classify as http."""
        server = self.started()

        destination = non_http_flow(port_of(server))
        server.stop()

        killed, served = server.killed(), server.served()
        assert killed == [destination], f"the flow is named by its destination: {killed}"
        assert served == {("GET", HIT_URL): 0}, f"served() is untouched by it: {served}"

    def test_a_proxy_nothing_reaches_reports_zero_for_every_recorded_request(self) -> None:
        """A proxy nothing reaches reports zero for every recorded request."""
        server = self.started()

        server.stop()

        served, killed = server.served(), server.killed()
        assert served == {("GET", HIT_URL): 0}, f"every recorded request is listed, 0: {served}"
        assert killed == [], f"nothing killed: {killed}"

    def test_served_matches_on_method_and_url_together_not_on_the_url_alone(self) -> None:
        """Served matches on method and url together not on the url alone."""
        server = self.started(GET_AND_POST)

        body = fetch(port_of(server), BOTH_METHODS_URL)
        server.stop()

        served = server.served()
        assert body == GET_RESPONSE, f"the GET's response: {body!r}"
        assert served == {("GET", BOTH_METHODS_URL): 1, ("POST", BOTH_METHODS_URL): 0}, (
            f"served once, as the GET only: {served}"
        )

    def test_a_killed_request_is_never_counted_as_served_though_its_url_is_recorded(self) -> None:
        """A POST whose body is not the recorded one is killed."""
        server = self.started(GET_AND_POST)
        recorded = urllib.request.Request(BOTH_METHODS_URL, data=b"field=value")
        other = urllib.request.Request(BOTH_METHODS_URL, data=b"field=other")

        body = fetch(port_of(server), recorded)
        with pytest.raises(REFUSED):
            fetch(port_of(server), other)
        server.stop()

        served, killed = server.served(), server.killed()
        assert body == POST_RESPONSE, f"the recorded POST's response: {body!r}"
        assert served == {("GET", BOTH_METHODS_URL): 0, ("POST", BOTH_METHODS_URL): 1}, (
            f"only the recorded body is served: {served}"
        )
        assert killed == [BOTH_METHODS_URL], f"the other body is killed: {killed}"


class TestStarting(ProxyCase):
    """ADR 0002 rev 1, replay with mitmproxy: `start` raises `OSError` when mitmdump cannot serve.

    The cases that need no real mitmdump are in `wisebench/fixtures/proxy_test.py`.
    """

    def test_start_raises_and_logs_mitmdumps_own_error_on_an_unreadable_recording(self) -> None:
        """Start raises and logs mitmdumps own error on an unreadable recording."""
        har = self.folder / "not_a_har_file"
        har.write_text("not a har file")
        server = proxy.Proxy(har, self.log, self.flows)

        with pytest.raises(OSError) as raised:
            server.start()

        said = str(raised.value)
        logged = self.log.read_text().strip()
        assert "mitmdump exited" in said, f"it says mitmdump exited: {said!r}"
        assert logged, f"mitmdump's own error is in the log: {logged!r}"


class TestTheFlowFile(ProxyCase):
    """ADR 0002 rev 1, replay with mitmproxy: the flow file mitmdump saves is read back while it grows.

    A trailing record cut mid-write is tolerated; any other read failure raises.
    """

    @pytest.fixture(autouse=True)
    def _recorded(self, _setup: None, capfd: pytest.CaptureFixture[str]) -> None:
        """A real flow file from mitmdump: one replayed hit, then one killed miss, in that order.

        Args:
            _setup: Orders this fixture after the case's setup fixture.
            capfd: Captures what file descriptors 1 and 2 receive.
        """
        self.capfd = capfd
        server = self.started()
        fetch(port_of(server), HIT_URL)
        with pytest.raises(REFUSED):
            fetch(port_of(server), MISS_URL)
        server.stop()
        self.recorded = self.flows.read_bytes()

    def reading(self, data: bytes) -> proxy.Proxy:
        """A `Proxy` over the same recording whose flow file holds `data`.

        Args:
            data: The flow file's content.

        Returns:
            The proxy reading that file.
        """
        flows = self.folder / "read.flows"
        flows.write_bytes(data)
        return proxy.Proxy(self.folder / "recording.har", self.log, flows)

    def test_a_cut_trailing_flow_record_yields_the_complete_flows_before_it(self) -> None:
        """A cut trailing flow record yields the complete flows before it."""
        server = self.reading(self.recorded[:-5])

        served, killed = server.served(), server.killed()

        assert served == {("GET", HIT_URL): 1}, f"the hit before the cut record: {served}"
        assert killed == [], f"the cut miss is not read: {killed}"

    def test_a_flow_record_corrupted_before_the_trailing_record_raises(self) -> None:
        """The cause is shown on stderr."""
        length, _, _ = self.recorded.partition(b":")
        end = len(length) + 1 + int(length) + 1
        server = self.reading(self.recorded[:end] + b"\xff" + self.recorded[end:])

        with pytest.raises(subprocess.CalledProcessError):
            server.served()

        err = self.capfd.readouterr().err
        assert "FlowReadException" in err, f"mitmproxy's own error is shown: {err!r}"


SUITE_PROLOGUE = "import urllib.error\nimport urllib.request\n\nimport pytest\n\n\n" + inspect.getsource(fetch)


class TestTheProxyFixture(SuiteCase):
    """README "What a layer provides", the `proxy(har)` fixture, run in a layer's suite.

    It yields a `Proxy`; a miss neither fails the test nor ends the session; the recording's hash
    and the served and killed counts go into the record (README "The record").
    """

    @pytest.fixture(autouse=True)
    def _setup(self, _suite: None, tmp_path: Path) -> None:
        """Write the recording the suite's proxy replays.

        Args:
            _suite: Orders this fixture after the suite case's own fixture.
            tmp_path: The test's own temporary directory.
        """
        self.har = write_har(tmp_path / "recording.har", HIT)

    def suite(self, body: str, har: Path | None = None) -> pytest.RunResult:
        """Run a suite whose `test_it` takes the proxy of `har` (the hit) and does `body`.

        A second test, `test_another`, runs after it.

        Args:
            body: The statements of `test_it`.
            har: The recording; None takes the hit recording.

        Returns:
            The suite's run.
        """
        test = (
            f"\n\n@pytest.mark.parametrize('proxy', [{str(har or self.har)!r}], indirect=True)\n"
            f"def test_it(proxy):\n    {body}\n\n\ndef test_another():\n    pass\n"
        )
        return self.run(SUITE_PROLOGUE + test)

    def recorded(self, record_dir: Path) -> dict[str, Any]:
        """`test_it`'s properties in the record's `report.jsonl`, by name.

        Args:
            record_dir: The record folder.

        Returns:
            The properties, by name.
        """
        reports = [json.loads(line) for line in (record_dir / "report.jsonl").read_text().splitlines()]
        return {
            name: value
            for report in reports
            if "::test_it[" in report.get("nodeid", "")
            for name, value in report.get("user_properties", [])
        }

    def assert_passed(self, result: pytest.RunResult) -> None:
        """Fail unless the suite exited 0 with both tests passed.

        Args:
            result: The suite's run.
        """
        outcomes = result.parseoutcomes()
        assert result.ret == 0, f"the session exits 0, not {result.ret}"
        assert outcomes == {"passed": 2}, f"both tests pass: {outcomes}"

    def test_proxy_fixture_yields_a_proxy_and_records_the_recordings_sha256_and_counts(self) -> None:
        """Proxy fixture yields a proxy and records the recordings sha256 and counts."""
        record_dir = self.in_a_job()

        result = self.suite(f"assert fetch(proxy.port, {HIT_URL!r}) == {HIT_BODY!r}")

        with open(self.har, "rb") as f:
            sha256 = hashlib.file_digest(f, "sha256").hexdigest()
        recorded = self.recorded(record_dir)
        logs = [path.read_text() for path in record_dir.glob("proxy-test_it-*.log")]
        self.assert_passed(result)
        assert recorded == {
            "recording_sha256": sha256,
            "served_count": 1,
            "killed_count": 0,
        }, f"the recording's hash and the counts: {recorded}"
        assert len(logs) == 1, f"one mitmdump log beside the report: {logs}"
        assert "[replay]" in logs[0], f"mitmdump's own log shows the replay: {logs[0][-300:]!r}"

    @pytest.mark.parametrize(
        ("body", "counts"),
        [
            pytest.param(
                f"assert [fetch(proxy.port, {HIT_URL!r}) for _ in range(2)] == {[HIT_BODY] * 2!r}",
                {"served_count": 2, "killed_count": 0},
                id="one request replayed twice",
            ),
            pytest.param(
                f"pytest.raises((urllib.error.URLError, ConnectionError), fetch, proxy.port, {MISS_URL!r})",
                {"served_count": 0, "killed_count": 1},
                id="a miss",
            ),
        ],
    )
    def test_proxy_fixture_records_its_counts_and_a_kill_never_ends_the_session(
        self, body: str, counts: dict[str, int]
    ) -> None:
        """`served_count` sums the replays, not the requests, and a kill is counted.

        Both of the suite's tests, `test_it` and `test_another`, still pass.

        Args:
            body: The statements of `test_it`.
            counts: The counts the record holds.
        """
        record_dir = self.in_a_job()

        result = self.suite(body)

        recorded = self.recorded(record_dir)
        both = {name: recorded.get(name) for name in ("served_count", "killed_count")}
        self.assert_passed(result)
        assert both == counts, f"the served and killed counts are {counts}, not {both}"

    def test_proxy_fixture_serves_a_run_outside_a_job_and_writes_no_record(self) -> None:
        """No log, flow file or record is written outside pytest's temporary folders."""
        result = self.suite(f"assert fetch(proxy.port, {HIT_URL!r}) == {HIT_BODY!r}")

        written = self.written("report.jsonl", "run.json", "proxy-*")
        self.assert_passed(result)
        assert written == [], f"a run outside a job wrote {written}; it must write no record"

    def test_proxy_fixture_exits_2_on_an_unreadable_recording(self) -> None:
        """Proxy fixture exits 2 on an unreadable recording."""
        bad = self.pytester.path / "not_a_har_file"
        bad.write_text("not a har file")

        result = self.suite("pass", har=bad)

        exits = [line for line in result.outlines if "mitmdump exited" in line]
        assert result.ret == 2, f"the session ends with exit 2, not {result.ret}"
        assert any("proxy: " in line and "::test_it" in line for line in exits), (
            f"the exit names the test and mitmdump's exit: {exits}"
        )
