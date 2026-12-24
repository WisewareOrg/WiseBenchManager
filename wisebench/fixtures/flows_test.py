"""`flows.py`: one JSON line per flow, and what a read error does, with mitmproxy's reader mocked."""

import importlib.util
import json
import runpy
import sys
from collections.abc import Iterator
from io import BytesIO
from pathlib import Path
from types import ModuleType, SimpleNamespace

import pytest

_FLOWS = Path(__file__).with_name("flows.py")


class FlowReadError(Exception):
    """Mock of mitmproxy's read error."""


class Flow:
    """Mock of a mitmproxy flow that is not HTTP."""

    def __init__(self, is_replay: str | None, address: tuple[str, int]) -> None:
        """Hold the fields `flows.py` reads.

        Args:
            is_replay: The flow's `is_replay`.
            address: The flow's `server_conn.address`.
        """
        self.is_replay = is_replay
        self.server_conn = SimpleNamespace(address=address)


class HTTPFlow(Flow):
    """Mock of a mitmproxy HTTP flow."""

    def __init__(self, method: str, url: str, is_replay: str | None) -> None:
        """Hold the fields `flows.py` reads.

        Args:
            method: The request's method.
            url: The request's URL.
            is_replay: The flow's `is_replay`.
        """
        super().__init__(is_replay, ("unused", 0))
        self.request = SimpleNamespace(method=method, url=url)


class Reader:
    """Mock of `FlowReader`: yields `flows`, then raises after consuming `consume_before_error` bytes.

    Attributes:
        flows: The flows to yield.
        error: Raise after the flows.
        consume_before_error: Bytes of the snapshot read before the error; all of it if `None`.
    """

    flows: list[Flow] = []
    error: bool = False
    consume_before_error: int | None = None

    def __init__(self, buf: BytesIO) -> None:
        """Hold the buffer the reader was given.

        Args:
            buf: The snapshot's bytes.
        """
        self.buf = buf

    def stream(self) -> Iterator[Flow]:
        """Yield the flows, then fail if `error` is set.

        Yields:
            Flow: Each flow in `flows`.

        Raises:
            FlowReadError: `error` is set.
        """
        yield from self.flows
        if self.error:
            consume = self.consume_before_error
            self.buf.read() if consume is None else self.buf.read(consume)
            raise FlowReadError("truncated")


def _module(name: str, **attrs: object) -> ModuleType:
    """Build a module mock holding `attrs`.

    Args:
        name: The module's name.
        **attrs: Its attributes.

    Returns:
        ModuleType: The module.
    """
    module = ModuleType(name)
    for key, value in attrs.items():
        setattr(module, key, value)
    return module


