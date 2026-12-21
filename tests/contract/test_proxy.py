"""`Proxy` against a real mitmdump replaying a recorded HAR, and the `proxy` fixture around it."""

import contextlib
import hashlib
import inspect
import json
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from datetime import UTC, datetime

import pytest
from contract.pytester_suite import SuiteCase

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


def har_entry(url, body, method="GET", request_body=None):
    """One HAR entry: `method` of `url`, with `request_body` if given, answered 200 `body`."""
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


def fetch(port, url):
    """The body of `url` (a URL or a `Request`), fetched through the proxy on `port`, as text."""
    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({"http": f"http://127.0.0.1:{port}"})
    )
    return opener.open(url, timeout=5).read().decode()


def non_http_flow(port):
    """Tunnel bytes that are neither HTTP nor TLS through the proxy on `port`; their destination.

    A loopback listener takes the tunnel's far end, so the flow completes and is saved.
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


def write_har(path, entries):
    """Write a HAR file of `entries` at `path`; the path."""
    path.write_text(json.dumps({"log": {"version": "1.2", "entries": entries}}))
    return path


class ProxyCase:
    """A folder for recordings, logs and flow files; every proxy started is stopped at teardown."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path, monkeypatch):
        self.folder = tmp_path
        self.monkeypatch = monkeypatch
        self.log = tmp_path / "proxy.log"
        self.flows = tmp_path / "proxy.flows"
        with contextlib.ExitStack() as cleanup:
            self.cleanup = cleanup
            yield

    def recording(self, entries, name="recording.har"):
        """A HAR file of `entries` in the folder."""
        return write_har(self.folder / name, entries)

    def started(self, entries=HIT):
        """A running `Proxy` replaying a recording of `entries`, stopped at teardown."""
        server = proxy.Proxy(self.recording(entries), self.log, self.flows)
        server.start()
        self.cleanup.callback(server.stop)
        return server


class TestTheReplay(ProxyCase):
    """ADR 0002, replay with mitmproxy: a recorded request is served; anything else is killed.

    `served()` and `killed()` read mitmdump's own flow file back.
    """

    def test_start_serves_the_recorded_response(self):
        server = self.started()

        body = fetch(server.port, HIT_URL)

        served, killed = server.served(), server.killed()
        assert body == HIT_BODY, f"the recorded body is served: {body!r}"
        assert served == {("GET", HIT_URL): 1}, f"served once: {served}"
        assert killed == [], f"nothing killed: {killed}"

    def test_a_recorded_request_replays_every_time_it_is_repeated(self):
        server = self.started()

        bodies = [fetch(server.port, HIT_URL) for _ in range(2)]

        served = server.served()
        assert bodies == [HIT_BODY, HIT_BODY], f"each repeat is served: {bodies}"
        assert served == {("GET", HIT_URL): 2}, f"served twice: {served}"

    def test_killed_names_a_request_outside_the_recording(self):
        server = self.started()

        for _ in range(2):
            with pytest.raises(REFUSED):
                fetch(server.port, MISS_URL)

        killed, served = server.killed(), server.served()
        assert killed == [MISS_URL, MISS_URL], f"each miss is named by its URL: {killed}"
        assert served == {("GET", HIT_URL): 0}, f"nothing served: {served}"

    def test_https_replay_needs_no_reachable_upstream(self):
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

    def test_killed_names_a_tcp_flow_the_proxy_could_not_classify_as_http(self):
        server = self.started()

        destination = non_http_flow(server.port)
        server.stop()

        killed, served = server.killed(), server.served()
        assert killed == [destination], f"the flow is named by its destination: {killed}"
        assert served == {("GET", HIT_URL): 0}, f"served() is untouched by it: {served}"

    def test_a_proxy_nothing_reaches_reports_zero_for_every_recorded_request(self):
        server = self.started()

        server.stop()

        served, killed = server.served(), server.killed()
        assert served == {("GET", HIT_URL): 0}, f"every recorded request is listed, 0: {served}"
        assert killed == [], f"nothing killed: {killed}"

    def test_served_matches_on_method_and_url_together_not_on_the_url_alone(self):
        server = self.started(GET_AND_POST)

        body = fetch(server.port, BOTH_METHODS_URL)
        server.stop()

        served = server.served()
        assert body == GET_RESPONSE, f"the GET's response: {body!r}"
        assert served == {("GET", BOTH_METHODS_URL): 1, ("POST", BOTH_METHODS_URL): 0}, (
            f"served once, as the GET only: {served}"
        )

    def test_a_killed_request_is_never_counted_as_served_though_its_url_is_recorded(self):
        """A POST whose body is not the recorded one is killed."""
        server = self.started(GET_AND_POST)
        recorded = urllib.request.Request(BOTH_METHODS_URL, data=b"field=value")
        other = urllib.request.Request(BOTH_METHODS_URL, data=b"field=other")

        body = fetch(server.port, recorded)
        with pytest.raises(REFUSED):
            fetch(server.port, other)
        server.stop()

        served, killed = server.served(), server.killed()
        assert body == POST_RESPONSE, f"the recorded POST's response: {body!r}"
        assert served == {("GET", BOTH_METHODS_URL): 0, ("POST", BOTH_METHODS_URL): 1}, (
            f"only the recorded body is served: {served}"
        )
        assert killed == [BOTH_METHODS_URL], f"the other body is killed: {killed}"


