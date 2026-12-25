"""`status.Watch` under Textual's Pilot, over real records and git, with a mock of labgrid.

labgrid answers from `labgrid_mock.Labgrid`, backed against a real coordinator in
`tests/contract/labgrid_adapter_test.py`. `BenchIO.jobs`, `BenchIO.preview` and
`bench_run.start_by_hand` are replaced, by autospecs, only where a test needs a call blocked,
failing or counted.
"""

import asyncio
import contextlib
import inspect
import json
import shutil
import stat
import subprocess
import threading
import time
import types
import unittest
from collections.abc import AsyncGenerator, Awaitable, Callable, Generator, Iterable
from functools import partial
from pathlib import Path
from types import SimpleNamespace
from typing import Any, NamedTuple
from unittest import mock

import pytest
from tenacity import AsyncRetrying, retry_if_exception_type, stop_after_delay, wait_fixed
from textual import events
from textual.widget import Widget
from textual.widgets import ContentSwitcher, DataTable, HelpPanel, Input, Log, Static, Tab, Tree
from textual.widgets.data_table import RowKey

from conftest import Systemctl
from tests.helpers import (
    MACHINE,
    add_settings,
    clone_into_state,
    remove_settings,
    repo_with_one_commit,
    run_unit_settings,
    start_argv,
    stop_argv,
)
from tests.labgrid_mock import install
from tests.status_helpers import (
    NAMES,
    OLDER,
    OLDEST,
    STAMP,
    job,
    output,
    queued,
    reports,
    run_log,
    started_log,
)
from wisebench.lab import bench_run
from wisebench.lab.labgrid_adapter import LabgridError
from wisebench.tui import bench_io, palette, status, view
from wisebench.tui.records import Records
from wisebench.tui.runlog import Section

SIZE = (120, 34)
NEVER = 3600
OFTEN = 0.02
BOARD = "zero"
NAME = "hand-zero-5585caf"
FIRST, SECOND, THIRD = "hand-zero-1111111", "hand-zero-2222222", "hand-zero-3333333"
QUESTION = "Start the timer? [y/N]"
UNRESOLVED = subprocess.CalledProcessError(128, ["git", "rev-parse"])


class SuiteRow(NamedTuple):
    """A suite stage's row: a test, or the suite's own output, as the view shows it.

    Attributes:
        name: The test's name, or `output` for the suite's own output.
        open: Whether the row is open.
        output: The row's lines.
    """

    name: str
    open: bool
    output: list


class BoardBox(NamedTuple):
    """The bottom bar's board box: the board it names, and whether it is outlined.

    Attributes:
        name: The board the box names.
        outlined: Whether the box is outlined.
    """

    name: str
    outlined: bool


class Held:
    """A call that does not return until it is released, or three seconds pass."""

    def __init__(self, outcome: object = None) -> None:
        """Hold a call that returns `outcome`.

        Args:
            outcome: What it returns; an exception is raised.
        """
        self.outcome = outcome
        self.started, self.released, self.returned = threading.Event(), threading.Event(), False

    def __call__(self, *args: object) -> object:
        """Block until released, then return the outcome, or raise it if it is an exception.

        Args:
            *args: The arguments of the call; ignored.

        Returns:
            The outcome.

        Raises:
            self.outcome: The outcome, when it is an exception.
        """
        self.started.set()
        self.released.wait(3)
        self.returned = True
        if isinstance(self.outcome, Exception):
            raise self.outcome
        return self.outcome


class WatchCase(unittest.IsolatedAsyncioTestCase):
    """A bench with its builder and one board, the board's records and checkout, and the view.

    `self.labgrid` is the labgrid mock.
    """

    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone: SimpleNamespace, systemctl: Systemctl, monkeypatch: pytest.MonkeyPatch) -> None:
        """Make the bench with its builder place and one board, and slow the periodic reads.

        Args:
            bench_clone: The mock state folder.
            systemctl: The recording mock of `systemctl`.
            monkeypatch: Replaces labgrid's calls and the view's periods.
        """
        self.clone, self.systemctl, self.monkeypatch = bench_clone, systemctl, monkeypatch
        self.labgrid = install(monkeypatch)
        self.labgrid.create_place(bench_run.BUILDER_PLACE)
        self.records = self.add_board(BOARD)
        add_settings(run_unit_settings())
        self.periods(read=NEVER, queue=NEVER)

    def add_board(self, name: str, access: bool = True) -> Path:
        """Make board `name`; its records' folder.

        Its place in labgrid, its checkout, its records and, with `access`, env.yaml.

        Args:
            name: The board's name.
            access: Whether to write the board's env.yaml.

        Returns:
            The board's records folder.
        """
        self.labgrid.create_place(name, machine=MACHINE)
        board = self.clone.root / "boards" / name
        (board / "records").mkdir(parents=True)
        (board / "checkout").mkdir()
        repo_with_one_commit(board / "checkout")
        if access:
            (board / "env.yaml").write_text("targets: {}\n")
        return board / "records"

    async def asyncSetUp(self) -> None:
        """Leave asyncio's debug mode, which `IsolatedAsyncioTestCase` turns on; it is slow."""
        asyncio.get_running_loop().set_debug(False)

    def periods(self, **seconds: float) -> None:
        """Set how often the disk and the queue are read.

        Args:
            **seconds: The seconds between reads, by what is read.
        """
        for name, each in seconds.items():
            self.monkeypatch.setattr(status.Watch, f"{name.upper()}_EVERY", each)

    def record(
        self, text: str, name: str = STAMP, target_suite: Iterable[dict] = (), records: Path | None = None
    ) -> None:
        """Write a run's `bench.log`, its started line naming the run `NAME`, and its report.

        Args:
            text: The text of the run's `bench.log`.
            name: The run's folder name.
            target_suite: The lines of the target suite's report.
            records: The records folder; the board's by default.
        """
        first, _, rest = text.partition("\n")
        if "run started" in first and " name=" not in first:
            text = f"{first} name={NAME}\n{rest}"
        suite = (records or self.records) / name / "target_suite"
        suite.mkdir(parents=True, exist_ok=True)
        (suite / "report.jsonl").write_text("".join(json.dumps(r) + "\n" for r in target_suite))
        (suite.parent / "bench.log").write_text(text)

    def live(self) -> None:
        """Hold the board under the runs' name, so the newest unfinished run is executing."""
        self.labgrid.hold(BOARD, user=NAME)

    @contextlib.contextmanager
    def holding_board(self) -> Generator[None]:
        """Hold the board under the runs' name for the block's duration.

        Yields:
            None: While the board is held.
        """
        self.live()
        try:
            yield
        finally:
            self.labgrid.release(BOARD, user=NAME)

    def give_the_bench_a_clone(self) -> None:
        """Make the clone `:run` resolves a ref in, from a repository with one commit."""
        origin = self.clone.root.parent / "origin"
        origin.mkdir()
        repo_with_one_commit(origin)
        clone_into_state(self.clone.root, origin)

    def wait_in_line(self, user: str, prio: int = -1) -> str:
        """Reserve the board as `user`, a job waiting in its line; the reservation's token.

        Args:
            user: The reserving user's name.
            prio: The reservation's priority.

        Returns:
            The reservation's token.
        """
        return self.labgrid.reserve(BOARD, user, prio)

    def waiting_users(self) -> list[str]:
        """The users waiting in the board's line, first in line first.

        Returns:
            The users.
        """
        return [waiter.user for waiter in self.labgrid.waiting(BOARD)]

    def mock_io(self, jobs: Iterable[dict] = ()) -> SimpleNamespace:
        """Replace `BenchIO.jobs`, `BenchIO.preview` and `bench_run.start_by_hand` by autospecs.

        A second call in one test resets the same mocks and serves `jobs`.

        Args:
            jobs: The jobs `BenchIO.jobs` lists.

        Returns:
            The mocks, as `jobs`, `preview` and `start`.
        """
        if getattr(self, "mocks", None) is not None:
            for each in vars(self.mocks).values():
                each.reset_mock()
                each.side_effect = None
            self.mocks.jobs.return_value = list(jobs)
            return self.mocks
        mocks = self.mocks = types.SimpleNamespace(
            jobs=self.enterContext(mock.patch.object(bench_io.BenchIO, "jobs", autospec=True, return_value=list(jobs))),
            preview=self.enterContext(
                mock.patch.object(
                    bench_io.BenchIO,
                    "preview",
                    autospec=True,
                    return_value={"sha": "5" * 40, "subject": "Fix it", "clean": True},
                )
            ),
            start=self.enterContext(
                mock.patch.object(bench_run, "start_by_hand", autospec=True, return_value=(NAME, "5" * 40))
            ),
        )
        return mocks

    def started(self, start: mock.Mock) -> list[tuple[str, str, str | None]]:
        """The board, ref and source of each `start_by_hand` call the view made.

        Args:
            start: The mock of `bench_run.start_by_hand`.

        Returns:
            The board, ref and source of each call.
        """
        signature = inspect.signature(bench_run.start_by_hand)
        calls = start.call_args_list
        bound = [signature.bind(*each.args, **each.kwargs).arguments for each in calls]
        return [(each["board"], each["ref"], each.get("source")) for each in bound]

    @contextlib.asynccontextmanager
    async def watch(self) -> AsyncGenerator[None]:
        """Open the view and wait for its first read of the records.

        Yields:
            None: While the view is open.
        """
        self.app = status.Watch(self.clone.root)
        async with self.app.run_test(size=SIZE) as self.pilot:
            count = len(list(self.records.glob("*/bench.log")))
            await self.assert_eventually(
                lambda: self.records_read, lambda value: value == count, "the records are read"
            )
            await self.pilot.pause()
            yield
            self.app.workers.cancel_all()

    async def assert_eventually(self, read: Callable[[], object], holds: Callable[[Any], bool], meaning: str) -> None:
        """Wait until what `read` returns `holds`, as a worker brings it about; fail naming it.

        Args:
            read: Reads the value the view shows.
            holds: Whether that value is the one waited for.
            meaning: What is waited for; the failure says it, then the last value read.
        """
        async for attempt in AsyncRetrying(
            stop=stop_after_delay(10),
            wait=wait_fixed(0.02),
            retry=retry_if_exception_type(AssertionError),
            reraise=True,
        ):
            with attempt:
                await self.pilot.pause()
                value = read()
                assert holds(value), f"{meaning}: {value!r}"

    @property
    def records_read(self) -> int:
        """How many runs the view has read."""
        return len(self.app.seen.runs)

    async def read(self) -> None:
        """Read the disk, as the view does on its period."""
        self.app.seen = self.app.io.look()
        await self.pilot.pause()

    async def press(self, *keys: str) -> None:
        """Press keys and let them take effect.

        Args:
            *keys: The keys to press.
        """
        await self.pilot.press(*keys)
        await self.pilot.pause()

    async def command(self, text: str) -> None:
        """Type a command or a search, and Enter.

        Args:
            text: The command or search typed.
        """
        await self.press(*text, "enter")

    @staticmethod
    def displayed(widget: Widget) -> bool:
        """Whether a widget and all it is in are displayed.

        Args:
            widget: The widget.

        Returns:
            Whether it is displayed.
        """
        return all(each.display for each in widget.ancestors_with_self if isinstance(each, Widget))

    def shown(self, selector: str) -> str:
        """The text of a displayed `Static`; blank while it is not displayed.

        Args:
            selector: The `Static`'s selector.

        Returns:
            Its text, or blank.
        """
        widget = self.app.query_one(selector, Static)
        return str(widget.content) if self.displayed(widget) else ""

    @property
    def message(self) -> str:
        """The message under the status bar."""
        return self.shown("#message")

    @property
    def tab(self) -> str | None:
        """The view showing."""
        return self.app.query_one(ContentSwitcher).current

    @property
    def stage(self) -> str:
        """The stage the list is on."""
        return self.row_of("#stages")

    @property
    def log(self) -> Log:
        """The log of a stage without tests."""
        return self.app.query_one(Log)

    @property
    def tests(self) -> list[SuiteRow]:
        """The suite stage's rows, in order."""
        rows = []
        for node in self.app.query_one(Tree).root.children:
            assert isinstance(node.data, Section), "a node under the root is a test"
            rows.append(SuiteRow(node.data.name, node.is_expanded, [leaf.data for leaf in node.children]))
        return rows

    @property
    def cursor_row(self) -> str:
        """What the cursor is on among the tests: a test's name, or a line of output."""
        cursor = self.app.query_one(Tree).cursor_node
        assert cursor is not None, "the cursor is on a node"
        data = cursor.data
        if isinstance(data, str):
            return data
        assert isinstance(data, Section), "a node is a test or a line of its output"
        return data.name

    def table(self, selector: str) -> list[tuple[str, dict[str, str]]]:
        """A table's rows: each one's key and the text of its headed cells, by heading.

        Args:
            selector: The table's selector.

        Returns:
            Each row's key and the text of its headed cells.
        """
        table = self.app.query_one(selector, DataTable)
        headings = [str(column.label) for column in table.ordered_columns]
        rows = []
        for row in table.ordered_rows:
            assert row.key.value is not None, "every row is added with a key"
            cells = {
                heading: str(cell).strip()
                for heading, cell in zip(headings, table.get_row(row.key), strict=True)
                if heading
            }
            rows.append((row.key.value, cells))
        return rows

    def sha_at_cursor(self) -> str:
        """The sha cell of the Queue row the cursor is on.

        Returns:
            The sha.
        """
        return dict(self.table("#queue-rows"))[self.row_of("#queue-rows")]["sha"]

    def keys_of(self, selector: str) -> list[str]:
        """The keys of a table's rows.

        Args:
            selector: The table's selector.

        Returns:
            The keys.
        """
        return [key for key, _ in self.table(selector)]

    def row_of(self, selector: str) -> str:
        """The key of the row a table's cursor is on.

        Args:
            selector: The table's selector.

        Returns:
            The key.
        """
        return self.keys_of(selector)[self.app.query_one(selector, DataTable).cursor_row]

    @property
    def typed(self) -> str | None:
        """The text of the command line; None while it is closed."""
        line = self.app.query_one(Input)
        return line.value if self.displayed(line) else None

    @property
    def question(self) -> str:
        """What the command line asks; blank while it is closed or holds text."""
        return self.app.query_one(Input).placeholder if self.typed == "" else ""

    def commands(self) -> list[list[str]]:
        """The `systemctl` calls that change the timer.

        Returns:
            The calls.
        """
        return [call for call in self.systemctl.calls if "is-active" not in call]


