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
            if consume is None:
                self.buf.read()
            else:
                self.buf.read(consume)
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

    @pytest.mark.parametrize(
        ("read", "printed"),
        [
            ([HTTPFlow("GET", "http://a.test/x", "response")], [("GET", "http://a.test/x", "response")]),
            ([Flow(None, ("b.test", 443))], [(None, "tcp://b.test:443", None)]),
            (
                [HTTPFlow("GET", "http://a.test/1", None), Flow(None, ("c.test", 1)), HTTPFlow("POST", "u", "x")],
                [("GET", "http://a.test/1", None), (None, "tcp://c.test:1", None), ("POST", "u", "x")],
            ),
        ],
        ids=["an http flow", "a flow that is not http", "file order"],
    )
    def test_a_flow_prints_its_method_url_and_replay_state_in_file_order(
        self, read: list[Flow], printed: list[tuple], capsys: pytest.CaptureFixture[str]
    ) -> None:
        """A flow's line carries its method (null if not HTTP), its URL (`tcp://host:port` if not HTTP) and `is_replay`.

        Args:
            read: The flows the mock reader yields.
            printed: The method, URL and replay state printed for each, in order.
            capsys: pytest's capture fixture.
        """
        Reader.flows = read

        self.run()

        assert [(line["method"], line["url"], line["is_replay"]) for line in self.lines(capsys)] == printed

    @pytest.mark.parametrize(
        ("options", "consumed_before_the_error", "printed"),
        [
            (["--growing"], None, ["http://a.test/x"]),
            ([], None, None),
            (["--growing"], 1, None),
        ],
        ids=["growing, error at the end", "not growing", "growing, error before the end"],
    )
    def test_a_read_error_drops_only_a_partly_written_trailing_record_and_only_when_growing(
        self,
        options: list[str],
        consumed_before_the_error: int | None,
        printed: list[str] | None,
        capsys: pytest.CaptureFixture[str],
    ) -> None:
        """A read error is raised unless `--growing` and every byte is consumed: then the flows before it print.

        Args:
            options: The options placed before the path.
            consumed_before_the_error: Bytes of the snapshot the reader consumes before it fails; None is all of them.
            printed: The URLs printed; None when the error is raised and nothing is printed.
            capsys: pytest's capture fixture.
        """
        Reader.flows = [HTTPFlow("GET", "http://a.test/x", None)]
        Reader.error = True
        Reader.consume_before_error = consumed_before_the_error

        if printed is None:
            with pytest.raises(FlowReadError):
                self.run(*options)
            assert capsys.readouterr().out == "", "no line is printed for a failed read"
        else:
            self.run(*options)
            assert [line["url"] for line in self.lines(capsys)] == printed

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