class TestStarting(ProxyCase):
    """ADR 0002, replay with mitmproxy: `start` raises `OSError` when mitmdump cannot serve."""

    def test_start_raises_and_logs_mitmdumps_own_error_on_an_unreadable_recording(self):
        har = self.folder / "not_a_har_file"
        har.write_text("not a har file")
        server = proxy.Proxy(har, self.log, self.flows)

        with pytest.raises(OSError) as raised:
            server.start()

        said = str(raised.value)
        assert "mitmdump exited" in said, f"it says mitmdump exited: {said!r}"
        assert self.log.read_text().strip(), "mitmdump's own error is in the log"

    def test_start_kills_a_process_that_never_starts_listening(self):
        stand_in = NeverListens()
        self.monkeypatch.setattr(subprocess, "Popen", lambda *_args, **_kwargs: stand_in)
        self.monkeypatch.setattr(proxy, "_LISTEN_TIMEOUT", 0.3)
        self.monkeypatch.setattr(proxy, "_LISTEN_INTERVAL", 0.05)
        server = proxy.Proxy(self.recording(HIT), self.log, self.flows)
        since = time.monotonic()

        with pytest.raises(OSError):
            server.start()

        took = time.monotonic() - since
        assert took < 2, f"it gives up at the listen bound of 0.3 s, not {took:.1f} s"
        assert stand_in.killed, "the process is killed"
        assert stand_in.waited, "and reaped"

    def test_start_without_mitmdump_on_path_raises_the_message_naming_mise_toml(self):
        empty_bin = self.folder / "empty-bin"
        empty_bin.mkdir()
        self.monkeypatch.setenv("PATH", str(empty_bin))
        server = proxy.Proxy(self.recording(HIT), self.log, self.flows)

        with pytest.raises(OSError) as raised:
            server.start()

        expected = "mitmdump is not on PATH: declare mitmproxy in the project's mise.toml"
        said = str(raised.value)
        assert said == expected, f"the error reads {said!r}, not {expected!r}"


class NeverListens:
    """A `Popen` stand-in that never exits and never accepts a connection."""

    def __init__(self):
        self.killed = False
        self.waited = False

    def poll(self):
        """Still running."""
        return None

    def kill(self):
        """Record the kill."""
        self.killed = True

    def wait(self, *_args, **_kwargs):
        """Record the wait."""
        self.waited = True


class TestTheFlowFile(ProxyCase):
    """ADR 0002, replay with mitmproxy: the flow file mitmdump saves is read back while it grows.

    A trailing record cut mid-write is tolerated; any other read failure raises.
    """

    @pytest.fixture(autouse=True)
    def _recorded(self, _setup, capfd):
        """A real flow file from mitmdump: one replayed hit, then one killed miss, in that order."""
        self.capfd = capfd
        server = self.started()
        fetch(server.port, HIT_URL)
        with pytest.raises(REFUSED):
            fetch(server.port, MISS_URL)
        server.stop()
        self.recorded = self.flows.read_bytes()

    def reading(self, data):
        """A `Proxy` over the same recording whose flow file holds `data`."""
        flows = self.folder / "read.flows"
        flows.write_bytes(data)
        return proxy.Proxy(self.folder / "recording.har", self.log, flows)

    def test_a_cut_trailing_flow_record_yields_the_complete_flows_before_it(self):
        server = self.reading(self.recorded[:-5])

        served, killed = server.served(), server.killed()

        assert served == {("GET", HIT_URL): 1}, f"the hit before the cut record: {served}"
        assert killed == [], f"the cut miss is not read: {killed}"

    def test_a_flow_record_corrupted_before_the_trailing_record_raises(self):
        """The cause is shown on stderr."""
        length, _, _ = self.recorded.partition(b":")
        end = len(length) + 1 + int(length) + 1
        server = self.reading(self.recorded[:end] + b"\xff" + self.recorded[end:])

        with pytest.raises(subprocess.CalledProcessError):
            server.served()

        err = self.capfd.readouterr().err
        assert "FlowReadException" in err, f"mitmproxy's own error is shown: {err!r}"


SUITE_PROLOGUE = (
    "import socket\nimport urllib.error\nimport urllib.request\n\nimport pytest\n\n\n"
    + inspect.getsource(fetch)
    + "\n\n"
    + inspect.getsource(non_http_flow)
)