@pytest.fixture
def flows(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> ModuleType:
    """Import `flows.py` by path against mock `mitmproxy` modules, with a three-byte snapshot file.

    Args:
        monkeypatch: pytest's monkeypatch fixture.
        tmp_path: The test's temporary folder.

    Returns:
        ModuleType: The imported `flows.py`.
    """
    exceptions = _module("mitmproxy.exceptions", FlowReadException=FlowReadError)
    flow = _module("mitmproxy.flow", Flow=Flow)
    http = _module("mitmproxy.http", HTTPFlow=HTTPFlow)
    mitm_io = _module("mitmproxy.io", FlowReader=Reader)
    package = _module("mitmproxy", exceptions=exceptions, flow=flow, http=http, io=mitm_io)
    for name, module in {
        "mitmproxy": package,
        "mitmproxy.exceptions": exceptions,
        "mitmproxy.flow": flow,
        "mitmproxy.http": http,
        "mitmproxy.io": mitm_io,
    }.items():
        monkeypatch.setitem(sys.modules, name, module)
    monkeypatch.setattr(Reader, "flows", [])
    monkeypatch.setattr(Reader, "error", False)
    monkeypatch.setattr(Reader, "consume_before_error", None)
    (tmp_path / "snapshot").write_bytes(b"abc")
    spec = importlib.util.spec_from_file_location("flows_under_test", _FLOWS)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class TestMain:
    """`flows.py` prints one JSON object per flow, in file order, and fails on a read error."""

    @pytest.fixture(autouse=True)
    def _setup(self, flows: ModuleType, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
        """Keep the module and the snapshot path for `run`.

        Args:
            flows: The imported `flows.py`.
            tmp_path: The test's temporary folder.
            monkeypatch: pytest's monkeypatch fixture.
        """
        self.flows, self.path, self.monkeypatch = flows, str(tmp_path / "snapshot"), monkeypatch

    def run(self, *args: str) -> None:
        """Run `main` with `args` and the snapshot path as the command line.

        Args:
            *args: Options placed before the path.
        """
        self.monkeypatch.setattr(sys, "argv", ["flows.py", *args, self.path])
        self.flows.main()

    def lines(self, capsys: pytest.CaptureFixture[str]) -> list[dict]:
        """Parse what `main` printed.

        Args:
            capsys: pytest's capture fixture.

        Returns:
            list[dict]: One object per printed line.
        """
        return [json.loads(line) for line in capsys.readouterr().out.splitlines()]

    def test_an_http_flow_prints_its_method_url_and_replay_state(self, capsys: pytest.CaptureFixture[str]) -> None:
        """An HTTP flow's line carries `request.method`, `request.url` and `is_replay`.

        Args:
            capsys: pytest's capture fixture.
        """
        Reader.flows = [HTTPFlow("GET", "http://a.test/x", "response")]

        self.run()

        assert self.lines(capsys) == [{"method": "GET", "url": "http://a.test/x", "is_replay": "response"}]

    def test_a_non_http_flow_prints_a_tcp_url_and_a_null_method(self, capsys: pytest.CaptureFixture[str]) -> None:
        """A flow that is not HTTP prints `tcp://<host>:<port>` with a null method.

        Args:
            capsys: pytest's capture fixture.
        """
        Reader.flows = [Flow(None, ("b.test", 443))]

        self.run()

        assert self.lines(capsys) == [{"method": None, "url": "tcp://b.test:443", "is_replay": None}]

    def test_flows_print_in_file_order(self, capsys: pytest.CaptureFixture[str]) -> None:
        """Lines come in the order the reader yields the flows.

        Args:
            capsys: pytest's capture fixture.
        """
        Reader.flows = [HTTPFlow("GET", "http://a.test/1", None), Flow(None, ("c.test", 1)), HTTPFlow("POST", "u", "x")]

        self.run()

        assert [line["url"] for line in self.lines(capsys)] == ["http://a.test/1", "tcp://c.test:1", "u"]

    def test_growing_prints_the_flows_before_a_read_error_at_the_end_of_the_snapshot(
        self, capsys: pytest.CaptureFixture[str]
    ) -> None:
        """With `--growing`, an error once the whole snapshot is consumed drops only the trailing record.

        Args:
            capsys: pytest's capture fixture.
        """
        Reader.flows = [HTTPFlow("GET", "http://a.test/x", None)]
        Reader.error = True

        self.run("--growing")

        assert [line["url"] for line in self.lines(capsys)] == ["http://a.test/x"]

    def test_a_read_error_without_growing_raises(self, capsys: pytest.CaptureFixture[str]) -> None:
        """Without `--growing`, the reader's error propagates, so the process exits non-zero.

        Args:
            capsys: pytest's capture fixture.
        """
        Reader.error = True

        with pytest.raises(FlowReadError):
            self.run()

        assert capsys.readouterr().out == "", "no line is printed for a failed read"

    def test_growing_raises_on_a_read_error_before_the_end_of_the_snapshot(self) -> None:
        """With `--growing`, an error with bytes left unread is corruption, not a partial tail."""
        Reader.error = True
        Reader.consume_before_error = 1

        with pytest.raises(FlowReadError):
            self.run("--growing")

    def test_run_as_a_script_prints_the_flows_of_the_file_named_on_the_command_line(
        self, capsys: pytest.CaptureFixture[str]
    ) -> None:
        """Running `flows.py` as `__main__` calls `main`, as `python -I flows.py <file>` does.

        Args:
            capsys: pytest's capture fixture.
        """
        Reader.flows = [HTTPFlow("GET", "http://a.test/x", None)]
        self.monkeypatch.setattr(sys, "argv", ["flows.py", self.path])

        runpy.run_path(str(_FLOWS), run_name="__main__")

        assert [line["url"] for line in self.lines(capsys)] == ["http://a.test/x"]