class TestRun(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: the Run tab.

    Run shows the run's title, stages and the selected stage's log, follows the board's run, and
    keeps what was read when a labgrid read fails.
    """

    async def test_a_live_run_shows_its_title_stages_output_and_state(self) -> None:
        """A live run shows its title stages output and state."""
        self.record(run_log("build", build=output("hello")))
        self.live()

        async with self.watch():
            title, stages = self.shown("#title"), self.keys_of("#stages")
            lines, state = list(self.log.lines), self.shown("#state")

            assert "PR #31" in title, f"the run's title: {title!r}"
            assert stages == list(NAMES), f"every stage of the run: {stages!r}"
            assert lines == ["hello"], f"the open stage's output: {lines!r}"
            assert "RUNNING" in state, f"the bench's state: {state!r}"

    async def test_a_failed_labgrid_read_keeps_what_was_read_and_says_why(self) -> None:
        """A failed labgrid read keeps what was read and says why."""
        self.periods(read=OFTEN)
        self.record(run_log("build"))
        self.live()

        async with self.watch():
            await self.assert_eventually(
                lambda: self.shown("#state"), lambda value: "RUNNING" in value, "the run is live"
            )
            self.labgrid.stop()
            await self.assert_eventually(lambda: self.message, lambda value: value != "", "the failed read is said")
            state = self.shown("#state")

            assert "RUNNING" in state, f"an unread holder is not taken as none: {state!r}"

    async def test_the_stage_shown_follows_the_run_until_one_is_picked_and_1_goes_back(self) -> None:
        """The stage shown follows the run until one is picked and 1 goes back."""
        self.record(run_log("build"))
        self.live()

        async with self.watch():
            followed = [self.stage]
            for name in ("bundle", "host_suite"):
                self.record(run_log(name))
                await self.read()
                followed.append(self.stage)
            await self.press("k")
            self.record(run_log("target_suite"))
            await self.read()
            picked = self.stage
            await self.press("1")
            back = self.stage

            assert followed == ["build", "bundle", "host_suite"], f"it follows with nothing picked: {followed!r}"
            assert picked == "bundle", f"a picked stage stays: {picked!r}"
            assert back == "target_suite", f"1 goes back to the stage running: {back!r}"

    async def test_output_appears_once_in_order_one_row_a_line(self) -> None:
        """Output appears once in order one row a line."""
        self.record(run_log("build", build=output("a", "b")))
        self.live()

        async with self.watch():
            self.record(run_log("build", build=output("a", "b", "", "x\N{LINE SEPARATOR}y", "c")))
            await self.read()

            rows = [line.strip() for line in self.log.lines]
            assert rows == ["a", "b", "", "x<2028>y", "c"], f"each line once, blank lines included: {rows!r}"

    async def test_another_stage_replaces_the_lines(self) -> None:
        """Another stage replaces the lines."""
        self.record(run_log("build", precondition=output("p"), build=output("a", "b")))
        self.live()

        async with self.watch():
            await self.press("k")
            lines = list(self.log.lines)

            assert lines == ["p"], f"only the stage shown: {lines!r}"

    async def test_the_log_follows_at_its_end_only(self) -> None:
        """The log follows at its end only."""
        lines = [f"line {i}" for i in range(100)]
        self.record(run_log("build", build=output(*lines)))
        self.live()

        async with self.watch():
            at_end = self.log.max_scroll_y
            await self.press("enter", "home")
            self.record(run_log("build", build=output(*lines, "more")))
            await self.read()
            held = self.log.scroll_y
            await self.press("G")
            self.record(run_log("build", build=output(*lines, "more", "and more")))
            await self.read()
            followed = self.log.scroll_y

            assert at_end > 0, f"the log is longer than its pane: {at_end!r}"
            assert held == 0, f"scrolled up, it holds still: {held!r}"
            assert followed == at_end + 2, f"G follows the log as it grows: {followed!r}, expected {at_end + 2!r}"

    async def test_a_read_that_works_after_a_failed_one_clears_what_it_said(self) -> None:
        """A read that works after a failed one clears what it said.

        Guards against the labgrid-is-down message staying on screen once labgrid answers again
        (`Watch.read_now`).
        """
        self.periods(read=OFTEN)
        self.record(run_log("build"))
        self.live()
        unreadable = threading.Event()
        look = bench_io.BenchIO.look

        def labgrid_down_while_unreadable(io: bench_io.BenchIO) -> object:
            """Read as `BenchIO.look` does, or fail as an unreachable labgrid does.

            Args:
                io: The board's io.

            Returns:
                What was read.

            Raises:
                LabgridError: While `unreadable` is set.
            """
            if unreadable.is_set():
                raise LabgridError("labgrid is down")
            return look(io)

        with mock.patch.object(bench_io.BenchIO, "look", autospec=True, side_effect=labgrid_down_while_unreadable):
            async with self.watch():
                unreadable.set()
                await self.assert_eventually(lambda: self.message, lambda value: value != "", "the failed read is said")
                unreadable.clear()
                await self.assert_eventually(lambda: self.message, lambda value: value == "", "the message clears")


class TestSuite(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: a suite stage's tests.

    A suite stage lists its tests, open when running or failed, with the suite's own output and
    each test's lines.
    """

    def suite(self, *body: str, results: Iterable[dict] = ()) -> None:
        """Record a run in its target suite.

        Args:
            *body: The pieces of the target suite's log.
            results: The lines of the target suite's report.
        """
        self.record(run_log("target_suite", target_suite="".join(body)), target_suite=results)

    async def test_running_and_failed_tests_are_open_and_one_that_passes_closes(self) -> None:
        """Running and failed tests are open and one that passes closes."""
        body = [queued("a", "b", "c", "d"), started_log("a", 26, "out a")]
        body += [started_log("b", 27, "out b"), started_log("c", 28, "out c")]
        self.suite(*body, results=[*reports("a"), *reports("b", "failed")])
        self.live()

        async with self.watch():
            before = {name: opened for name, opened, _ in self.tests}
            self.suite(*body, results=[*reports("a"), *reports("b", "failed"), *reports("c")])
            await self.read()
            after = {name: opened for name, opened, _ in self.tests}

            assert before == {"a": False, "b": True, "c": True, "d": False}, f"running and failed: {before!r}"
            assert after == {"a": False, "b": True, "c": False, "d": False}, f"c passed and closed: {after!r}"

    async def test_the_cursor_lands_on_the_first_failed_else_the_running_else_the_first(self) -> None:
        """The cursor lands on the first failed else the running else the first."""
        body = queued("a", "b", "c") + started_log("a", 26, "x")
        self.suite(body)
        self.live()

        async with self.watch():
            landed = [self.cursor_row]
            body += started_log("b", 27, "x")
            for text, results in (
                (body, reports("a")),
                (body + started_log("c", 28), [*reports("a"), *reports("b", "failed")]),
                (body, [*reports("a"), *reports("b")]),
            ):
                self.suite(text, results=results)
                await self.read()
                landed.append(self.cursor_row)
            await self.press("enter", "G")
            self.suite(body, output("y"))
            await self.read()
            kept = self.cursor_row

            assert landed == ["a", "b", "b", "a"], f"running, the next running, failed, the first: {landed!r}"
            assert kept == "c", f"with the focus in the tests, the cursor is the operator's: {kept!r}"

    async def test_a_suites_own_output_is_the_first_row_open_when_the_stage_errored(self) -> None:
        """A suites own output is the first row open when the stage errored."""
        for state, opened in (("error", True), ("failed", False)):
            with self.subTest(state):
                printed = output("collected 1 item")
                body = printed + queued("a") + started_log("a", 26, "x")
                text = run_log("target_suite", state, target_suite=body)
                self.record(run_log())
                self.record(text, OLDER, target_suite=reports("a"))

                async with self.watch():
                    await self.press("3", "j", "enter")
                    output_row, test = self.tests[:2]

                    assert output_row.name == "output", f"the suite's own output is first: {output_row.name!r}"
                    assert output_row.open is opened, f"open when the stage errored: {output_row.open!r}"
                    assert test.name == "a", f"the tests follow: {test.name!r}"

    async def test_a_fold_is_the_operators_and_a_test_opens_on_all_its_output(self) -> None:
        """A fold is the operators and a test opens on all its output."""
        body = queued("a", "b") + started_log("a", 26, "passed") + started_log("b", 27, "one")
        self.suite(body, results=reports("a"))
        self.live()

        async with self.watch():
            await self.press("enter", "space", "g", "space")
            left = [row.open for row in self.tests]
            self.suite(body, output("two"), results=reports("a"))
            await self.read()
            after_read = [row.open for row in self.tests]
            await self.press("G", "space")
            opened = self.tests

            assert left == [True, False], f"the passed test opened, the running one folded: {left!r}"
            assert after_read == [True, False], f"both stay as they were left: {after_read!r}"
            assert opened == [("a", True, ["passed"]), ("b", True, ["one", "two"])], (
                f"opened on all of its output: {opened!r}"
            )

    async def test_output_then_failure_lines_show_once_in_order_as_either_grows(self) -> None:
        """Output then failure lines show once in order as either grows."""
        self.suite(queued("a"), started_log("a", 26, "l1"))
        self.live()

        async with self.watch():
            shown = []
            for lines in (["l1", "l2"], ["l1", "l2", "l3", "l4"]):
                self.suite(
                    queued("a"),
                    started_log("a", 26, *lines),
                    results=reports("a", "failed", "boom"),
                )
                await self.read()
                shown.append(self.tests[0].output)

            assert shown == [
                ["l1", "l2", "t.py:3: boom"],
                ["l1", "l2", "l3", "l4", "t.py:3: boom"],
            ], f"output, then the failure, as either grows: {shown!r}"

    async def test_a_test_list_that_closes_and_opens_again_keeps_its_rows(self) -> None:
        """A test list that closes and opens again keeps its rows.

        Guards against a test list being filled a second time, doubling its rows, when it is expanded again
        (`Tests.on_tree_node_expanded`).
        """
        self.suite(queued("a"), started_log("a", 26, "out a"))
        self.live()

        async with self.watch():
            rows = self.tests
            root = self.app.query_one(Tree).root
            root.collapse()
            root.expand()
            await self.pilot.pause()

            assert self.tests == rows, f"opening the list again changes no test: {self.tests!r}, not {rows!r}"


class TestSearch(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: `/` and `n` search.

    `/` and `n` search the log shown, opening the test a match is in.
    """

    def on_screen(self, row: int) -> bool:
        """Whether a row of the log is on screen.

        Args:
            row: The row of the log.

        Returns:
            Whether it is on screen.
        """
        return 0 <= row - self.log.scroll_y < self.log.size.height

    async def test_search_goes_to_each_match_of_a_log(self) -> None:
        """Search goes to each match of a log."""
        lines = [f"line {i}" for i in range(200)]
        lines[20] = lines[150] = "needle"
        self.record(run_log("build", build=output(*lines)))
        self.live()

        async with self.watch():
            await self.command("/needle")
            first = self.on_screen(20), self.on_screen(150)
            await self.press("n")
            second = self.on_screen(20), self.on_screen(150)

            assert first == (True, False), f"the first match shows, the second not: {first!r}"
            assert second == (False, True), f"n shows the next match: {second!r}"

    async def test_search_matches_what_is_drawn_and_says_when_nothing_does(self) -> None:
        """Search matches what is drawn and says when nothing does."""
        self.record(run_log("build", build=output("2026-11-10 03:10:00 - INFO     - NOTE: first")))
        self.live()

        async with self.watch():
            await self.command("/NOTE")
            found = self.message
            await self.command("/2026")
            missed = self.message

            assert found == "", f"the drawn part matches: {found!r}"
            assert missed == "no match for 2026", f"kas's stamp is not drawn: {missed!r}"

    async def test_search_opens_the_test_a_match_is_in_and_goes_to_its_line(self) -> None:
        """Search opens the test a match is in and goes to its line."""
        body = queued("a", "b") + started_log("a", 26, "boot one", "x", "boot two")
        self.record(
            run_log("target_suite", target_suite=body + started_log("b", 27, "boot three")),
            target_suite=reports("a"),
        )
        self.live()

        async with self.watch():
            folded = self.tests[0].open
            await self.command("/boot")
            found, opened = [self.cursor_row], self.tests[0].open
            for _ in range(2):
                await self.press("n")
                found.append(self.cursor_row)

            assert folded is False, f"the test is folded before the search: {folded!r}"
            assert opened is True, f"the match's test opens: {opened!r}"
            assert found == ["boot one", "boot two", "boot three"], f"each in turn: {found!r}"

    async def test_search_says_when_no_test_or_line_of_a_test_list_holds_it(self) -> None:
        """A search of a test list that nothing in it matches says so, and the cursor stays."""
        body = queued("t.py::alpha") + started_log("t.py::alpha", 26, "boot")
        self.record(run_log("target_suite", target_suite=body), target_suite=reports("t.py::alpha"))
        self.live()

        async with self.watch():
            before = self.cursor_row
            await self.command("/nothing")

            assert self.message == "no match for nothing", f"it says nothing matches: {self.message!r}"
            assert self.cursor_row == before, f"the cursor stays: {self.cursor_row!r}, not {before!r}"

    async def test_search_goes_to_a_tests_name_without_opening_it(self) -> None:
        """Search goes to a tests name without opening it.

        Guards the search's match on a test's own name, which moves the cursor to the test and does not expand
        it (`Tests.go_to`).
        """
        body = queued("t.py::alpha", "t.py::beta")
        body += started_log("t.py::alpha", 26, "boot") + started_log("t.py::beta", 27, "boot")
        self.record(
            run_log("target_suite", target_suite=body), target_suite=[*reports("t.py::alpha"), *reports("t.py::beta")]
        )
        self.live()

        async with self.watch():
            before = self.cursor_row
            await self.command("/beta")
            found, opened = self.cursor_row, [row.open for row in self.tests]

            assert before == "t.py::alpha", f"the cursor starts on the first test: {before!r}"
            assert found == "t.py::beta", f"the cursor goes to the test the name is of: {found!r}"
            assert opened == [False, False], f"no test is opened by its name: {opened!r}"


class TestHistory(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: the History tab.

    History lists every run of the board on disk, and `Enter` shows one.
    """

    @property
    def run_shown(self) -> tuple[str, list[str]]:
        """The record the title names, and whether its tab names one."""
        named = [name for name in (STAMP, OLDER, OLDEST) if name in self.shown("#title")]
        return named[0], str(self.app.query_one("#tab-run", Tab).label).split()[2:]

    def three_runs(self) -> None:
        """Record three runs, the newest live."""
        self.record(run_log("build"))
        self.record(run_log(), OLDER)
        self.record(run_log(), OLDEST)
        self.live()

    async def test_a_run_that_ends_while_history_is_hidden_has_its_result_there(self) -> None:
        """A run that ends while history is hidden has its result there."""
        self.record(run_log("build"))

        async with self.watch():
            with self.holding_board():
                await self.read()
                await self.press("3")
                live = self.result_shown
                await self.press("1")
            self.record(run_log())
            await self.read()
            await self.press("3")
            ended = self.result_shown

            assert live == "running", f"it was running: {live!r}"
            assert ended == "passed", f"it ended: {ended!r}"

    @property
    def result_shown(self) -> str:
        """The result History shows for the newest run."""
        (_, newest), *_ = self.table("#history-rows")
        return newest["result"]

    async def test_enter_shows_the_run_under_the_cursor_and_the_newest_is_unnamed(self) -> None:
        """Enter shows the run under the cursor and the newest is unnamed."""
        self.three_runs()

        async with self.watch():
            await self.press("3", "j", "enter")
            past_tab, (past_record, past_named) = self.tab, self.run_shown
            await self.press("3", "g", "enter")
            tab, (record, named) = self.tab, self.run_shown

            assert past_tab == "run", f"Enter shows Run: {past_tab!r}"
            assert past_record == OLDER, f"the run under the cursor shows: {past_record!r}"
            assert past_named == [OLDER], f"its tab names it: {past_named!r}"
            assert tab == "run", f"Enter shows Run again: {tab!r}"
            assert record == STAMP, f"the newest run shows: {record!r}"
            assert named == [], f"the newest is unnamed on its tab: {named!r}"

    async def test_a_run_that_goes_from_the_disk_while_shown_gives_way_to_the_newest(self) -> None:
        """A run that goes from the disk while shown gives way to the newest.

        Guards against the Run tab staying on a run whose folder has gone, instead of following the newest
        (`Watch.watch_seen`).
        """
        self.three_runs()

        async with self.watch():
            await self.press("3", "j", "enter")
            picked = self.run_shown
            shutil.rmtree(self.records / OLDER)
            await self.read()
            left = self.run_shown

            assert picked == (OLDER, [OLDER]), f"the older run was shown: {picked!r}"
            assert left == (STAMP, []), f"the newest shows, unnamed: {left!r}"

    async def test_a_run_that_is_not_among_those_read_is_not_shown(self) -> None:
        """A run that is not among those read is not shown.

        Guards against opening a run the read does not hold, which would blank the Run tab (`Watch.open_run`).
        """
        self.three_runs()

        async with self.watch():
            await self.press("3")
            self.app.open_run("20200101T000000Z")
            await self.pilot.pause()

            assert self.tab == "history", f"the view does not move: {self.tab!r}"
            assert self.app.record is None, f"no run is named: {self.app.record!r}"

    async def test_a_row_with_no_record_opens_nothing(self) -> None:
        """A row with no record opens nothing.

        Guards against Enter on a History row with no record raising or opening a run (`Watch.show_record`).
        """
        self.three_runs()

        async with self.watch():
            await self.press("3")
            table = self.app.query_one("#history-rows", DataTable)
            table.post_message(DataTable.RowSelected(table, 0, RowKey(None)))
            await self.pilot.pause()

            assert self.tab == "history", f"the view does not move: {self.tab!r}"
            assert self.app.record is None, f"no run is named: {self.app.record!r}"

    async def test_older_and_newer_stop_at_the_ends_of_the_runs_and_act_only_on_the_run_tab(self) -> None:
        """Older and newer stop at the ends of the runs and act only on the run tab.

        Guards against stepping past the oldest or newest run, or acting on another tab (`Watch.action_step`).
        """
        self.three_runs()

        async with self.watch():
            await self.press("]")
            newest = self.run_shown
            await self.press("[", "[")
            oldest = self.run_shown
            await self.press("[")
            still_oldest = self.run_shown
            await self.press("3", "]")
            elsewhere, tab = self.app.record, self.tab

            assert newest == (STAMP, []), f"nothing is newer than the newest: {newest!r}"
            assert oldest == (OLDEST, [OLDEST]), f"two steps older: {oldest!r}"
            assert still_oldest == (OLDEST, [OLDEST]), f"nothing is older than the oldest: {still_oldest!r}"
            assert (elsewhere, tab) == (OLDEST, "history"), f"] on History steps nothing: {elsewhere!r}, {tab!r}"


class TestQueue(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: the Queue tab.

    Queue lists the board's waiting jobs from labgrid's reservation list, read on entering and
    each period.
    """

    async def test_the_queue_lists_the_jobs_waiting_in_the_boards_line(self) -> None:
        """The queue lists the jobs waiting in the boards line."""
        self.labgrid.hold(BOARD)
        self.wait_in_line("ci-zero-2222222", prio=-2)
        self.wait_in_line(FIRST, prio=-1)
        self.wait_in_line("alice", prio=0)

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(
                lambda: len(self.keys_of("#queue-rows")), lambda value: value == 3, "the queue"
            )

            rows = [cells for _, cells in self.table("#queue-rows")]
            assert [[row["source"], row["what"], row["sha"]] for row in rows] == [
                ["by hand", "", ""],
                ["by hand", "", "1111111"],
                ["merge queue", "", "2222222"],
            ], f"source, a blank what and the sha7 of each job, by priority, not age: {rows}"

    async def test_the_queue_is_read_on_entering_and_each_period_while_it_shows(self) -> None:
        """The queue is read on entering and each period while it shows."""
        io = self.mock_io()

        async with self.watch():
            unread = io.jobs.call_count
            await self.press("2")
            await self.assert_eventually(lambda: io.jobs.call_count, lambda value: value == 1, "read on entering")
            self.periods(queue=OFTEN)
            await self.press("1", "2")
            await self.assert_eventually(lambda: io.jobs.call_count, lambda value: value > 4, "read each period")
            await self.press("1")
            left = io.jobs.call_count
            await asyncio.sleep(20 * OFTEN)

            assert unread == 0, f"not read before it shows: {unread!r}"
            assert io.jobs.call_count == left, (
                f"not read while it does not show: {io.jobs.call_count!r}, expected {left!r}"
            )

    async def test_a_failed_read_says_why_keeps_the_rows_and_the_next_recovers(self) -> None:
        """A failed read says why keeps the rows and the next recovers."""
        io = self.mock_io([job(ticket="T3", sha="3333333")])
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(lambda: self.shas_shown(), lambda value: value == ["3333333"], "a read")
            io.jobs.side_effect = RuntimeError("labgrid is down")
            await self.assert_eventually(
                lambda: self.message, lambda value: value == "labgrid is down", "why it failed"
            )
            kept = self.shas_shown()
            io.jobs.side_effect = [[job(ticket="T4", sha="4444444")]] * 1000
            await self.assert_eventually(lambda: self.shas_shown(), lambda value: value == ["4444444"], "the next")

            assert kept == ["3333333"], f"the rows there were: {kept!r}"

    def shas_shown(self) -> list[str]:
        """The sha cell of each Queue row.

        Returns:
            The shas.
        """
        return [cells["sha"] for _, cells in self.table("#queue-rows")]

    async def test_the_cursor_stays_on_its_job_and_is_on_the_first_row_when_it_goes(self) -> None:
        """The cursor stays on its job and is on the first row when it goes."""

        def waiting(*shas: str) -> list[dict[str, str]]:
            """The jobs whose names end in `shas`.

            Args:
                *shas: The sha7 each job's name ends in.

            Returns:
                The jobs.
            """
            return [job(ticket=f"T{sha}", name=f"hand-zero-{sha}", sha=sha) for sha in shas]

        io = self.mock_io(waiting("3333333", "4444444", "9999999"))
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(lambda: len(self.shas_shown()), lambda value: value == 3, "a read")
            await self.press("j")
            at = [self.sha_at_cursor()]
            for jobs in (
                waiting("4444444", "9999999"),
                waiting("2222222", "3333333", "4444444"),
                waiting("2222222", "3333333"),
            ):
                io.jobs.return_value = jobs
                await self.assert_eventually(
                    self.shas_shown, lambda value, jobs=jobs: len(value) == len(jobs), "a read"
                )
                await self.pilot.pause()
                at.append(self.sha_at_cursor())

            assert at == ["4444444", "4444444", "4444444", "2222222"], f"its job, else the first: {at!r}"


class TestRunCommand(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: `:run`.

    `:run [-C <dir>] <ref>` previews the ref and starts a job on the shown board, as `bench
    test` does.
    """

    async def test_run_starts_a_job_on_the_shown_board_from_here_or_a_directory(self) -> None:
        """Run starts a job on the shown board from here or a directory."""
        io = self.mock_io()

        async with self.watch():
            for typed in ("HEAD", "-C src HEAD"):
                await self.command(f":run {typed}")
                said = f"started {NAME} 5555555"
                await self.assert_eventually(
                    lambda: self.message,
                    lambda value, said=said: said in value,
                    "the job's name and commit",
                )

            started = self.started(io.start)
            assert started == [(BOARD, "HEAD", None), (BOARD, "HEAD", "src")], (
                f"a job each on the shown board, the ref resolved here or in -C's: {started}"
            )

    async def test_a_job_that_cannot_be_started_is_said(self) -> None:
        """A job that cannot be started is said."""
        io = self.mock_io()
        io.start.side_effect = RuntimeError("labgrid is down")

        async with self.watch():
            await self.command(":run HEAD")
            await self.assert_eventually(
                lambda: self.message, lambda value: "labgrid is down" in value, "why it failed"
            )

    async def test_a_ref_that_does_not_resolve_starts_nothing_and_says_so(self) -> None:
        """A ref that does not resolve starts nothing and says so."""
        self.give_the_bench_a_clone()
        launch = self.enterContext(mock.patch.object(bench_run, "launch", autospec=True))

        async with self.watch():
            await self.command(":run nosuch")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: value == "nosuch does not resolve to a commit",
                "why not",
            )

            assert launch.call_args_list == [], f"no job is launched: {launch.call_args_list}"

    async def test_a_shown_board_whose_env_yaml_goes_stays_shown_and_run_refuses(self) -> None:
        """A shown board whose env yaml goes stays shown and run refuses."""
        async with self.watch():
            (self.records.parent / "env.yaml").unlink()
            await self.command(":run HEAD")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: f"{BOARD} has no env.yaml" in value,
                "why nothing starts",
            )
            box = str(self.app.query_one("#bottom").children[0].render()).strip()
            waiting = self.labgrid.tokens()

            assert box == BOARD, f"the board stays shown until b or B: {box}"
            assert waiting == [], f"nothing waits in labgrid: {waiting!r}"

    async def test_typing_run_shows_the_queue_and_what_the_ref_would_queue(self) -> None:
        """Typing run shows the queue and what the ref would queue."""
        async with self.watch():
            await self.press(*":run")
            before = self.tab
            await self.press(*" HEAD")
            await self.assert_eventually(
                lambda: self.shown("#preview"),
                lambda value: '"first", clean tree' in value,
                "the commit's subject",
            )
            after = self.tab

            assert before == "run", f"Run shows before a ref is typed: {before!r}"
            assert after == "queue", f"the Queue shows once a ref is typed: {after!r}"

    async def test_the_preview_is_of_the_newest_ref_and_goes_with_the_command_line(self) -> None:
        """The preview is of the newest ref and goes with the command line."""
        io = self.mock_io()
        slow, last = Held(UNRESOLVED), Held(UNRESOLVED)
        answers = {"a": slow, "ab": lambda: {"sha": "5" * 40, "subject": "of ab", "clean": True}}
        answers["abc"] = last
        io.preview.side_effect = lambda _bench, ref, _source=None: answers[ref]()

        async with self.watch():
            await self.press(*":run a")
            await self.assert_eventually(slow.started.is_set, bool, "the first preview began")
            await self.press("b")
            await self.assert_eventually(
                lambda: self.shown("#preview"), lambda value: "of ab" in value, "the newest ref's"
            )
            slow.released.set()
            await self.assert_eventually(lambda: slow.returned, bool, "the older one answered last")
            await self.pilot.pause(0.1)
            newest = self.shown("#preview")
            await self.press("c")
            await self.assert_eventually(last.started.is_set, bool, "another began")
            await self.press("escape")
            last.released.set()
            await self.assert_eventually(lambda: last.returned, bool, "and answered after Esc")
            await self.pilot.pause(0.1)
            closed = self.shown("#preview")

            assert "of ab" in newest, f"an older ref's answer is not shown: {newest!r}"
            assert closed == "", f"no preview without the command line: {closed!r}"


class TestRemoveCommand(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: `:remove`.

    `:remove` cancels the reservation of the job selected when the command line opened.
    """

    @pytest.fixture(autouse=True)
    def _two_jobs(self, _bench: None) -> None:
        """`FIRST` then `SECOND` wait for the board, held under the runs' name.

        `first_token` is `FIRST`'s reservation, for the test that cancels it outside the view.

        Args:
            _bench: Orders this fixture after the bench is made.
        """
        self.labgrid.hold(BOARD, user=NAME)
        self.first_token = self.wait_in_line(FIRST)
        self.wait_in_line(SECOND)
        self.periods(queue=OFTEN)

    async def selected(self, sha: str) -> None:
        """Wait for the cursor to be on the Queue row of `sha`.

        Args:
            sha: The sha7 of the row.
        """
        await self.assert_eventually(
            self.sha_at_cursor,
            lambda value: value == sha,
            f"the cursor is on {sha}",
        )

    async def test_remove_cancels_the_selected_jobs_reservation(self) -> None:
        """Remove cancels the selected jobs reservation."""
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press("j")
            await self.command(":remove")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: f"removed waiting job {SECOND}" in value,
                "what went",
            )
            waiting = self.waiting_users()

            assert waiting == [FIRST], f"only the selected job's reservation: {waiting!r}"

    async def test_remove_means_the_row_selected_when_the_line_opened(self) -> None:
        """Remove means the row selected when the line opened."""
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press(*":remove")
            self.labgrid.cancel(self.first_token)
            await self.selected("2222222")
            await self.press("enter")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: f"no waiting job {FIRST}" in value,
                "it had gone",
            )
            waiting = self.waiting_users()

            assert waiting == [SECOND], f"the row in its place stays: {waiting!r}"

    async def test_remove_on_the_running_run_removes_nothing(self) -> None:
        """Remove on the running run removes nothing."""
        self.record(run_log("build"))

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(
                lambda: len(self.keys_of("#queue-rows")), lambda value: value == 3, "the queue"
            )
            await self.press("g")
            await self.assert_eventually(lambda: self.row_of("#queue-rows"), lambda value: value == "running", "on it")
            await self.command(":remove")
            said = self.message
            waiting = self.waiting_users()

            assert "only a waiting job can be removed" in said, f"why not: {said!r}"
            assert waiting == [FIRST, SECOND], f"nothing is removed: {waiting!r}"

    async def test_remove_with_the_line_opened_on_another_tab_removes_nothing(self) -> None:
        """Remove with the line opened on another tab removes nothing."""
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press("1", *":run ")
            on_queue = self.tab
            await self.press(*["backspace"] * 4, *"remove", "enter")
            said = self.message
            waiting = self.waiting_users()

            assert on_queue == "queue", f"the Queue shows, its cursor on a waiting row: {on_queue!r}"
            assert "only a waiting job can be removed" in said, f"why not: {said!r}"
            assert waiting == [FIRST, SECOND], f"nothing is removed: {waiting!r}"


class TestBenchCommands(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: the timer.

    `:disable` stops the CI timer, `:enable` asks first, and any other command changes nothing.
    """

    async def test_disable_stops_the_timer_once_and_says_so(self) -> None:
        """Disable stops the timer once and says so."""
        async with self.watch():
            await self.command(":disable")
            await self.assert_eventually(
                lambda: self.message, lambda value: value == "timer stopped", "what came of it"
            )
            changes = self.commands()

            assert changes == [stop_argv("bench-run")], f"the timer is stopped once: {changes!r}"

    async def test_a_command_that_is_none_of_them_says_so_and_changes_nothing(self) -> None:
        """A command that is none of them says so and changes nothing."""
        for text in (":disabel", ":remove 5"):
            with self.subTest(text):
                self.systemctl.forget()
                async with self.watch():
                    await self.command(text)
                    await self.assert_eventually(
                        lambda: self.message,
                        lambda value, said=f"unknown command {text}": said in value,
                        "the command is refused",
                    )
                    changes = self.commands()

                    assert changes == [], f"the timer is left alone: {changes!r}"

    async def test_a_failure_to_stop_or_start_the_timer_is_shown(self) -> None:
        """A failure to stop or start the timer is shown."""
        for verb, commands in (("stop", [":disable"]), ("start", [":enable", "y"])):
            with self.subTest(verb):
                self.systemctl.forget()
                self.systemctl.answer(verb, returncode=1, stderr=f"no {verb}\n")
                async with self.watch():
                    for each in commands:
                        await self.command(each)

                    await self.assert_eventually(
                        lambda: self.message,
                        lambda value, said=f"systemctl failed: no {verb}": said in value,
                        "why not",
                    )

    async def test_enable_asks_and_y_enables(self) -> None:
        """Enable asks and y enables."""
        async with self.watch():
            await self.command(":enable")
            asked, before = self.question, self.commands()
            await self.press("y", "enter")
            await self.assert_eventually(
                lambda: self.message, lambda value: value == "timer started", "what came of it"
            )
            changes = self.commands()

            assert QUESTION in asked, f"it asks first: {asked!r}"
            assert before == [], f"nothing changes before the answer: {before!r}"
            assert changes == [start_argv("bench-run")], f"the timer is started: {changes!r}"

    async def test_any_other_answer_changes_nothing(self) -> None:
        """Any other answer changes nothing."""
        for keys in (["n", "enter"], ["enter"], ["escape"], ["Y", "enter"], ["y", "escape"]):
            with self.subTest(keys):
                self.systemctl.forget()
                async with self.watch():
                    await self.command(":enable")
                    asked = self.question
                    await self.press(*keys)
                    await self.pilot.pause(0.1)
                    changes = self.commands()

                    assert QUESTION in asked, f"it asked: {asked!r}"
                    assert changes == [], f"the timer is left alone: {changes!r}"

    async def test_a_command_line_opened_after_the_question_was_left_is_a_plain_one(self) -> None:
        """A command line opened after the question was left is a plain one."""
        async with self.watch():
            await self.command(":enable")
            asked = self.question
            await self.press("tab")
            await self.command(":disable")
            await self.assert_eventually(
                lambda: self.message, lambda value: "timer stopped" in value, "the command runs"
            )
            changes = self.commands()

            assert QUESTION in asked, f"it asked: {asked!r}"
            assert changes == [stop_argv("bench-run")], f"only what was typed: {changes!r}"

    async def test_without_a_run_unit_both_say_so_and_change_nothing(self) -> None:
        """Without a run unit both say so and change nothing."""
        remove_settings(run_unit_settings())
        for command in (":disable", ":enable"):
            with self.subTest(command):
                self.systemctl.forget()
                async with self.watch():
                    await self.command(command)
                    said, asked = self.message, self.question
                    await self.pilot.pause(0.1)
                    calls = self.systemctl.calls

                    assert "no [run] unit" in said, f"why not: {said!r}"
                    assert asked == "", f"it asks nothing: {asked!r}"
                    assert calls == [], f"systemctl is not called: {calls!r}"

    async def test_a_message_shows_beside_the_question_and_y_still_answers_it(self) -> None:
        """A message shows beside the question and y still answers it."""
        io = self.mock_io()
        held = io.jobs.side_effect = Held(RuntimeError("remote is down"))

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(held.started.is_set, bool, "a read began")
            await self.command(":enable")
            held.released.set()
            await self.assert_eventually(
                lambda: self.message, lambda value: "remote is down" in value, "the read failed"
            )
            asked, io.jobs.side_effect = self.question, None
            await self.command("y")
            await self.assert_eventually(
                lambda: self.message, lambda value: "timer started" in value, "the answer is taken"
            )
            changes = self.commands()

            assert QUESTION in asked, f"the question stays: {asked!r}"
            assert changes == [start_argv("bench-run")], f"the timer is started: {changes!r}"


class TestBoards(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: one board at a time.

    One board at a time: `b` / `B` switch, and only boards whose env.yaml is in are shown.
    """

    @pytest.fixture(autouse=True)
    def _three_boards(self, _bench: None) -> None:
        """Boards `alpha` and `zero` are open; `beta`, between them by name, has no env.yaml.

        Args:
            _bench: Orders this fixture after the bench is made.
        """
        self.alpha = self.add_board("alpha")
        self.add_board("beta", access=False)
        self.record(run_log(kind="test", ref="alpha-run", pr=None), records=self.alpha)
        self.record(run_log())

    @property
    def board_box(self) -> BoardBox:
        """The bottom bar's first box: its text, and whether it is outlined."""
        box = self.app.query_one("#bottom").children[0]
        return BoardBox(str(box.render()).strip(), bool(box.styles.border_left[0]))

    @property
    def history_whats(self) -> list[str]:
        """The what cell of each History row."""
        return [cells["what"] for _, cells in self.table("#history-rows")]

    async def test_the_view_opens_on_the_first_board_by_name_named_in_an_outlined_box(self) -> None:
        """The view opens on the first board by name named in an outlined box."""
        async with self.watch():
            box = self.board_box
            state_after_box = self.app.query_one("#bottom").children.index(self.app.query_one("#state"))
            title = self.shown("#title")

            assert box.name == "alpha", f"the first board by name shows: {box.name!r}"
            assert box.outlined, f"its box is outlined: {box}"
            assert state_after_box == 1, f"the state badge follows the board's box: {state_after_box!r}"
            assert "alpha-run" in title, f"alpha's run shows: {title!r}"

    async def test_b_shows_the_next_open_board_and_capital_b_the_previous(self) -> None:
        """B shows the next open board and capital b the previous."""
        async with self.watch():
            await self.press("b")
            board_after_b, title_after_b = self.board_box.name, self.shown("#title")
            await self.press("B")
            board_after_capital_b, title_after_capital_b = self.board_box.name, self.shown("#title")

            assert board_after_b == "zero", f"b skips beta, which has no env.yaml: {board_after_b!r}"
            assert "PR #31" in title_after_b, f"zero's run shows: {title_after_b!r}"
            assert board_after_capital_b == "alpha", f"B goes back: {board_after_capital_b!r}"
            assert "alpha-run" in title_after_capital_b, f"alpha's run shows again: {title_after_capital_b!r}"

    async def test_history_is_the_shown_boards_records(self) -> None:
        """History is the shown boards records."""
        async with self.watch():
            await self.press("3")
            alpha = self.history_whats
            await self.press("b", "3")
            await self.assert_eventually(
                lambda: self.history_whats, lambda value: value == ["PR #31"], "zero's records"
            )

            assert alpha == ["alpha-run"], f"alpha's records only: {alpha}"

    async def test_run_starts_the_job_on_the_shown_board(self) -> None:
        """Run starts the job on the shown board."""
        io = self.mock_io()

        async with self.watch():
            await self.press("b")
            await self.command(":run HEAD")
            await self.assert_eventually(lambda: io.start.called, bool, "a job is started")
            started = self.started(io.start)

            assert started == [("zero", "HEAD", None)], f"on zero, the board shown: {started!r}"

    async def test_a_read_of_a_board_no_longer_shown_is_dropped(self) -> None:
        """A read of a board no longer shown is dropped, whether it failed or not.

        Guards against a read of the board shown before the switch overwriting the board now shown
        (`Watch.read_now`).
        """
        look = bench_io.BenchIO.look
        for failing in (True, False):
            with self.subTest(failing=failing):
                async with self.watch():
                    stale = self.app.seen
                    held = Held(LabgridError("alpha is down") if failing else stale)

                    def read(io: bench_io.BenchIO, held: Held = held) -> object:
                        """Hold alpha's read; read any other board as `BenchIO.look` does.

                        Args:
                            io: The board's io.
                            held: The held read.

                        Returns:
                            What was read.
                        """
                        return held() if io.board == "alpha" else look(io)

                    with mock.patch.object(bench_io.BenchIO, "look", autospec=True, side_effect=read):
                        reading = asyncio.create_task(self.app.read_now())
                        await self.assert_eventually(held.started.is_set, bool, "alpha's read began")
                        await self.press("b")
                        await self.assert_eventually(
                            lambda: [run.ref for run in self.app.seen.runs],
                            lambda value: value == ["main"],
                            "the next board's runs are shown",
                        )
                        held.released.set()
                        await reading
                    await self.pilot.pause()

                    assert [run.ref for run in self.app.seen.runs] == ["main"], "alpha's read does not replace zero's"
                    assert self.message == "", f"alpha's failure is not said: {self.message!r}"

    async def test_b_with_no_board_open_leaves_the_board_shown(self) -> None:
        """B with no board open leaves the board shown.

        Guards against `B` raising or blanking the view when no board has an `env.yaml`
        (`Watch.action_board`).
        """
        async with self.watch():
            (self.alpha.parent / "env.yaml").unlink()
            (self.records.parent / "env.yaml").unlink()
            await self.press("b", "B")

            assert self.board_box.name == "alpha", f"the board stays shown: {self.board_box!r}"


class TestReads(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: reads never block.

    Reads never block the keys, and looking around writes nothing.
    """

    async def test_a_key_takes_effect_before_a_blocked_call_returns(self) -> None:
        """A key takes effect before a blocked call returns."""
        self.record(run_log())
        for name, keys, outcome in (
            ("jobs", ["2"], []),
            ("preview", [*":run x", "escape"], RuntimeError("no")),
            ("start", [*":run x", "enter"], (NAME, "5" * 40)),
            ("runs", [], []),
        ):
            with self.subTest(name):
                await self.assert_a_key_acts_while_blocked(name, keys, Held(outcome))

    async def assert_a_key_acts_while_blocked(self, name: str, keys: list[str], held: Held) -> None:
        """Press a key while a call is held, and assert it took effect before the call returned.

        Args:
            name: The call held: `jobs`, `preview`, `start` or `runs`.
            keys: The keys that start the call.
            held: The call, held until released.
        """
        io = self.mock_io()
        self.periods(read=OFTEN if name == "runs" else NEVER)
        async with self.watch():
            if name == "runs":
                self.monkeypatch.setattr(Records, "runs", held)
            else:
                getattr(io, name).side_effect = held
            await self.press(*keys)
            await self.assert_eventually(held.started.is_set, bool, "the call began")
            await self.press("3")
            tab, returned = self.tab, held.returned
            held.released.set()

            assert tab == "history", f"the key took effect: {tab!r}"
            assert not returned, f"before the call returned: {returned!r}"

    async def test_looking_around_and_cancelling_every_command_writes_nothing(self) -> None:
        """Looking around and cancelling every command writes nothing."""
        io = self.mock_io([job()])
        self.record(
            run_log("target_suite", target_suite=queued("a") + started_log("a", 26, "boot")),
            target_suite=reports("a"),
        )
        self.record(run_log(), OLDER)
        processes = []
        self.monkeypatch.setattr(subprocess, "Popen", lambda argv, **_: processes.append(argv))
        before = self.snapshot()

        async with self.watch():
            await self.press("[", "]", "enter", "space", "space", *"/boot", "enter", "n")
            await self.press("3", "j", "enter", "1", "?", "?", "2")
            await self.assert_eventually(
                lambda: len(self.keys_of("#queue-rows")), lambda value: value == 1, "the queue"
            )
            typed = []
            for command in (":run main", ":remove", ":disable", ":enable"):
                await self.press(*command)
                typed.append(self.typed)
                await self.press("escape")
            await self.command(":enable")
            asked = self.question
            await self.press("n", "enter")
            await self.read()
            await self.pilot.pause(0.1)
        after, changes = self.snapshot(), self.commands()

        assert typed == [":run main", ":remove", ":disable", ":enable"], f"each was typed: {typed!r}"
        assert QUESTION in asked, f"the question was asked: {asked!r}"
        assert after == before, f"no byte and no mtime changes: {after!r}, expected {before!r}"
        assert processes == [], f"no process is started: {processes!r}"
        assert changes == [], f"systemctl is only asked whether the timer is active: {changes!r}"
        called = {name for name in ("jobs", "preview", "start") if getattr(io, name).called}
        assert called == {"jobs", "preview"}, f"the jobs are only read; none is started: {called!r}"

    def snapshot(self) -> dict[str, tuple[int, int, bytes | None]]:
        """Every entry of the clone and the records: kind, mtime and bytes.

        Returns:
            Each path's kind, mtime and bytes.
        """
        found = {}
        for path in sorted([self.clone.root, *self.clone.root.rglob("*")]):
            info = path.lstat()
            body = path.read_bytes() if stat.S_ISREG(info.st_mode) else None
            found[str(path)] = (stat.S_IFMT(info.st_mode), info.st_mtime_ns, body)
        return found


class TestKeys(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: the key table.

    The key table, keys that arrive together acting as if typed one by one.
    """

    def sixty_runs(self) -> None:
        """Record sixty runs, so History is longer than its pane."""
        for i in range(60):
            self.record(run_log(), f"202611{i:02d}T030715Z")

    async def test_vim_keys_move_a_list_as_the_named_keys_do(self) -> None:
        """Vim keys move a list as the named keys do."""
        self.sixty_runs()
        for vim, key in (
            ("j", "down"),
            ("k", "up"),
            ("g", "home"),
            ("G", "end"),
            ("ctrl+d", "pagedown"),
            ("ctrl+u", "pageup"),
        ):
            with self.subTest(vim):
                async with self.watch():
                    await self.press("3")
                    by_vim, by_key = await self.from_row_30(vim), await self.from_row_30(key)

                    assert by_vim == by_key, f"{vim} moves to row {by_vim}, {key} to {by_key}"
                    assert by_vim != 30, f"{vim} moves the cursor off row 30: {by_vim}"

    async def test_g_and_capital_g_go_to_the_first_and_last_row(self) -> None:
        """G and capital g go to the first and last row."""
        self.sixty_runs()
        for vim, end in (("g", 0), ("G", 59)):
            with self.subTest(vim):
                async with self.watch():
                    await self.press("3")
                    landed = await self.from_row_30(vim)

                    assert landed == end, f"{vim} goes to row {end}, not {landed}"

    async def test_keys_that_arrive_together_act_in_the_order_typed(self) -> None:
        """Keys that arrive together act in the order typed."""
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)

        async with self.watch():
            await self.press("3")
            for key, character in (("j", "j"), ("enter", "\r")):
                self.app.post_message(events.Key(key, character))
            await self.assert_eventually(lambda: self.tab, lambda value: value == "run", "Enter opened a run")
            title = self.shown("#title")

            assert OLDER in title, f"the one j moved to: {title!r}"

    async def test_keys_typed_after_a_colon_in_one_burst_are_text(self) -> None:
        """Keys typed after a colon in one burst are text."""
        async with self.watch():
            for key, character in (
                ("colon", ":"),
                ("r", "r"),
                ("u", "u"),
                ("n", "n"),
                ("space", " "),
                ("1", "1"),
                ("n", "n"),
            ):
                self.app.post_message(events.Key(key, character))
            await self.assert_eventually(
                lambda: self.typed, lambda value: value == ":run 1n", "the whole burst is text"
            )
            tab = self.tab

            assert tab == "queue", f"`:run ` showed the Queue, and the `1` did not take it back: {tab!r}"

    async def test_keys_that_arrive_in_one_burst_act_as_if_typed_one_by_one(self) -> None:
        """Keys that arrive in one burst act as if typed one by one."""
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)
        self.give_the_bench_a_clone()
        self.labgrid.hold(BOARD)
        self.periods(queue=OFTEN)
        names = {":": "colon", "/": "slash", " ": "space", "\r": "enter", "\b": "backspace"}
        for label, before, burst, read, holds in (
            (
                "a key after a vim key",
                self.as_opened,
                ["3", "down", "\r"],
                lambda: self.shown("#title"),
                lambda value: OLDER in value,
            ),
            (
                "an edit before Enter",
                self.as_opened,
                [*":run ab", "\b", "c", "\r"],
                lambda: self.message,
                lambda value: "ac does not resolve" in value,
            ),
            (
                "a search, then n",
                self.as_opened,
                [*"/ab", "\r", "n"],
                lambda: (self.message, self.typed),
                lambda value: "no match for ab" in value[0] and value[1] is None,
            ),
            (
                "a vim key after Esc",
                self.on_the_queue,
                [*":x", "escape", "j"],
                self.sha_at_cursor,
                lambda value: value == "2222222",
            ),
            (
                "a command after a vim key",
                self.on_the_queue,
                ["j", *":remove", "\r"],
                self.waiting_users,
                lambda value: value == [FIRST, THIRD],
            ),
        ):
            with self.subTest(label):
                async with self.watch():
                    await before()
                    for key in burst:
                        character = key if len(key) == 1 else None
                        self.app.post_message(events.Key(names.get(key, key), character))
                    await self.assert_eventually(read, holds, f"{label}: the keys acted in order")

    async def as_opened(self) -> None:
        """Leave the view as it opened, on Run."""

    async def on_the_queue(self) -> None:
        """`FIRST`, `SECOND` and `THIRD` wait in the board's line, and no other; show their rows."""
        for token in self.labgrid.tokens():
            self.labgrid.cancel(token)
        for name in (FIRST, SECOND, THIRD):
            self.wait_in_line(name)
        await self.press("2")
        await self.assert_eventually(lambda: self.tab, lambda value: value == "queue", "the Queue shows")
        await self.assert_eventually(lambda: len(self.keys_of("#queue-rows")), lambda value: value == 3, "rows")

    async def from_row_30(self, key: str) -> int:
        """The row a key moves History's cursor to from row 30.

        Args:
            key: The key pressed.

        Returns:
            The row of the cursor.
        """
        table = self.app.query_one("#history-rows", DataTable)
        table.move_cursor(row=30)
        await self.press(key)
        return table.cursor_row

    async def test_colon_and_semicolon_open_the_command_line(self) -> None:
        """Colon and semicolon open the command line."""
        for key in ":;":
            with self.subTest(key):
                async with self.watch():
                    await self.press(key)
                    typed = self.typed

                    assert typed == ":", f"the line is open on a colon: {typed!r}"

    async def test_question_mark_shows_the_keys_panel_and_hides_it_again(self) -> None:
        """Question mark shows the keys panel and hides it again."""
        async with self.watch():
            await self.press("?")
            shown = len(self.app.screen.query(HelpPanel))
            await self.press("?")
            hidden = len(self.app.screen.query(HelpPanel))

            assert shown == 1, f"the first ? shows the keys panel: {shown} panels"
            assert hidden == 0, f"the second ? hides it: {hidden} panels"

    async def test_in_the_command_line_a_key_is_text_and_esc_gives_the_list_focus(self) -> None:
        """In the command line a key is text and esc gives the list focus."""
        async with self.watch():
            await self.press(*":q1j?")
            typed, tab = self.typed, self.tab
            await self.press("escape")
            focused = self.app.focused
            assert focused is not None, "esc gives the list focus"
            closed, focus = self.typed, focused.id

            assert typed == ":q1j?", f"every key is text: {typed!r}"
            assert tab == "run", f"no key acts: {tab!r}"
            assert closed is None, f"Esc closes the line: {closed!r}"
            assert focus == "stages", f"the view's list has focus: {focus!r}"

    async def test_colon_q_ends_the_view(self) -> None:
        """Colon q ends the view."""
        async with self.watch():
            running = self.app.is_running
            await self.pilot.press(*":q", "enter")
            await self.assert_eventually(lambda: self.app.is_running, lambda value: not value, "it ends")
            code = self.app.return_code

            assert running, f"it was running: {running!r}"
            assert not code, f"and that is no failure: {code!r}"


class TestCost(WatchCase):
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: bounded work.

    A key's and a read's work is bounded by what is drawn, not by the record's size.

    Attributes:
        BOUND: The most CPU seconds a key or a read may take.
    """

    BOUND = 0.5

    async def cpu(self, act: Callable[[], Awaitable[None]], *before: str) -> float:
        """The least CPU time, in seconds, of five goes at `act`, each after the keys `before`.

        Args:
            act: What is timed.
            *before: The keys pressed before each go.

        Returns:
            The least CPU time of the five goes.
        """
        times = []
        for _ in range(5):
            if before:
                await self.press(*before)
            start = time.process_time()
            await act()
            times.append(time.process_time() - start)
        return min(times)

    async def key(self, key: str, *before: str) -> float:
        """The CPU time of a key.

        Args:
            key: The key pressed.
            *before: The keys pressed before each go.

        Returns:
            The least CPU time.
        """
        return await self.cpu(partial(self.press, key), *before)

    def assert_within(self, costs: dict[str, float]) -> None:
        """Assert that each cost is within the bound.

        Args:
            costs: The CPU seconds of each case, by name.
        """
        over = {name: f"{cost * 1000:.0f} ms" for name, cost in costs.items() if cost > self.BOUND}
        assert over == {}, f"{over} over {self.BOUND * 1000:.0f} ms of {costs}"

    async def test_a_keys_cpu_is_bounded_on_a_large_record(self) -> None:
        """A keys cpu is bounded on a large record."""
        names = [f"t{i:03d}" for i in range(200)]
        lines = [f"line {i}" for i in range(120)]
        suite = queued(*names) + "".join(started_log(name, 26, *lines) for name in names)
        build = output(*(f"NOTE: line {i}" for i in range(12_000)))
        for i in range(600):
            self.record(run_log(), f"2025{i:06d}")
        self.record(
            run_log("target_suite", build=build, target_suite=suite),
            target_suite=[report for name in names for report in reports(name)],
        )
        self.live()

        async with self.watch():
            costs = {
                "j onto the suite": await self.key("j", "k"),
                "k onto the build": await self.key("k", "1", "k", "k"),
                "] back to it": await self.key("]", "1", "["),
                "1 from History": await self.key("1", "3"),
                "History j": await self.key("j", "3", "g"),
                "History G": await self.key("G", "3", "g"),
            }
            rows = len(self.keys_of("#history-rows"))
            await self.press("1", "enter")
            for key, before in (("j", "g"), ("k", "G"), ("G", "g"), ("g", "G")):
                costs[f"tests {key}"] = await self.key(key, before)
            await self.press("g", "space")
            first = self.tests[0]
            costs["unfold"] = await self.key("space", "space")

            assert rows == 601, f"every record is in History: {rows!r}"
            assert first.open, f"the first test opened: {first.open!r}"
            assert first.output == lines, f"on all of its lines: {len(first.output)} of {len(lines)}"
            self.assert_within(costs)

    async def test_a_live_reads_work_is_not_that_of_every_record_and_line(self) -> None:
        """A live reads work is not that of every record and line."""
        lines = [f"NOTE: line {i}" for i in range(12_000)]
        for i in range(2_000):
            self.record(run_log(), f"2025{i:06d}")
        self.record(run_log("build", build=output(*lines)))
        self.live()

        async with self.watch():
            before = self.log.line_count
            self.record(run_log("build", build=output(*lines, "new")))
            with (
                mock.patch.object(palette, "styled", side_effect=palette.styled) as cells,
                mock.patch.object(view, "shown_line", side_effect=view.shown_line) as shown,
            ):
                await self.read()
            after, handled, styled = self.log.line_count, shown.call_count, cells.call_count

            assert before == 12_000, f"every line shows: {before}"
            assert after == 12_001, f"the new line shows: {after}"
            assert handled == 1, f"only the new line is handled: {handled!r}"
            assert 0 < styled < 500, f"not a cell per record, with History hidden: {styled!r}"

    async def test_a_long_tests_work_is_the_rows_drawn_and_the_lines_added(self) -> None:
        """A long tests work is the rows drawn and the lines added."""
        lines = [f"line {i}" for i in range(12_000)]
        body = queued("a") + started_log("a", 26, *lines)
        self.record(run_log("target_suite", target_suite=body))
        self.live()

        async with self.watch():
            tree = self.app.query_one(Tree)
            await self.press("enter", "space")
            folded, cursor = self.tests[0].open, self.cursor_row
            with mock.patch.object(
                type(tree), "render_label", autospec=True, side_effect=type(tree).render_label
            ) as drawn:
                await self.press("space")
            opened, rows = self.tests[0].open, [leaf.id for leaf in tree.root.children[0].children]
            self.record(run_log("target_suite", target_suite=body + output("new")))
            await self.read()
            after = [leaf.id for leaf in tree.root.children[0].children]
            styled, bound = drawn.call_count, 3 * tree.size.height
            counted, counted_after = len(rows), len(after)

            assert folded is False, f"the test is folded first: {folded!r}"
            assert cursor == "a", f"the cursor is on the test: {cursor!r}"
            assert opened is True, f"space opens it: {opened!r}"
            assert counted == 12_000, f"with all of its lines: {counted} rows"
            assert 0 < styled <= bound, f"only drawn rows are styled: {styled}, at most {bound}"
            assert counted_after == 12_001, f"a new line is one row: {counted_after} rows"
            assert after[:-1] == rows, f"the rows before it are the same rows: {after[:-1]!r}, expected {rows!r}"


class TestAfterTheViewEnds(WatchCase):
    """ADR 0006 rev 1, `bench status --watch`: a call in flight when the view ends is dropped.

    A read, a preview or a change that returns after the view has stopped shows nothing, replaces
    nothing and starts no read.
    """

    @contextlib.contextmanager
    def view_stopped(self) -> Generator[None]:
        """Make the view report that it is no longer running for the block's duration.

        Yields:
            None: While the view reports it has stopped.
        """
        with mock.patch.object(status.Watch, "is_running", new_callable=mock.PropertyMock, return_value=False):
            yield

    def say_to_mock(self) -> mock.Mock:
        """Replace `Watch.say` by a mock that records what is said.

        Returns:
            The mock.
        """
        said = mock.Mock()
        self.monkeypatch.setattr(status.Watch, "say", said)
        return said

    async def finished(self, worker: str) -> None:
        """Wait until every worker of the view named `worker` has ended.

        Args:
            worker: The name of the view's worker method.
        """
        for each in [each for each in self.app.workers if each.name == worker]:
            await each.wait()

    async def release_after_stop(self, held: Held, worker: str | None = None) -> None:
        """Stop the view, let the held call return, and wait until the view has acted on it.

        Args:
            held: The blocked call.
            worker: The name of the view's worker method that made the call; None when the test
                awaits the call itself.
        """
        await self.assert_eventually(held.started.is_set, bool, "the call began")
        with self.view_stopped():
            held.released.set()
            await self.assert_eventually(lambda: held.returned, bool, "the call returned")
            if worker:
                await self.finished(worker)

    async def read_until_stopped(self, reads: mock.Mock) -> None:
        """Let the view read on its period, stop it, and assert that the periodic read ends.

        At most one more read follows the stop: one in flight, or the one a sleeping loop makes as it
        wakes. A loop that ignores the stop never ends, and the wait for it to end fails.

        Args:
            reads: The mock of `BenchIO.look` that counts the reads.
        """
        async with self.watch():
            await self.assert_eventually(lambda: reads.call_count, lambda value: value >= 3, "reads go on")
            with self.view_stopped():
                at_stop = reads.call_count
                await self.assert_eventually(
                    lambda: [each for each in self.app.workers if each.name == "read_disk" and each.is_running],
                    lambda running: running == [],
                    "the periodic read ends",
                )

                assert reads.call_count <= at_stop + 1, f"no read follows the stop: {at_stop}, {reads.call_count}"

    async def test_a_change_that_returns_after_the_view_ended_says_nothing(self) -> None:
        """A change that returns after the view ended says nothing.

        ADR 0006 rev 1 states the drop; this holds the `is_running` check that makes it, so a change's outcome
        is not said after the view ends (`Watch.write`).
        """
        held = Held("timer stopped")
        self.monkeypatch.setattr(bench_io.BenchIO, "disable", held)
        said = self.say_to_mock()

        async with self.watch():
            await self.command(":disable")
            await self.release_after_stop(held, "write")

            assert mock.call("timer stopped") not in said.call_args_list, (
                f"what came of the change is not said: {said.call_args_list!r}"
            )

    async def test_a_queue_read_that_returns_after_the_view_ended_shows_nothing(self) -> None:
        """A queue read that returns after the view ended shows nothing.

        ADR 0006 rev 1 states the drop; this holds the `is_running` check that makes it, so a queue read is
        not shown after the view ends (`Watch.read_queue`).
        """
        held = Held([job()])
        self.mock_io().jobs.side_effect = held

        async with self.watch():
            await self.press("2")
            await self.release_after_stop(held, "read_queue")

            assert self.app.entries == [], f"the jobs read are not shown: {self.app.entries!r}"

    async def test_a_preview_that_returns_after_the_view_ended_shows_nothing(self) -> None:
        """A preview that returns after the view ended shows nothing.

        ADR 0006 rev 1 states the drop; this holds the `is_running` check that makes it, so a preview is not
        shown after the view ends (`Watch.read_preview`).
        """
        held = Held({"sha": "5" * 40, "subject": "Fix it", "clean": True})
        self.mock_io().preview.side_effect = held

        async with self.watch():
            await self.press(*":run x")
            await self.release_after_stop(held, "read_preview")

            assert self.app.previewed is None, f"the preview is not shown: {self.app.previewed!r}"

    async def test_a_read_of_the_disk_that_returns_after_the_view_ended_replaces_nothing_and_says_nothing(
        self,
    ) -> None:
        """A read of the disk that returns after the view ended replaces nothing and says nothing.

        ADR 0006 rev 1 states the drop; this holds the `is_running` checks that make it, so a read of the disk
        is not shown after the view ends (`Watch.read_now`).
        """
        self.record(run_log())
        async with self.watch():
            before = self.app.seen
            said = self.say_to_mock()
            for outcome in (LabgridError("labgrid is down"), before._replace(runs=[])):
                held = Held(outcome)
                with mock.patch.object(bench_io.BenchIO, "look", autospec=True, side_effect=held):
                    reading = asyncio.create_task(self.app.read_now())
                    await self.release_after_stop(held)
                    await reading

                assert self.app.seen is before, f"what was read is not shown: {self.app.seen!r}"
                assert said.call_args_list == [], f"nothing is said: {said.call_args_list!r}"

    async def test_the_periodic_read_ends_with_the_view(self) -> None:
        """The periodic read ends with the view.

        ADR 0006 rev 1: no read follows the view's stop. Without the `is_running` check the loop never ends
        (`Watch.read_disk`).
        """
        self.periods(read=OFTEN)
        with mock.patch.object(bench_io.BenchIO, "look", autospec=True, side_effect=bench_io.BenchIO.look) as reads:
            await self.read_until_stopped(reads)