class TestTheProxyFixture(SuiteCase):
    """README "What a layer provides", the `proxy(har)` fixture, run in a layer's suite.

    It yields a `Proxy`; a miss neither fails the test nor ends the session; the recording's hash
    and the served and killed counts go into the record (README "The record").
    """

    @pytest.fixture(autouse=True)
    def _setup(self, _suite, tmp_path):
        self.har = write_har(tmp_path / "recording.har", HIT)

    def suite(self, body, har=None):
        """Run a suite whose `test_it` takes the proxy of `har` (the hit) and does `body`.

        A second test, `test_another`, runs after it.
        """
        test = (
            f"\n\n@pytest.mark.parametrize('proxy', [{str(har or self.har)!r}], indirect=True)\n"
            f"def test_it(proxy):\n    {body}\n\n\ndef test_another():\n    pass\n"
        )
        return self.run(SUITE_PROLOGUE + test)

    def recorded(self, record_dir):
        """`test_it`'s properties in the record's `report.jsonl`, by name."""
        reports = [
            json.loads(line) for line in (record_dir / "report.jsonl").read_text().splitlines()
        ]
        return {
            name: value
            for report in reports
            if "::test_it[" in report.get("nodeid", "")
            for name, value in report.get("user_properties", [])
        }

    def assert_passed(self, result):
        """Fail unless the suite exited 0 with both tests passed."""
        outcomes = result.parseoutcomes()
        assert result.ret == 0, f"the session exits 0, not {result.ret}"
        assert outcomes == {"passed": 2}, f"both tests pass: {outcomes}"

    def test_proxy_fixture_yields_a_proxy_and_records_the_recordings_sha256_and_counts(self):
        record_dir = self.in_a_job()

        result = self.suite(f"assert fetch(proxy.port, {HIT_URL!r}) == {HIT_BODY!r}")

        with open(self.har, "rb") as f:
            sha256 = hashlib.file_digest(f, "sha256").hexdigest()
        recorded = self.recorded(record_dir)
        logs = list(record_dir.glob("proxy-test_it-*.log"))
        self.assert_passed(result)
        assert recorded == {
            "recording_sha256": sha256,
            "served_count": 1,
            "killed_count": 0,
        }, f"the recording's hash and the counts: {recorded}"
        assert len(logs) == 1, f"one mitmdump log beside the report: {logs}"
        assert "[replay]" in logs[0].read_text(), "mitmdump's own log of the replay"

    def test_proxy_fixture_records_served_count_as_a_sum_of_replays_not_a_count_of_requests(self):
        record_dir = self.in_a_job()

        result = self.suite(
            f"assert [fetch(proxy.port, {HIT_URL!r}) for _ in range(2)] == {[HIT_BODY] * 2!r}"
        )

        recorded = self.recorded(record_dir)
        self.assert_passed(result)
        assert recorded["served_count"] == 2, f"each replay is counted: {recorded}"

    def test_proxy_fixture_records_a_kill_and_the_session_continues(self):
        record_dir = self.in_a_job()

        result = self.suite(
            "pytest.raises((urllib.error.URLError, ConnectionError), fetch, proxy.port, "
            f"{MISS_URL!r})"
        )

        recorded = self.recorded(record_dir)
        self.assert_passed(result)
        assert (recorded["served_count"], recorded["killed_count"]) == (0, 1), (
            f"the miss is counted killed and not served: {recorded}"
        )

    def test_proxy_fixture_records_a_tcp_flow_as_killed_and_the_session_continues(self):
        record_dir = self.in_a_job()

        result = self.suite("non_http_flow(proxy.port)")

        recorded = self.recorded(record_dir)
        self.assert_passed(result)
        assert recorded["killed_count"] == 1, f"the flow is counted killed: {recorded}"

    def test_proxy_fixture_serves_a_run_outside_a_job_and_writes_no_record(self):
        """No log, flow file or record is written outside pytest's temporary folders."""
        result = self.suite(f"assert fetch(proxy.port, {HIT_URL!r}) == {HIT_BODY!r}")

        written = self.written("report.jsonl", "run.json", "proxy-*")
        self.assert_passed(result)
        assert written == [], f"a run outside a job wrote {written}; it must write no record"

    def test_proxy_fixture_exits_2_on_an_unreadable_recording(self):
        bad = self.pytester.path / "not_a_har_file"
        bad.write_text("not a har file")

        result = self.suite("pass", har=bad)

        exits = [line for line in result.outlines if "mitmdump exited" in line]
        assert result.ret == 2, f"the session ends with exit 2, not {result.ret}"
        assert any("proxy: " in line and "::test_it" in line for line in exits), (
            f"the exit names the test and mitmdump's exit: {exits}"
        )


def test_the_runner_and_its_plugin_import_without_mitmproxy():
    """ADR 0002, replay with mitmproxy: mitmproxy runs only as processes of its own environment."""
    blocked = "import sys; sys.modules['mitmproxy'] = None; import wisebench.fixtures.plugin"

    result = subprocess.run([sys.executable, "-c", blocked], capture_output=True, text=True)

    assert result.returncode == 0, f"the plugin imports without mitmproxy: {result.stderr}"
