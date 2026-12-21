"""`status.Watch` under Textual's Pilot, over real records and git, with a mock of labgrid.

labgrid answers from `labgrid_mock.Labgrid`, backed against a real coordinator in
`tests/contract/test_labgrid_adapter.py`. `BenchIO.jobs`, `BenchIO.preview` and
`bench_run.start_by_hand` are replaced, by autospecs, only where a test needs a call blocked,
failing or counted.
"""

import asyncio
import contextlib
import inspect
import json
import stat
import subprocess
import threading
import time
import types
import unittest
from functools import partial
from typing import NamedTuple
from unittest import mock

import pytest
from helpers import (
    MACHINE,
    add_settings,
    clone_into_state,
    remove_settings,
    repo_with_one_commit,
    run_unit_settings,
    start_argv,
    stop_argv,
)
from labgrid_mock import install
from status_helpers import (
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
from tenacity import AsyncRetrying, retry_if_exception_type, stop_after_delay, wait_fixed
from textual import events
from textual.widget import Widget
from textual.widgets import ContentSwitcher, DataTable, HelpPanel, Input, Log, Tab, Tree

from wisebench.lab import bench_run
from wisebench.tui import bench_io, palette, status, view
from wisebench.tui.records import Records

SIZE = (120, 34)
NEVER = 3600
OFTEN = 0.02
BOARD = "zero"
NAME = "hand-zero-5585caf"
QUESTION = "Start the timer? [y/N]"
UNRESOLVED = subprocess.CalledProcessError(128, ["git", "rev-parse"])


class SuiteRow(NamedTuple):
    """A suite stage's row: a test, or the suite's own output, as the view shows it."""

    name: str
    open: bool
    output: list


class BoardBox(NamedTuple):
    """The bottom bar's board box: the board it names, and whether it is outlined."""

    name: str
    outlined: bool


class Held:
    """A call that does not return until it is released, or three seconds pass.

    Args:
        outcome (object): What it returns; an exception is raised.
    """

    def __init__(self, outcome=None):
        self.outcome = outcome
        self.started, self.released, self.returned = threading.Event(), threading.Event(), False

    def __call__(self, *args):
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
    def _bench(self, bench_clone, systemctl, monkeypatch):
        self.clone, self.systemctl, self.monkeypatch = bench_clone, systemctl, monkeypatch
        self.labgrid = install(monkeypatch)
        self.labgrid.create_place(bench_run.BUILDER_PLACE)
        self.records = self.add_board(BOARD)
        add_settings(run_unit_settings())
        self.periods(read=NEVER, queue=NEVER)

    def add_board(self, name, access=True):
        """Make board `name`; its records' folder.

        Its place in labgrid, its checkout, its records and, with `access`, env.yaml.
        """
        self.labgrid.create_place(name, machine=MACHINE)
        board = self.clone.root / "boards" / name
        (board / "records").mkdir(parents=True)
        (board / "checkout").mkdir()
        repo_with_one_commit(board / "checkout")
        if access:
            (board / "env.yaml").write_text("targets: {}\n")
        return board / "records"

    async def asyncSetUp(self):
        """Leave asyncio's debug mode, which `IsolatedAsyncioTestCase` turns on; it is slow."""
        asyncio.get_running_loop().set_debug(False)

    def periods(self, **seconds):
        """Set how often the disk and the queue are read."""
        for name, each in seconds.items():
            self.monkeypatch.setattr(status.Watch, f"{name.upper()}_EVERY", each)

    def record(self, text, name=STAMP, target_suite=(), records=None):
        """Write a run's `bench.log`, its started line naming the run `NAME`, and its report."""
        first, _, rest = text.partition("\n")
        if "run started" in first and " name=" not in first:
            text = f"{first} name={NAME}\n{rest}"
        suite = (records or self.records) / name / "target_suite"
        suite.mkdir(parents=True, exist_ok=True)
        (suite / "report.jsonl").write_text("".join(json.dumps(r) + "\n" for r in target_suite))
        (suite.parent / "bench.log").write_text(text)

    def live(self):
        """Hold the board under the runs' name, so the newest unfinished run is executing."""
        self.labgrid.hold(BOARD, user=NAME)

    @contextlib.contextmanager
    def holding_board(self):
        """Hold the board under the runs' name for the block's duration."""
        self.live()
        try:
            yield
        finally:
            self.labgrid.release(BOARD, user=NAME)

    def give_the_bench_a_clone(self):
        """Make the clone `:run` resolves a ref in, from a repository with one commit."""
        origin = self.clone.root.parent / "origin"
        origin.mkdir()
        repo_with_one_commit(origin)
        clone_into_state(self.clone.root, origin)

    def wait_in_line(self, user, prio=-1):
        """Reserve the board as `user`, a job waiting in its line; the reservation's token."""
        return self.labgrid.reserve(BOARD, user, prio)

    def waiting_tokens(self):
        """The tokens of every reservation labgrid holds."""
        return self.labgrid.tokens()

    def mock_io(self, jobs=()):
        """Replace `BenchIO.jobs`, `BenchIO.preview` and `bench_run.start_by_hand` by autospecs.

        A second call in one test resets the same mocks and serves `jobs`.

        Returns:
            types.SimpleNamespace: The mocks, as `jobs`, `preview` and `start`.
        """
        if getattr(self, "mocks", None) is not None:
            for each in vars(self.mocks).values():
                each.reset_mock()
                each.side_effect = None
            self.mocks.jobs.return_value = list(jobs)
            return self.mocks
        mocks = self.mocks = types.SimpleNamespace(
            jobs=self.enterContext(
                mock.patch.object(bench_io.BenchIO, "jobs", autospec=True, return_value=list(jobs))
            ),
            preview=self.enterContext(
                mock.patch.object(
                    bench_io.BenchIO,
                    "preview",
                    autospec=True,
                    return_value={"sha": "5" * 40, "subject": "Fix it", "clean": True},
                )
            ),
            start=self.enterContext(
                mock.patch.object(
                    bench_run, "start_by_hand", autospec=True, return_value=(NAME, "5" * 40)
                )
            ),
        )
        return mocks

    def started(self, start):
        """The board, ref and source of each `start_by_hand` call the view made."""
        signature = inspect.signature(bench_run.start_by_hand)
        calls = start.call_args_list
        bound = [signature.bind(*each.args, **each.kwargs).arguments for each in calls]
        return [(each["board"], each["ref"], each.get("source")) for each in bound]

    @contextlib.asynccontextmanager
    async def watch(self):
        """Open the view and wait for its first read of the records."""
        self.app = status.Watch(self.clone.root)
        async with self.app.run_test(size=SIZE) as self.pilot:
            count = len(list(self.records.glob("*/bench.log")))
            await self.assert_eventually(
                lambda: self.records_read, lambda value: value == count, "the records are read"
            )
            await self.pilot.pause()
            yield
            self.app.workers.cancel_all()

    async def assert_eventually(self, read, holds, meaning):
        """Wait until what `read` returns `holds`, as a worker brings it about; fail naming it.

        Args:
            read (Callable[[], object]): Reads the value the view shows.
            holds (Callable[[object], bool]): Whether that value is the one waited for.
            meaning (str): What is waited for; the failure says it, then the last value read.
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
    def records_read(self):
        """How many runs the view has read."""
        return len(self.app.seen.runs)

    async def read(self):
        """Read the disk, as the view does on its period."""
        self.app.seen = self.app.io.look()
        await self.pilot.pause()

    async def press(self, *keys):
        """Press keys and let them take effect."""
        await self.pilot.press(*keys)
        await self.pilot.pause()

    async def command(self, text):
        """Type a command or a search, and Enter."""
        await self.press(*text, "enter")

    @staticmethod
    def displayed(widget):
        """Whether a widget and all it is in are displayed."""
        return all(each.display for each in widget.ancestors_with_self if isinstance(each, Widget))

    def shown(self, selector):
        """The text of a displayed `Static`; blank while it is not displayed."""
        widget = self.app.query_one(selector)
        return str(widget.content) if self.displayed(widget) else ""

    @property
    def message(self):
        """The message under the status bar."""
        return self.shown("#message")

    @property
    def tab(self):
        """The view showing."""
        return self.app.query_one(ContentSwitcher).current

    @property
    def stage(self):
        """The stage the list is on."""
        return self.row_of("#stages")

    @property
    def log(self):
        """The log of a stage without tests."""
        return self.app.query_one(Log)

    @property
    def tests(self):
        """The suite stage's rows, in order."""
        return [
            SuiteRow(node.data.name, node.is_expanded, [leaf.data for leaf in node.children])
            for node in self.app.query_one(Tree).root.children
        ]

    @property
    def cursor_row(self):
        """What the cursor is on among the tests: a test's name, or a line of output."""
        data = self.app.query_one(Tree).cursor_node.data
        return data if isinstance(data, str) else data.name

    def table(self, selector):
        """A table's rows: each one's key and the text of its headed cells, by heading."""
        table = self.app.query_one(selector, DataTable)
        headings = [str(column.label) for column in table.ordered_columns]
        return [
            (
                row.key.value,
                {
                    heading: str(cell).strip()
                    for heading, cell in zip(headings, table.get_row(row.key), strict=True)
                    if heading
                },
            )
            for row in table.ordered_rows
        ]

    def sha_at_cursor(self):
        """The sha cell of the Queue row the cursor is on."""
        return dict(self.table("#queue-rows"))[self.row_of("#queue-rows")]["sha"]

    def keys_of(self, selector):
        """The keys of a table's rows."""
        return [key for key, _ in self.table(selector)]

    def row_of(self, selector):
        """The key of the row a table's cursor is on."""
        return self.keys_of(selector)[self.app.query_one(selector, DataTable).cursor_row]

    @property
    def typed(self):
        """The text of the command line; None while it is closed."""
        line = self.app.query_one(Input)
        return line.value if self.displayed(line) else None

    @property
    def question(self):
        """What the command line asks; blank while it is closed or holds text."""
        return self.app.query_one(Input).placeholder if self.typed == "" else ""

    def forget_systemctl(self):
        """Start a table row with no `systemctl` call or answer of an earlier row."""
        self.systemctl.forget()

    def commands(self):
        """The `systemctl` calls that change the timer."""
        return [call for call in self.systemctl.calls if "is-active" not in call]


class TestRun(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: the Run tab.

    Run shows the run's title, stages and the selected stage's log, follows the board's run, and
    keeps what was read when a labgrid read fails.
    """

    async def test_a_live_run_shows_its_title_stages_output_and_state(self):
        self.record(run_log("build", build=output("hello")))
        self.live()

        async with self.watch():
            assert "PR #31" in self.shown("#title"), f"the run's title: {self.shown('#title')!r}"
            assert self.keys_of("#stages") == list(NAMES), (
                f"every stage of the run: {self.keys_of('#stages')!r}"
            )
            assert list(self.log.lines) == ["hello"], (
                f"the open stage's output: {list(self.log.lines)!r}"
            )
            assert "RUNNING" in self.shown("#state"), f"the bench's state: {self.shown('#state')!r}"

    async def test_a_failed_labgrid_read_keeps_what_was_read_and_says_why(self):
        self.periods(read=OFTEN)
        self.record(run_log("build"))
        self.live()

        async with self.watch():
            await self.assert_eventually(
                lambda: self.shown("#state"), lambda value: "RUNNING" in value, "the run is live"
            )
            self.labgrid.stop()
            await self.assert_eventually(
                lambda: self.message, lambda value: value != "", "the failed read is said"
            )

            assert "RUNNING" in self.shown("#state"), (
                f"an unread holder is not taken as none: {self.shown('#state')!r}"
            )

    async def test_the_stage_shown_follows_the_run_until_one_is_picked_and_1_goes_back(self):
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

            assert followed == ["build", "bundle", "host_suite"], (
                f"it follows with nothing picked: {followed!r}"
            )
            assert picked == "bundle", f"a picked stage stays: {picked!r}"
            assert self.stage == "target_suite", f"1 goes back to the stage running: {self.stage!r}"

    async def test_output_appears_once_in_order_one_row_a_line(self):
        self.record(run_log("build", build=output("a", "b")))
        self.live()

        async with self.watch():
            self.record(run_log("build", build=output("a", "b", "", "x\N{LINE SEPARATOR}y", "c")))
            await self.read()

            rows = [line.strip() for line in self.log.lines]
            assert rows == ["a", "b", "", "x<2028>y", "c"], (
                f"each line once, blank lines included: {rows!r}"
            )

    async def test_another_stage_replaces_the_lines(self):
        self.record(run_log("build", precondition=output("p"), build=output("a", "b")))
        self.live()

        async with self.watch():
            await self.press("k")

            assert list(self.log.lines) == ["p"], f"only the stage shown: {list(self.log.lines)!r}"

    async def test_the_log_follows_at_its_end_only(self):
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

            assert at_end > 0, f"the log is longer than its pane: {at_end!r}"
            assert held == 0, f"scrolled up, it holds still: {held!r}"
            assert self.log.scroll_y == at_end + 2, (
                f"G follows the log as it grows: {self.log.scroll_y!r}, expected {at_end + 2!r}"
            )


class TestSuite(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: a suite stage's tests.

    A suite stage lists its tests, open when running or failed, with the suite's own output and
    each test's lines.
    """

    def suite(self, *body, results=()):
        """Record a run in its target suite."""
        self.record(run_log("target_suite", target_suite="".join(body)), target_suite=results)

    async def test_running_and_failed_tests_are_open_and_one_that_passes_closes(self):
        body = [queued("a", "b", "c", "d"), started_log("a", 26, "out a")]
        body += [started_log("b", 27, "out b"), started_log("c", 28, "out c")]
        self.suite(*body, results=[*reports("a"), *reports("b", "failed")])
        self.live()

        async with self.watch():
            before = {name: opened for name, opened, _ in self.tests}
            self.suite(*body, results=[*reports("a"), *reports("b", "failed"), *reports("c")])
            await self.read()
            after = {name: opened for name, opened, _ in self.tests}

            assert before == {"a": False, "b": True, "c": True, "d": False}, (
                f"running and failed: {before!r}"
            )
            assert after == {"a": False, "b": True, "c": False, "d": False}, (
                f"c passed and closed: {after!r}"
            )

    async def test_the_cursor_lands_on_the_first_failed_else_the_running_else_the_first(self):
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

            assert landed == ["a", "b", "b", "a"], (
                f"running, the next running, failed, the first: {landed!r}"
            )
            assert self.cursor_row == "c", (
                f"with the focus in the tests, the cursor is the operator's: {self.cursor_row!r}"
            )

    async def test_a_suites_own_output_is_the_first_row_open_when_the_stage_errored(self):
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

                    assert output_row.name == "output", (
                        f"the suite's own output is first: {output_row.name!r}"
                    )
                    assert output_row.open is opened, (
                        f"open when the stage errored: {output_row.open!r}"
                    )
                    assert test.name == "a", f"the tests follow: {test.name!r}"

    async def test_a_fold_is_the_operators_and_a_test_opens_on_all_its_output(self):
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

            assert left == [True, False], (
                f"the passed test opened, the running one folded: {left!r}"
            )
            assert after_read == [True, False], f"both stay as they were left: {after_read!r}"
            assert self.tests == [("a", True, ["passed"]), ("b", True, ["one", "two"])], (
                f"opened on all of its output: {self.tests!r}"
            )

    async def test_output_then_failure_lines_show_once_in_order_as_either_grows(self):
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


class TestSearch(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: `/` and `n` search.

    `/` and `n` search the log shown, opening the test a match is in.
    """

    def on_screen(self, row):
        """Whether a row of the log is on screen."""
        return 0 <= row - self.log.scroll_y < self.log.size.height

    async def test_search_goes_to_each_match_of_a_log(self):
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

    async def test_search_matches_what_is_drawn_and_says_when_nothing_does(self):
        self.record(run_log("build", build=output("2026-11-10 03:10:00 - INFO     - NOTE: first")))
        self.live()

        async with self.watch():
            await self.command("/NOTE")
            found = self.message
            await self.command("/2026")

            assert found == "", f"the drawn part matches: {found!r}"
            assert self.message == "no match for 2026", (
                f"kas's stamp is not drawn: {self.message!r}"
            )

    async def test_search_opens_the_test_a_match_is_in_and_goes_to_its_line(self):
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


class TestHistory(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: the History tab.

    History lists every run of the board on disk, and `Enter` shows one.
    """

    @property
    def run_shown(self):
        """The record the title names, and whether its tab names one."""
        named = [name for name in (STAMP, OLDER, OLDEST) if name in self.shown("#title")]
        return named[0], str(self.app.query_one("#tab-run", Tab).label).split()[2:]

    def three_runs(self):
        """Record three runs, the newest live."""
        self.record(run_log("build"))
        self.record(run_log(), OLDER)
        self.record(run_log(), OLDEST)
        self.live()

    async def test_a_run_that_ends_while_history_is_hidden_has_its_result_there(self):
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

            assert live == "running", f"it was running: {live!r}"
            assert self.result_shown == "passed", f"it ended: {self.result_shown!r}"

    @property
    def result_shown(self):
        """The result History shows for the newest run."""
        (_, newest), *_ = self.table("#history-rows")
        return newest["result"]

    async def test_enter_shows_the_run_under_the_cursor_and_the_newest_is_unnamed(self):
        self.three_runs()

        async with self.watch():
            await self.press("3", "j", "enter")
            past_tab, (past_record, past_named) = self.tab, self.run_shown
            await self.press("3", "g", "enter")
            record, named = self.run_shown

            assert past_tab == "run", f"Enter shows Run: {past_tab!r}"
            assert past_record == OLDER, f"the run under the cursor shows: {past_record!r}"
            assert past_named == [OLDER], f"its tab names it: {past_named!r}"
            assert self.tab == "run", f"Enter shows Run again: {self.tab!r}"
            assert record == STAMP, f"the newest run shows: {record!r}"
            assert named == [], f"the newest is unnamed on its tab: {named!r}"


class TestQueue(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: the Queue tab.

    Queue lists the board's waiting jobs from labgrid's reservation list, read on entering and
    each period.
    """

    async def test_the_queue_lists_the_jobs_waiting_in_the_boards_line(self):
        self.labgrid.hold(BOARD)
        self.wait_in_line("ci-zero-2222222", prio=-2)
        self.wait_in_line("hand-zero-1111111", prio=-1)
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

    async def test_the_queue_is_read_on_entering_and_each_period_while_it_shows(self):
        io = self.mock_io()

        async with self.watch():
            unread = io.jobs.call_count
            await self.press("2")
            await self.assert_eventually(
                lambda: io.jobs.call_count, lambda value: value == 1, "read on entering"
            )
            self.periods(queue=OFTEN)
            await self.press("1", "2")
            await self.assert_eventually(
                lambda: io.jobs.call_count, lambda value: value > 4, "read each period"
            )
            await self.press("1")
            left = io.jobs.call_count
            await asyncio.sleep(20 * OFTEN)

            assert unread == 0, f"not read before it shows: {unread!r}"
            assert io.jobs.call_count == left, (
                f"not read while it does not show: {io.jobs.call_count!r}, expected {left!r}"
            )

    async def test_a_failed_read_says_why_keeps_the_rows_and_the_next_recovers(self):
        io = self.mock_io([job(token="T3", sha="3333333")])
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(
                lambda: self.shas_shown(), lambda value: value == ["3333333"], "a read"
            )
            io.jobs.side_effect = RuntimeError("labgrid is down")
            await self.assert_eventually(
                lambda: self.message, lambda value: value == "labgrid is down", "why it failed"
            )
            kept = self.shas_shown()
            io.jobs.side_effect = [[job(token="T4", sha="4444444")]] * 1000
            await self.assert_eventually(
                lambda: self.shas_shown(), lambda value: value == ["4444444"], "the next"
            )

            assert kept == ["3333333"], f"the rows there were: {kept!r}"

    def shas_shown(self):
        """The sha cell of each Queue row."""
        return [cells["sha"] for _, cells in self.table("#queue-rows")]

    async def test_the_cursor_stays_on_its_job_and_is_on_the_first_row_when_it_goes(self):
        def waiting(*shas):
            return [job(token=f"T{sha}", name=f"hand-zero-{sha}", sha=sha) for sha in shas]

        io = self.mock_io(waiting("3333333", "4444444", "9999999"))
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(
                lambda: len(self.shas_shown()), lambda value: value == 3, "a read"
            )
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

            assert at == ["4444444", "4444444", "4444444", "2222222"], (
                f"its job, else the first: {at!r}"
            )


class TestRunCommand(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: `:run`.

    `:run [-C <dir>] <ref>` previews the ref and starts a job on the shown board, as `bench
    test` does.
    """

    async def test_run_starts_a_job_on_the_shown_board_from_here_or_a_directory(self):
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

    async def test_a_job_that_cannot_be_started_is_said(self):
        io = self.mock_io()
        io.start.side_effect = RuntimeError("labgrid is down")

        async with self.watch():
            await self.command(":run HEAD")
            await self.assert_eventually(
                lambda: self.message, lambda value: "labgrid is down" in value, "why it failed"
            )

    async def test_a_ref_that_does_not_resolve_starts_nothing_and_says_so(self):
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

    async def test_a_shown_board_whose_env_yaml_goes_stays_shown_and_run_refuses(self):
        async with self.watch():
            (self.records.parent / "env.yaml").unlink()
            await self.command(":run HEAD")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: f"{BOARD} has no env.yaml" in value,
                "why nothing starts",
            )
            box = str(self.app.query_one("#bottom").children[0].render()).strip()

            assert box == BOARD, f"the board stays shown until b or B: {box}"
            assert self.waiting_tokens() == [], (
                f"nothing waits in labgrid: {self.waiting_tokens()!r}"
            )

    async def test_typing_run_shows_the_queue_and_what_the_ref_would_queue(self):
        async with self.watch():
            await self.press(*":run")
            before = self.tab
            await self.press(*" HEAD")
            await self.assert_eventually(
                lambda: self.shown("#preview"),
                lambda value: '"first", clean tree' in value,
                "the commit's subject",
            )

            assert before == "run", f"Run shows before a ref is typed: {before!r}"
            assert self.tab == "queue", f"the Queue shows once a ref is typed: {self.tab!r}"

    async def test_the_preview_is_of_the_newest_ref_and_goes_with_the_command_line(self):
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

            assert "of ab" in newest, f"an older ref's answer is not shown: {newest!r}"
            assert self.shown("#preview") == "", (
                f"no preview without the command line: {self.shown('#preview')!r}"
            )


class TestRemoveCommand(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: `:remove`.

    `:remove` cancels the reservation of the job selected when the command line opened.
    """

    FIRST, SECOND = "hand-zero-1111111", "hand-zero-2222222"

    @pytest.fixture(autouse=True)
    def _two_jobs(self, _bench):
        """Two jobs wait for the board, held under the runs' name."""
        self.labgrid.hold(BOARD, user=NAME)
        self.first = self.wait_in_line(self.FIRST)
        self.second = self.wait_in_line(self.SECOND)
        self.periods(queue=OFTEN)

    async def selected(self, sha):
        """Wait for the cursor to be on the Queue row of `sha`."""
        await self.assert_eventually(
            self.sha_at_cursor,
            lambda value: value == sha,
            f"the cursor is on {sha}",
        )

    async def test_remove_cancels_the_selected_jobs_reservation(self):
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press("j")
            await self.command(":remove")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: f"removed waiting job {self.SECOND}" in value,
                "what went",
            )

            assert self.waiting_tokens() == [self.first], (
                f"only the selected job's reservation: {self.waiting_tokens()!r}"
            )

    async def test_remove_means_the_row_selected_when_the_line_opened(self):
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press(*":remove")
            self.labgrid.cancel(self.first)
            await self.selected("2222222")
            await self.press("enter")
            await self.assert_eventually(
                lambda: self.message,
                lambda value: f"no waiting job {self.FIRST}" in value,
                "it had gone",
            )

            assert self.waiting_tokens() == [self.second], (
                f"the row in its place stays: {self.waiting_tokens()!r}"
            )

    async def test_remove_on_the_running_run_removes_nothing(self):
        self.record(run_log("build"))

        async with self.watch():
            await self.press("2")
            await self.assert_eventually(
                lambda: len(self.keys_of("#queue-rows")), lambda value: value == 3, "the queue"
            )
            await self.press("g")
            await self.assert_eventually(
                lambda: self.row_of("#queue-rows"), lambda value: value == "running", "on it"
            )
            await self.command(":remove")

            assert "only a waiting job can be removed" in self.message, f"why not: {self.message!r}"
            assert self.waiting_tokens() == [self.first, self.second], (
                f"nothing is removed: {self.waiting_tokens()!r}"
            )

    async def test_remove_with_the_line_opened_on_another_tab_removes_nothing(self):
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press("1", *":run ")
            on_queue = self.tab
            await self.press(*["backspace"] * 4, *"remove", "enter")

            assert on_queue == "queue", (
                f"the Queue shows, its cursor on a waiting row: {on_queue!r}"
            )
            assert "only a waiting job can be removed" in self.message, f"why not: {self.message!r}"
            assert self.waiting_tokens() == [self.first, self.second], (
                f"nothing is removed: {self.waiting_tokens()!r}"
            )


class TestBenchCommands(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: the timer.

    `:disable` stops the CI timer, `:enable` asks first, and any other command changes nothing.
    """

    async def test_disable_stops_the_timer_once_and_says_so(self):
        async with self.watch():
            await self.command(":disable")
            await self.assert_eventually(
                lambda: self.message, lambda value: value == "timer stopped", "what came of it"
            )

            assert self.commands() == [stop_argv("bench-run")], (
                f"the timer is stopped once: {self.commands()!r}"
            )

    async def test_a_command_that_is_none_of_them_says_so_and_changes_nothing(self):
        for text in (":disabel", ":remove 5"):
            with self.subTest(text):
                self.forget_systemctl()
                async with self.watch():
                    await self.command(text)
                    await self.assert_eventually(
                        lambda: self.message,
                        lambda value, said=f"unknown command {text}": said in value,
                        "the command is refused",
                    )

                    assert self.commands() == [], f"the timer is left alone: {self.commands()!r}"

    async def test_a_failure_to_stop_or_start_the_timer_is_shown(self):
        for verb, commands in (("stop", [":disable"]), ("start", [":enable", "y"])):
            with self.subTest(verb):
                self.forget_systemctl()
                self.systemctl.answer(verb, returncode=1, stderr=f"no {verb}\n")
                async with self.watch():
                    for each in commands:
                        await self.command(each)

                    await self.assert_eventually(
                        lambda: self.message,
                        lambda value, said=f"systemctl failed: no {verb}": said in value,
                        "why not",
                    )

    async def test_enable_asks_and_y_enables(self):
        async with self.watch():
            await self.command(":enable")
            asked, before = self.question, self.commands()
            await self.press("y", "enter")
            await self.assert_eventually(
                lambda: self.message, lambda value: value == "timer started", "what came of it"
            )

            assert QUESTION in asked, f"it asks first: {asked!r}"
            assert before == [], f"nothing changes before the answer: {before!r}"
            assert self.commands() == [start_argv("bench-run")], (
                f"the timer is started: {self.commands()!r}"
            )

    async def test_any_other_answer_changes_nothing(self):
        for keys in (["n", "enter"], ["enter"], ["escape"], ["Y", "enter"], ["y", "escape"]):
            with self.subTest(keys):
                self.forget_systemctl()
                async with self.watch():
                    await self.command(":enable")
                    asked = self.question
                    await self.press(*keys)
                    await self.pilot.pause(0.1)

                    assert QUESTION in asked, f"it asked: {asked!r}"
                    assert self.commands() == [], f"the timer is left alone: {self.commands()!r}"

    async def test_a_command_line_opened_after_the_question_was_left_is_a_plain_one(self):
        async with self.watch():
            await self.command(":enable")
            asked = self.question
            await self.press("tab")
            await self.command(":disable")
            await self.assert_eventually(
                lambda: self.message, lambda value: "timer stopped" in value, "the command runs"
            )

            assert QUESTION in asked, f"it asked: {asked!r}"
            assert self.commands() == [stop_argv("bench-run")], (
                f"only what was typed: {self.commands()!r}"
            )

    async def test_without_a_run_unit_both_say_so_and_change_nothing(self):
        remove_settings(run_unit_settings())
        for command in (":disable", ":enable"):
            with self.subTest(command):
                self.forget_systemctl()
                async with self.watch():
                    await self.command(command)
                    said, asked = self.message, self.question
                    await self.pilot.pause(0.1)

                    assert "no [run] unit" in said, f"why not: {said!r}"
                    assert asked == "", f"it asks nothing: {asked!r}"
                    assert self.systemctl.calls == [], (
                        f"systemctl is not called: {self.systemctl.calls!r}"
                    )

    async def test_a_message_shows_beside_the_question_and_y_still_answers_it(self):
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

            assert QUESTION in asked, f"the question stays: {asked!r}"
            assert self.commands() == [start_argv("bench-run")], (
                f"the timer is started: {self.commands()!r}"
            )


class TestBoards(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: one board at a time.

    One board at a time: `b` / `B` switch, and only boards whose env.yaml is in are shown.
    """

    @pytest.fixture(autouse=True)
    def _three_boards(self, _bench):
        """Boards `alpha` and `zero` are open; `beta`, between them by name, has no env.yaml."""
        self.alpha = self.add_board("alpha")
        self.add_board("beta", access=False)
        self.record(run_log(kind="test", ref="alpha-run", pr=None), records=self.alpha)
        self.record(run_log())

    @property
    def board_box(self):
        """The bottom bar's first box: its text, and whether it is outlined."""
        box = self.app.query_one("#bottom").children[0]
        return BoardBox(str(box.render()).strip(), bool(box.styles.border_left[0]))

    @property
    def history_whats(self):
        """The what cell of each History row."""
        return [cells["what"] for _, cells in self.table("#history-rows")]

    async def test_the_view_opens_on_the_first_board_by_name_named_in_an_outlined_box(self):
        async with self.watch():
            box = self.board_box
            state_after_box = self.app.query_one("#bottom").children.index(
                self.app.query_one("#state")
            )

            assert box.name == "alpha", f"the first board by name shows: {box.name!r}"
            assert box.outlined, f"its box is outlined: {box}"
            assert state_after_box == 1, (
                f"the state badge follows the board's box: {state_after_box!r}"
            )
            assert "alpha-run" in self.shown("#title"), (
                f"alpha's run shows: {self.shown('#title')!r}"
            )

    async def test_b_shows_the_next_open_board_and_capital_b_the_previous(self):
        async with self.watch():
            await self.press("b")
            board_after_b, title_after_b = self.board_box.name, self.shown("#title")
            await self.press("B")
            board_after_capital_b, title_after_capital_b = self.board_box.name, self.shown("#title")

            assert board_after_b == "zero", (
                f"b skips beta, which has no env.yaml: {board_after_b!r}"
            )
            assert "PR #31" in title_after_b, f"zero's run shows: {title_after_b!r}"
            assert board_after_capital_b == "alpha", f"B goes back: {board_after_capital_b!r}"
            assert "alpha-run" in title_after_capital_b, (
                f"alpha's run shows again: {title_after_capital_b!r}"
            )

    async def test_history_is_the_shown_boards_records(self):
        async with self.watch():
            await self.press("3")
            alpha = self.history_whats
            await self.press("b", "3")
            await self.assert_eventually(
                lambda: self.history_whats, lambda value: value == ["PR #31"], "zero's records"
            )

            assert alpha == ["alpha-run"], f"alpha's records only: {alpha}"

    async def test_run_starts_the_job_on_the_shown_board(self):
        io = self.mock_io()

        async with self.watch():
            await self.press("b")
            await self.command(":run HEAD")
            await self.assert_eventually(lambda: io.start.called, bool, "a job is started")

            assert self.started(io.start) == [("zero", "HEAD", None)], (
                f"on zero, the board shown: {self.started(io.start)!r}"
            )


class TestReads(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: reads never block.

    Reads never block the keys, and looking around writes nothing.
    """

    async def test_a_key_takes_effect_before_a_blocked_call_returns(self):
        self.record(run_log())
        for name, keys, outcome in (
            ("jobs", ["2"], []),
            ("preview", [*":run x", "escape"], RuntimeError("no")),
            ("start", [*":run x", "enter"], (NAME, "5" * 40)),
            ("runs", [], []),
        ):
            with self.subTest(name):
                await self.assert_a_key_acts_while_blocked(name, keys, Held(outcome))

    async def assert_a_key_acts_while_blocked(self, name, keys, held):
        """Press a key while a call is held, and assert it took effect before the call returned."""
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

    async def test_looking_around_and_cancelling_every_command_writes_nothing(self):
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

        assert typed == [":run main", ":remove", ":disable", ":enable"], (
            f"each was typed: {typed!r}"
        )
        assert QUESTION in asked, f"the question was asked: {asked!r}"
        assert self.snapshot() == before, (
            f"no byte and no mtime changes: {self.snapshot()!r}, expected {before!r}"
        )
        assert processes == [], f"no process is started: {processes!r}"
        assert self.commands() == [], (
            f"systemctl is only asked whether the timer is active: {self.commands()!r}"
        )
        called = {name for name in ("jobs", "preview", "start") if getattr(io, name).called}
        assert called == {"jobs", "preview"}, f"the jobs are only read; none is started: {called!r}"

    def snapshot(self):
        """Every entry of the clone and the records: kind, mtime and bytes."""
        found = {}
        for path in sorted([self.clone.root, *self.clone.root.rglob("*")]):
            info = path.lstat()
            body = path.read_bytes() if stat.S_ISREG(info.st_mode) else None
            found[str(path)] = (stat.S_IFMT(info.st_mode), info.st_mtime_ns, body)
        return found


class TestKeys(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: the key table.

    The key table, keys that arrive together acting as if typed one by one.
    """

    FIRST, SECOND, THIRD = "hand-zero-1111111", "hand-zero-2222222", "hand-zero-3333333"

    def sixty_runs(self):
        """Record sixty runs, so History is longer than its pane."""
        for i in range(60):
            self.record(run_log(), f"202611{i:02d}T030715Z")

    async def test_vim_keys_move_a_list_as_the_named_keys_do(self):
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

    async def test_g_and_capital_g_go_to_the_first_and_last_row(self):
        self.sixty_runs()
        for vim, end in (("g", 0), ("G", 59)):
            with self.subTest(vim):
                async with self.watch():
                    await self.press("3")
                    landed = await self.from_row_30(vim)

                    assert landed == end, f"{vim} goes to row {end}, not {landed}"

    async def test_keys_that_arrive_together_act_in_the_order_typed(self):
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)

        async with self.watch():
            await self.press("3")
            for key, character in (("j", "j"), ("enter", "\r")):
                self.app.post_message(events.Key(key, character))
            await self.assert_eventually(
                lambda: self.tab, lambda value: value == "run", "Enter opened a run"
            )

            assert OLDER in self.shown("#title"), f"the one j moved to: {self.shown('#title')!r}"

    async def test_keys_typed_after_a_colon_in_one_burst_are_text(self):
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

            assert self.tab == "queue", (
                f"`:run ` showed the Queue, and the `1` did not take it back: {self.tab!r}"
            )

    async def test_keys_that_arrive_in_one_burst_act_as_if_typed_one_by_one(self):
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
                lambda value: value == self.SECOND.removeprefix("hand-zero-"),
            ),
            (
                "a command after a vim key",
                self.on_the_queue,
                ["j", *":remove", "\r"],
                lambda: [waiter.user for waiter in self.labgrid.waiting(BOARD)],
                lambda value: value == [self.FIRST, self.THIRD],
            ),
        ):
            with self.subTest(label):
                async with self.watch():
                    await before()
                    for key in burst:
                        character = key if len(key) == 1 else None
                        self.app.post_message(events.Key(names.get(key, key), character))
                    await self.assert_eventually(read, holds, f"{label}: the keys acted in order")

    async def as_opened(self):
        """Leave the view as it opened, on Run."""

    async def on_the_queue(self):
        """`FIRST`, `SECOND` and `THIRD` wait in the board's line, and no other; show their rows."""
        for token in self.labgrid.tokens():
            self.labgrid.cancel(token)
        for name in (self.FIRST, self.SECOND, self.THIRD):
            self.wait_in_line(name)
        await self.press("2")
        await self.assert_eventually(
            lambda: self.tab, lambda value: value == "queue", "the Queue shows"
        )
        await self.assert_eventually(
            lambda: len(self.keys_of("#queue-rows")), lambda value: value == 3, "rows"
        )

    async def from_row_30(self, key):
        """The row a key moves History's cursor to from row 30."""
        table = self.app.query_one("#history-rows", DataTable)
        table.move_cursor(row=30)
        await self.press(key)
        return table.cursor_row

    async def test_colon_and_semicolon_open_the_command_line(self):
        for key in ":;":
            with self.subTest(key):
                async with self.watch():
                    await self.press(key)

                    assert self.typed == ":", f"the line is open on a colon: {self.typed!r}"

    async def test_question_mark_shows_the_keys_panel_and_hides_it_again(self):
        async with self.watch():
            await self.press("?")
            shown = len(self.app.screen.query(HelpPanel))
            await self.press("?")
            hidden = len(self.app.screen.query(HelpPanel))

            assert shown == 1, f"the first ? shows the keys panel: {shown} panels"
            assert hidden == 0, f"the second ? hides it: {hidden} panels"

    async def test_in_the_command_line_a_key_is_text_and_esc_gives_the_list_focus(self):
        async with self.watch():
            await self.press(*":q1j?")
            typed, tab = self.typed, self.tab
            await self.press("escape")

            assert typed == ":q1j?", f"every key is text: {typed!r}"
            assert tab == "run", f"no key acts: {tab!r}"
            assert self.typed is None, f"Esc closes the line: {self.typed!r}"
            assert self.app.focused.id == "stages", (
                f"the view's list has focus: {self.app.focused.id!r}"
            )

    async def test_colon_q_ends_the_view(self):
        async with self.watch():
            running = self.app.is_running
            await self.pilot.press(*":q", "enter")
            await self.assert_eventually(
                lambda: self.app.is_running, lambda value: not value, "it ends"
            )

            assert running, f"it was running: {running!r}"
            assert not self.app.return_code, f"and that is no failure: {self.app.return_code!r}"


class TestCost(WatchCase):
    """README "More than one board" and ADR 0006, `bench status --watch`: bounded work.

    A key's and a read's work is bounded by what is drawn, not by the record's size.
    """

    BOUND = 0.5

    async def cpu(self, act, *before):
        """The least CPU time, in seconds, of five goes at `act`, each after the keys `before`."""
        times = []
        for _ in range(5):
            if before:
                await self.press(*before)
            start = time.process_time()
            await act()
            times.append(time.process_time() - start)
        return min(times)

    async def key(self, key, *before):
        """The CPU time of a key."""
        return await self.cpu(partial(self.press, key), *before)

    def assert_within(self, costs):
        """Assert that each cost is within the bound."""
        over = {name: f"{cost * 1000:.0f} ms" for name, cost in costs.items() if cost > self.BOUND}
        assert over == {}, f"{over} over {self.BOUND * 1000:.0f} ms of {costs}"

    async def test_a_keys_cpu_is_bounded_on_a_large_record(self):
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
            assert first.output == lines, (
                f"on all of its lines: {len(first.output)} of {len(lines)}"
            )
            self.assert_within(costs)

    async def test_a_live_reads_work_is_not_that_of_every_record_and_line(self):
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

            assert before == 12_000, f"every line shows: {before}"
            assert self.log.line_count == 12_001, f"the new line shows: {self.log.line_count}"
            assert shown.call_count == 1, f"only the new line is handled: {shown.call_count!r}"
            assert 0 < cells.call_count < 500, (
                f"not a cell per record, with History hidden: {cells.call_count!r}"
            )

    async def test_a_long_tests_work_is_the_rows_drawn_and_the_lines_added(self):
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

            assert folded is False, f"the test is folded first: {folded!r}"
            assert cursor == "a", f"the cursor is on the test: {cursor!r}"
            assert opened is True, f"space opens it: {opened!r}"
            assert len(rows) == 12_000, f"with all of its lines: {len(rows)!r}"
            assert 0 < drawn.call_count <= 3 * tree.size.height, (
                f"only drawn rows are styled: {drawn.call_count}, at most {3 * tree.size.height}"
            )
            assert len(after) == 12_001, f"a new line is one row: {len(after)!r}"
            assert after[:-1] == rows, (
                f"the rows before it are the same rows: {after[:-1]!r}, expected {rows!r}"
            )
