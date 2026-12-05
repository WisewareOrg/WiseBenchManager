"""`status.Watch` under Textual's Pilot, over real records, a real labgrid coordinator and git.

`BenchIO.jobs`, `BenchIO.preview` and `bench_run.start_by_hand` are replaced, by autospecs, only
where a test needs a call blocked, failing or counted.
"""

import asyncio
import contextlib
import inspect
import json
import stat
import subprocess
import sys
import threading
import time
import types
import unittest
from collections.abc import AsyncGenerator, Awaitable, Callable, Generator, Sequence
from functools import partial
from pathlib import Path
from types import SimpleNamespace
from typing import Any
from unittest import mock

import pytest
from bench_host import MACHINE, BenchHost, Coordinator, ToyLayer, ToyWorld, until
from conftest import Systemctl
from helpers import (
    add_settings,
    repo_with_one_commit,
    run_unit_settings,
    settings_file,
    start_argv,
    stop_argv,
)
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
from textual.widgets import ContentSwitcher, DataTable, HelpPanel, Input, Log, Static, Tab, Tree

from wisebench.lab import bench_run
from wisebench.tui import bench_io, palette, status, view
from wisebench.tui.records import Records

SIZE = (120, 34)
NEVER = 3600
OFTEN = 0.02
BOARD = "zero"
NAME = "hand-zero-5585caf"
QUESTION = f"Enable {BOARD}? [y/N]"
STOPPED = "2026-11-10T03:15:00+00:00\nthe board is gone\n"
UNRESOLVED = subprocess.CalledProcessError(128, ["git", "rev-parse"])


class Held:
    """A call that does not return until it is released, or three seconds pass.

    Attributes:
        outcome: What it returns; an exception is raised.
        started: Set when the call begins.
        released: Set by the test to let the call return.
        returned: The call has returned.
    """

    outcome: object
    started: threading.Event
    released: threading.Event
    returned: bool

    def __init__(self, outcome: object = None) -> None:
        """A call that returns `outcome` once released.

        Args:
            outcome: What the call returns; an exception is raised.
        """
        self.outcome = outcome
        self.started, self.released, self.returned = threading.Event(), threading.Event(), False

    def __call__(self, *args: Any) -> object:
        """Block until released or three seconds pass, then return or raise the outcome.

        Args:
            *args: Ignored.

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
    """A bench with one board, its records and checkout, and the watch view opened over them."""

    @pytest.fixture(autouse=True)
    def _bench(
        self,
        bench_clone: SimpleNamespace,
        systemctl: Systemctl,
        monkeypatch: pytest.MonkeyPatch,
        coordinator: Coordinator,
    ) -> None:
        """Make a bench with one board and a run unit, its read periods set to never.

        Args:
            bench_clone: The fake state folder.
            systemctl: Records the timer calls.
            monkeypatch: Restores what the test changes at teardown.
            coordinator: The real coordinator the board's place is made on.
        """
        self.clone, self.systemctl, self.monkeypatch = bench_clone, systemctl, monkeypatch
        self.coordinator = coordinator
        self.records = self.add_board(BOARD)
        add_settings(run_unit_settings())
        self.periods(read=NEVER, queue=NEVER)

    def add_board(self, name: str, access: bool = True) -> Path:
        """Make board `name`: its place, its checkout, its records and, with `access`, env.yaml.

        Args:
            name: The board's name.
            access: The board has an env.yaml.

        Returns:
            The board's records folder.
        """
        self.coordinator.create_place(name, machine=MACHINE)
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
            **seconds: How often, in seconds, each of `read` and `queue` is read.
        """
        for name, each in seconds.items():
            self.monkeypatch.setattr(status.Watch, f"{name.upper()}_EVERY", each)

    def record(
        self, text: str, name: str = STAMP, target_suite: Sequence[dict[str, Any]] = (), records: Path | None = None
    ) -> None:
        """Write a run's `bench.log`, its started line naming the run `NAME`, and its report.

        Args:
            text: The run's `bench.log`.
            name: The run's folder name.
            target_suite: The target suite's report lines.
            records: The records folder; the shown board's when None.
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
        self.coordinator.hold(BOARD, user=NAME)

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
            self.coordinator.release(BOARD, user=NAME)

    def wait_in_line(self, user: str, prio: int = -1) -> str:
        """Reserve the board as `user`, a job waiting in its line; the reservation's token.

        Args:
            user: The reservation's owner.
            prio: The reservation's priority.

        Returns:
            The reservation's token.
        """
        before = {each.token for each in self.coordinator.reservations()}
        self.coordinator.client("reserve", "--prio", str(prio), f"name={BOARD}", user=user)
        (token,) = {each.token for each in self.coordinator.reservations()} - before
        return token

    def waiting_tokens(self) -> list[str]:
        """The tokens of every reservation labgrid holds.

        Returns:
            The tokens.
        """
        return [each.token for each in self.coordinator.reservations()]

    def stub_io(self, jobs: Sequence[dict[str, str]] = ()) -> types.SimpleNamespace:
        """Replace `BenchIO.jobs`, `BenchIO.preview` and `bench_run.start_by_hand` by autospecs.

        A second call in one test resets the same mocks and serves `jobs`.

        Returns:
            types.SimpleNamespace: The mocks, as `jobs`, `preview` and `start`.

        Args:
            jobs: What the stubbed `BenchIO.jobs` returns.

        Returns:
            The mocks, as `jobs`, `preview` and `start`.
        """
        if getattr(self, "stubs", None) is not None:
            for each in vars(self.stubs).values():
                each.reset_mock()
                each.side_effect = None
            self.stubs.jobs.return_value = list(jobs)
            return self.stubs
        stubs = self.stubs = types.SimpleNamespace(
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
        return stubs

    def started(self, start: mock.Mock) -> list[tuple[Any, Any, Any]]:
        """The board, ref and source of each `start_by_hand` call the view made.

        Args:
            start: The mock `start_by_hand`.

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
            await self.eventually(lambda: self.records_read == count, "the records are read")
            await self.pilot.pause()
            yield
            self.app.workers.cancel_all()

    async def eventually(self, holds: Callable[[], object], meaning: str) -> None:
        """Wait for what a worker brings about, and assert it.

        Args:
            holds: What a worker brings about.
            meaning: What failing to hold says.
        """
        async for attempt in AsyncRetrying(
            stop=stop_after_delay(10),
            wait=wait_fixed(0.02),
            retry=retry_if_exception_type(AssertionError),
            reraise=True,
        ):
            with attempt:
                await self.pilot.pause()
                assert holds(), meaning

    @property
    def records_read(self) -> int:
        """How many runs the view has read.

        Returns:
            The count.
        """
        return len(self.app.seen.runs)

    async def read(self) -> None:
        """Read the disk, as the view does on its period."""
        self.app.seen = self.app.io.look()
        await self.pilot.pause()

    async def press(self, *keys: str) -> None:
        """Press keys and let them take effect.

        Args:
            *keys: The keys, as Textual names them.
        """
        await self.pilot.press(*keys)
        await self.pilot.pause()

    async def command(self, text: str) -> None:
        """Type a command or a search, and Enter.

        Args:
            text: The command or search, with its leading `:` or `/`.
        """
        await self.press(*text, "enter")

    @staticmethod
    def displayed(widget: Widget) -> bool:
        """Whether a widget and all it is in are displayed.

        Args:
            widget: The widget.

        Returns:
            Whether it is.
        """
        return all(each.display for each in widget.ancestors_with_self if isinstance(each, Widget))

    def shown(self, selector: str) -> str:
        """The text of a displayed `Static`; blank while it is not displayed.

        Args:
            selector: The `Static`'s CSS selector.

        Returns:
            The text.
        """
        widget = self.app.query_one(selector, Static)
        return str(widget.content) if self.displayed(widget) else ""

    @property
    def message(self) -> str:
        """The message under the status bar.

        Returns:
            The message.
        """
        return self.shown("#message")

    @property
    def tab(self) -> str | None:
        """The view showing.

        Returns:
            The tab's id.
        """
        return self.app.query_one(ContentSwitcher).current

    @property
    def stage(self) -> str | None:
        """The stage the list is on.

        Returns:
            The stage's name.
        """
        return self.row_of("#stages")

    @property
    def log(self) -> Log:
        """The log of a stage without tests.

        Returns:
            The log widget.
        """
        return self.app.query_one(Log)

    @property
    def tests(self) -> list[tuple[str, bool, list[Any]]]:
        """Per test row: its name, whether it is open, and its output.

        Returns:
            The name, openness and output of each row.
        """
        rows = []
        for node in self.app.query_one(Tree).root.children:
            assert node.data is not None, "a test row carries its section"
            rows.append((node.data.name, node.is_expanded, [leaf.data for leaf in node.children]))
        return rows

    @property
    def test_row(self) -> str:
        """What the cursor is on among the tests: a test's name, or a line of output.

        Returns:
            The name or the line.
        """
        cursor = self.app.query_one(Tree).cursor_node
        assert cursor is not None, "the cursor is on a row"
        data = cursor.data
        assert data is not None, "a row carries its section or its line"
        return data if isinstance(data, str) else data.name

    def table(self, selector: str) -> list[tuple[str | None, list[str]]]:
        """A table's rows: each one's key and the text of its cells.

        Args:
            selector: The table's CSS selector.

        Returns:
            Each row's key and cell text.
        """
        table = self.app.query_one(selector, DataTable)
        return [(row.key.value, [str(cell).strip() for cell in table.get_row(row.key)]) for row in table.ordered_rows]

    def keys_of(self, selector: str) -> list[str | None]:
        """The keys of a table's rows.

        Args:
            selector: The table's CSS selector.

        Returns:
            The keys.
        """
        return [key for key, _ in self.table(selector)]

    def row_of(self, selector: str) -> str | None:
        """The key of the row a table's cursor is on.

        Args:
            selector: The table's CSS selector.

        Returns:
            The key.
        """
        return self.keys_of(selector)[self.app.query_one(selector, DataTable).cursor_row]

    @property
    def typed(self) -> str | None:
        """The text of the command line; None while it is closed.

        Returns:
            The text, or None.
        """
        line = self.app.query_one(Input)
        return line.value if self.displayed(line) else None

    @property
    def question(self) -> str:
        """What the command line asks; blank while it is closed or holds text.

        Returns:
            The question.
        """
        return self.app.query_one(Input).placeholder if self.typed == "" else ""

    def says(self, text: str) -> bool:
        """Whether the message holds `text`.

        Args:
            text: The text looked for.

        Returns:
            Whether it does.
        """
        return text in self.message

    def commands(self) -> list[list[str]]:
        """The `systemctl` calls that change the timer.

        Returns:
            The argv of each call.
        """
        return [call for call in self.systemctl.calls if "is-active" not in call]


class ToyWatchCase(WatchCase):
    """A `WatchCase` whose test also starts jobs or makes a clone from a toy layer."""

    @pytest.fixture(autouse=True)
    def _toy(self, toy_world: ToyWorld) -> None:
        """Keep the session's toy world for the test.

        Args:
            toy_world: The session's world.
        """
        self.world = toy_world

    def give_the_bench_a_clone(self) -> None:
        """Make the project clone `:run` resolves a ref in, from a toy layer."""
        scratch = self.clone.root.parent / "host"
        scratch.mkdir()
        host = BenchHost(self.clone.root, scratch, self.monkeypatch, self.world)
        host.add_clone(ToyLayer(scratch / "layer", self.world))


class TestRun(WatchCase):
    """The run view: its title, stages, output and failure box."""

    async def test_a_live_run_shows_its_title_stages_output_and_state(self) -> None:
        """A live run shows its title, every stage, the open stage's output and the bench's state."""
        self.record(run_log("build", build=output("hello")))
        self.live()

        async with self.watch():
            assert "PR #31" in self.shown("#title"), "the run's title"
            assert self.keys_of("#stages") == list(NAMES), "every stage of the run"
            assert list(self.log.lines) == ["hello"], "the open stage's output"
            assert "RUNNING" in self.shown("#state"), "the bench's state"

    async def test_a_failed_labgrid_read_keeps_what_was_read_and_says_why(self) -> None:
        """With the coordinator stopped, the read fails and says why, and the run stays shown as live."""
        self.periods(read=OFTEN)
        self.record(run_log("build"))
        self.live()

        async with self.watch():
            await self.eventually(lambda: "RUNNING" in self.shown("#state"), "the run is live")
            self.coordinator.stop()
            await self.eventually(lambda: self.message != "", "the failed read is said")

            assert "RUNNING" in self.shown("#state"), "an unread holder is not taken as none"

    async def test_the_stage_shown_follows_the_run_until_one_is_picked_and_1_goes_back(self) -> None:
        """The stage shown follows the run until the operator picks one, and `1` returns to the running stage."""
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

            assert followed == ["build", "bundle", "host_suite"], "it follows with nothing picked"
            assert picked == "bundle", "a picked stage stays"
            assert self.stage == "target_suite", "1 goes back to the stage running"

    async def test_output_appears_once_in_order_one_row_a_line(self) -> None:
        """A re-read shows each output line once, in order, blank lines included, a line separator as text."""
        self.record(run_log("build", build=output("a", "b")))
        self.live()

        async with self.watch():
            self.record(run_log("build", build=output("a", "b", "", "x\N{LINE SEPARATOR}y", "c")))
            await self.read()

            rows = [line.strip() for line in self.log.lines]
            assert rows == ["a", "b", "", "x<2028>y", "c"], "each line once, blank lines included"

    async def test_another_stage_replaces_the_lines(self) -> None:
        """Picking another stage replaces the lines with that stage's own."""
        self.record(run_log("build", precondition=output("p"), build=output("a", "b")))
        self.live()

        async with self.watch():
            await self.press("k")

            assert list(self.log.lines) == ["p"], "only the stage shown"

    async def test_the_log_follows_at_its_end_only(self) -> None:
        """The log follows its end as it grows, but holds still once scrolled up; `G` follows again."""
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

            assert at_end > 0, "the log is longer than its pane"
            assert held == 0, "scrolled up, it holds still"
            assert self.log.scroll_y == at_end + 2, "G follows the log as it grows"

    async def test_the_failure_box_shows_for_the_newest_run_of_a_disabled_bench_only(self) -> None:
        """On a disabled bench the failure box shows for the newest run and not for a past one."""
        self.record(run_log("bundle", "error"))
        self.record(run_log("bundle", "failed"), OLDER)
        (self.records / "DISABLED").write_text(STOPPED)

        async with self.watch():
            newest = self.shown("#failure")
            await self.press("[")

            assert "the board is gone" in newest, "the reason it stopped"
            assert OLDER in self.shown("#title"), "a past run shows"
            assert self.shown("#failure") == "", "a past run is not the bench's fault"

    async def test_a_disabled_marker_that_cannot_be_read_still_shows_the_bench_stopped(self) -> None:
        """A `DISABLED` that is a directory still shows the failure box, with no reason."""
        self.record(run_log("bundle", "error"))
        (self.records / "DISABLED").mkdir()

        async with self.watch():
            await self.eventually(lambda: self.shown("#failure") != "", "the failure box")

            assert "the board is gone" not in self.shown("#failure"), "no reason was read"


class TestSuite(WatchCase):
    """A suite stage's tests: their folds, cursor and output."""

    def suite(self, *body: str, results: Sequence[dict[str, Any]] = ()) -> None:
        """Record a run in its target suite.

        Args:
            *body: The suite's output.
            results: The suite's report lines.
        """
        self.record(run_log("target_suite", target_suite="".join(body)), target_suite=results)

    async def test_running_and_failed_tests_are_open_and_one_that_passes_closes(self) -> None:
        """Running and failed tests are open, and a test that passes on a re-read closes."""
        body = [queued("a", "b", "c", "d"), started_log("a", 26, "out a")]
        body += [started_log("b", 27, "out b"), started_log("c", 28, "out c")]
        self.suite(*body, results=[*reports("a"), *reports("b", "failed")])
        self.live()

        async with self.watch():
            before = {name: opened for name, opened, _ in self.tests}
            self.suite(*body, results=[*reports("a"), *reports("b", "failed"), *reports("c")])
            await self.read()
            after = {name: opened for name, opened, _ in self.tests}

            assert before == {"a": False, "b": True, "c": True, "d": False}, "running and failed"
            assert after == {"a": False, "b": True, "c": False, "d": False}, "c passed and closed"

    async def test_the_cursor_lands_on_the_first_failed_else_the_running_else_the_first(self) -> None:
        """The cursor lands on the first failed test, else the running one, else the first.

        It stays where the operator puts it once the operator has moved it.
        """
        body = queued("a", "b", "c") + started_log("a", 26, "x")
        self.suite(body)
        self.live()

        async with self.watch():
            landed = [self.test_row]
            body += started_log("b", 27, "x")
            for text, results in (
                (body, reports("a")),
                (body + started_log("c", 28), [*reports("a"), *reports("b", "failed")]),
                (body, [*reports("a"), *reports("b")]),
            ):
                self.suite(text, results=results)
                await self.read()
                landed.append(self.test_row)
            await self.press("enter", "G")
            self.suite(body, output("y"))
            await self.read()

            assert landed == ["a", "b", "b", "a"], "running, the next running, failed, the first"
            assert self.test_row == "c", "with the focus in the tests, the cursor is the operator's"

    async def test_a_suites_own_output_is_the_first_row_open_when_the_stage_errored(self) -> None:
        """A suite's own output is the first row, open when the stage errored and folded when it failed."""
        for state, opened in (("error", True), ("failed", False)):
            with self.subTest(state):
                own = output("collected 1 item")
                body = own + queued("a") + started_log("a", 26, "x")
                text = run_log("target_suite", state, target_suite=body)
                self.record(text, target_suite=reports("a"))
                (self.records / "DISABLED").write_text(STOPPED)

                async with self.watch():
                    name, is_open, _ = self.tests[0]

                    assert (name, is_open) == ("output", opened), "why the stage errored"
                    assert self.tests[1][0] == "a", "the tests follow"

    async def test_a_fold_is_the_operators_and_a_test_opens_on_all_its_output(self) -> None:
        """A fold the operator made survives a re-read, and a test opened shows all its output."""
        body = queued("a", "b") + started_log("a", 26, "passed") + started_log("b", 27, "one")
        self.suite(body, results=reports("a"))
        self.live()

        async with self.watch():
            await self.press("enter", "space", "g", "space")
            left = [opened for _, opened, _ in self.tests]
            self.suite(body, output("two"), results=reports("a"))
            await self.read()
            after_read = [opened for _, opened, _ in self.tests]
            await self.press("G", "space")

            assert left == [True, False], "the passed test opened, the running one folded"
            assert after_read == [True, False], "both stay as they were left"
            assert self.tests == [("a", True, ["passed"]), ("b", True, ["one", "two"])], "opened on all of its output"

    async def test_output_then_failure_lines_show_once_in_order_as_either_grows(self) -> None:
        """A failed test shows its output and then its failure lines, each once, as either grows."""
        self.suite(queued("a"), started_log("a", 26, "l1"))
        self.live()

        async with self.watch():
            for lines in (["l1", "l2"], ["l1", "l2", "l3", "l4"]):
                self.suite(
                    queued("a"),
                    started_log("a", 26, *lines),
                    results=reports("a", "failed", "boom"),
                )
                await self.read()

                assert self.tests[0][2] == [*lines, "t.py:3: boom"], "output, then the failure"


class TestSearch(WatchCase):
    """`/` and `n` over a log and a suite's tests."""

    def on_screen(self, row: int) -> bool:
        """Whether a row of the log is on screen.

        Args:
            row: The log row.

        Returns:
            Whether it is.
        """
        return 0 <= row - self.log.scroll_y < self.log.size.height

    async def test_search_goes_to_each_match_of_a_log(self) -> None:
        """A search scrolls to its first match in the log, and `n` to the next."""
        lines = [f"line {i}" for i in range(200)]
        lines[20] = lines[150] = "needle"
        self.record(run_log("build", build=output(*lines)))
        self.live()

        async with self.watch():
            await self.command("/needle")
            first = self.on_screen(20), self.on_screen(150)
            await self.press("n")
            second = self.on_screen(20), self.on_screen(150)

            assert (first, second) == ((True, False), (False, True)), "a match, then the next"

    async def test_search_matches_what_is_drawn_and_says_when_nothing_does(self) -> None:
        """A search matches the text as drawn, and says when nothing matches."""
        self.record(run_log("build", build=output("2026-11-10 03:10:00 - INFO     - NOTE: first")))
        self.live()

        async with self.watch():
            await self.command("/NOTE")
            found = self.message
            await self.command("/2026")

            assert found == "", "the drawn part matches"
            assert self.message == "no match for 2026", "kas's stamp is not drawn"

    async def test_search_opens_the_test_a_match_is_in_and_goes_to_its_line(self) -> None:
        """A search opens the test a match is in and moves the cursor to the matching line."""
        body = queued("a", "b") + started_log("a", 26, "boot one", "x", "boot two")
        self.record(
            run_log("target_suite", target_suite=body + started_log("b", 27, "boot three")),
            target_suite=reports("a"),
        )
        self.live()

        async with self.watch():
            folded = self.tests[0][1]
            await self.command("/boot")
            found, opened = [self.test_row], self.tests[0][1]
            for _ in range(2):
                await self.press("n")
                found.append(self.test_row)

            assert (folded, opened) == (False, True), "the match's test opens"
            assert found == ["boot one", "boot two", "boot three"], "each in turn"


class TestHistory(WatchCase):
    """The History tab over three runs."""

    @property
    def run_shown(self) -> tuple[str, list[str]]:
        """The record the title names, and whether its tab names one.

        Returns:
            The record named in the title, and the words of the tab's label after its number.
        """
        named = [name for name in (STAMP, OLDER, OLDEST) if name in self.shown("#title")]
        return named[0], str(self.app.query_one("#tab-run", Tab).label).split()[2:]

    def three_runs(self) -> None:
        """Record three runs, the newest live."""
        self.record(run_log("build"))
        self.record(run_log(), OLDER)
        self.record(run_log(), OLDEST)
        self.live()

    async def test_a_run_that_ends_while_history_is_hidden_has_its_result_there(self) -> None:
        """A run that ends while History is hidden shows its result when History is opened."""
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

            assert live == "running", "it was running"
            assert self.result_shown == "passed", "it ended"

    @property
    def result_shown(self) -> str:
        """The result History shows for the newest run.

        Returns:
            The result.
        """
        return self.table("#history-rows")[0][1][3]

    async def test_enter_shows_the_run_under_the_cursor_and_the_newest_is_unnamed(self) -> None:
        """Enter shows the run under the cursor, named on its tab; the newest run's tab is unnamed."""
        self.three_runs()

        async with self.watch():
            await self.press("3", "j", "enter")
            past = self.tab, *self.run_shown
            await self.press("3", "g", "enter")

            assert past == ("run", OLDER, [OLDER]), "the run under the cursor, named on its tab"
            assert (self.tab, *self.run_shown) == ("run", STAMP, []), "the newest is unnamed"


class TestQueue(ToyWatchCase):
    """The Queue tab: the jobs waiting for the board and for the builder."""

    async def test_the_queue_lists_the_jobs_waiting_in_the_boards_line(self) -> None:
        """The Queue lists the jobs waiting in the board's line, by priority and not by age."""
        self.coordinator.hold(BOARD)
        self.wait_in_line("ci-zero-2222222", prio=-2)
        self.wait_in_line("hand-zero-1111111", prio=-1)
        self.wait_in_line("alice", prio=0)

        async with self.watch():
            await self.press("2")
            await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 3, "the queue")

            rows = [cells for _, cells in self.table("#queue-rows")]
            assert [row[1:4] for row in rows] == [
                ["by hand", "", ""],
                ["by hand", "", "1111111"],
                ["merge queue", "", "2222222"],
            ], f"source, a blank what and the sha7 of each job, by priority, not age: {rows}"

    async def test_a_job_waiting_for_the_builder_is_listed_and_removed(self) -> None:
        """A job waiting for the builder is listed under its board and `:remove` cancels it."""
        scratch = self.clone.root.parent / "host"
        scratch.mkdir()
        host = BenchHost(self.clone.root, scratch, self.monkeypatch, self.world)
        self.addCleanup(host.kill_jobs)
        self.coordinator.create_place("build")
        self.coordinator.hold("build")
        bench_run.launch(self.clone.root, BOARD, MACHINE, "1" * 40, "1" * 40, "test")
        records = until(lambda: list(self.records.glob("*/bench.log")), bool, 30)
        assert records, "the job opened its record, so the view opens on a settled disk"
        self.coordinator.client("reserve", "--prio", "-1", "name=build", user="hand-alpha-2222222")
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.eventually(lambda: self.shas_shown() == ["1111111"], "zero's job only")
            await self.command(":remove")
            await self.eventually(partial(self.says, "removed waiting job hand-zero-1111111"), "it is cancelled")
            alive = host.jobs_after_waiting(seconds=30)

            assert alive == [], f"the cancelled job ends: {alive}"
            users = [each.user for each in self.coordinator.reservations()]
            assert users == ["hand-alpha-2222222"], f"only another board's job waits: {users}"

    async def test_the_queue_is_read_on_entering_and_each_period_while_it_shows(self) -> None:
        """The queue is read on entering and each period while it shows, and not otherwise."""
        io = self.stub_io()

        async with self.watch():
            unread = io.jobs.call_count
            await self.press("2")
            await self.eventually(lambda: io.jobs.call_count == 1, "read on entering")
            self.periods(queue=OFTEN)
            await self.press("1", "2")
            await self.eventually(lambda: io.jobs.call_count > 4, "read each period")
            await self.press("1")
            left = io.jobs.call_count
            await asyncio.sleep(20 * OFTEN)

            assert unread == 0, "not read before it shows"
            assert io.jobs.call_count == left, "not read while it does not show"

    async def test_a_failed_read_says_why_keeps_the_rows_and_the_next_recovers(self) -> None:
        """A failed read says why and keeps the rows there were; the next read replaces them."""
        io = self.stub_io([job(token="T3", sha="3333333")])
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.eventually(lambda: self.shas_shown() == ["3333333"], "a read")
            io.jobs.side_effect = RuntimeError("labgrid is down")
            await self.eventually(lambda: self.message == "labgrid is down", "why it failed")
            kept = self.shas_shown()
            io.jobs.side_effect = [[job(token="T4", sha="4444444")]] * 1000
            await self.eventually(lambda: self.shas_shown() == ["4444444"], "the next")

            assert kept == ["3333333"], "the rows there were"

    def shows(self, count: int) -> bool:
        """Whether the Queue has `count` rows.

        Args:
            count: The row count looked for.

        Returns:
            Whether it does.
        """
        return len(self.shas_shown()) == count

    def shas_shown(self) -> list[str]:
        """The sha cell of each Queue row.

        Returns:
            The sha cells.
        """
        return [cells[3] for _, cells in self.table("#queue-rows")]

    def sha_at_cursor(self) -> str:
        """The sha cell of the Queue row the cursor is on.

        Returns:
            The sha cell.
        """
        return dict(self.table("#queue-rows"))[self.row_of("#queue-rows")][3]

    async def test_the_cursor_stays_on_its_job_and_is_on_the_first_row_when_it_goes(self) -> None:
        """The cursor stays on its job as the queue changes, and moves to the first row when the job goes."""

        def waiting(*shas: str) -> list[dict[str, str]]:
            """The jobs waiting with the given sha7s.

            Args:
                *shas: The sha7 of each job.

            Returns:
                The jobs.
            """
            return [job(token=f"T{sha}", name=f"hand-zero-{sha}", sha=sha) for sha in shas]

        io = self.stub_io(waiting("3333333", "4444444", "9999999"))
        self.periods(queue=OFTEN)

        async with self.watch():
            await self.press("2")
            await self.eventually(lambda: len(self.shas_shown()) == 3, "a read")
            await self.press("j")
            at = [self.sha_at_cursor()]
            for jobs in (
                waiting("4444444", "9999999"),
                waiting("2222222", "3333333", "4444444"),
                waiting("2222222", "3333333"),
            ):
                io.jobs.return_value = jobs
                await self.eventually(partial(self.shows, len(jobs)), "a read")
                await self.pilot.pause()
                at.append(self.sha_at_cursor())

            assert at == ["4444444", "4444444", "4444444", "2222222"], "its job, else the first"


class TestRunCommand(ToyWatchCase):
    """The `:run` command and its preview."""

    async def test_run_starts_a_job_on_the_shown_board_from_here_or_a_directory(self) -> None:
        """`:run` starts a job on the shown board, resolving the ref here or in a `-C` directory."""
        io = self.stub_io()

        async with self.watch():
            for typed in ("HEAD", "-C src HEAD"):
                await self.command(f":run {typed}")
                said = f"started {NAME} 5555555"
                await self.eventually(partial(self.says, said), "the job's name and commit")

            assert self.started(io.start) == [(BOARD, "HEAD", None), (BOARD, "HEAD", "src")], (
                "a job each on the shown board, the ref resolved here or in the directory"
            )

    async def test_a_job_that_cannot_be_started_is_said(self) -> None:
        """A job that fails to start says why."""
        io = self.stub_io()
        io.start.side_effect = RuntimeError("labgrid is down")

        async with self.watch():
            await self.command(":run HEAD")
            await self.eventually(lambda: "labgrid is down" in self.message, "why it failed")

    async def test_a_ref_that_does_not_resolve_starts_nothing_and_says_so(self) -> None:
        """A ref that resolves to no commit starts nothing, and the message says so."""
        self.give_the_bench_a_clone()
        async with self.watch():
            await self.command(":run nosuch")
            await self.eventually(lambda: self.message == "nosuch does not resolve to a commit", "why not")

            assert self.waiting_tokens() == [], "nothing waits in labgrid"

    async def test_a_shown_board_whose_env_yaml_goes_stays_shown_and_run_refuses(self) -> None:
        """A board whose env.yaml goes stays shown, and `:run` refuses on it."""
        async with self.watch():
            (self.records.parent / "env.yaml").unlink()
            await self.command(":run HEAD")
            await self.eventually(partial(self.says, f"{BOARD} has no env.yaml"), "why nothing starts")
            box = str(self.app.query_one("#bottom").children[0].render()).strip()

            assert box == BOARD, f"the board stays shown until b or B: {box}"
            assert self.waiting_tokens() == [], "nothing waits in labgrid"

    async def test_typing_run_shows_the_queue_and_what_the_ref_would_queue(self) -> None:
        """Typing `:run` and a ref shows the Queue and what the ref would queue."""
        async with self.watch():
            await self.press(*":run")
            before = self.tab
            await self.press(*" HEAD")
            await self.eventually(lambda: '"first", clean tree' in self.shown("#preview"), "the commit's subject")

            assert (before, self.tab) == ("run", "queue"), "the Queue shows once a ref is typed"

    async def test_the_preview_is_of_the_newest_ref_and_goes_with_the_command_line(self) -> None:
        """The preview is of the newest ref typed, whatever order the answers come in, and goes when the line closes."""
        io = self.stub_io()
        slow, last = Held(UNRESOLVED), Held(UNRESOLVED)
        answers = {"a": slow, "ab": lambda: {"sha": "5" * 40, "subject": "of ab", "clean": True}}
        answers["abc"] = last
        io.preview.side_effect = lambda bench, ref, source=None: answers[ref]()

        async with self.watch():
            await self.press(*":run a")
            await self.eventually(slow.started.is_set, "the first preview began")
            await self.press("b")
            await self.eventually(lambda: "of ab" in self.shown("#preview"), "the newest ref's")
            slow.released.set()
            await self.eventually(lambda: slow.returned, "the older one answered last")
            await self.pilot.pause(0.1)
            newest = self.shown("#preview")
            await self.press("c")
            await self.eventually(last.started.is_set, "another began")
            await self.press("escape")
            last.released.set()
            await self.eventually(lambda: last.returned, "and answered after Esc")
            await self.pilot.pause(0.1)

            assert "of ab" in newest, "an older ref's answer is not shown"
            assert self.shown("#preview") == "", "no preview without the command line"


class TestRemoveCommand(WatchCase):
    """The `:remove` command, over two jobs waiting for the board.

    Attributes:
        FIRST: The name of the job first in the board's line.
        SECOND: The name of the job second in the board's line.
    """

    FIRST, SECOND = "hand-zero-1111111", "hand-zero-2222222"

    def setUp(self) -> None:
        """Two jobs wait for the board, held under the runs' name."""
        self.coordinator.hold(BOARD, user=NAME)
        self.first = self.wait_in_line(self.FIRST)
        self.second = self.wait_in_line(self.SECOND)
        self.periods(queue=OFTEN)

    async def selected(self, sha: str) -> None:
        """Wait for the cursor to be on the Queue row of `sha`.

        Args:
            sha: The sha7 of the row.
        """
        await self.eventually(
            lambda: dict(self.table("#queue-rows"))[self.row_of("#queue-rows")][3] == sha,
            f"the cursor is on {sha}",
        )

    async def test_remove_cancels_the_selected_jobs_reservation(self) -> None:
        """`:remove` cancels the reservation of the job the cursor is on, and only that one."""
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press("j")
            await self.command(":remove")
            await self.eventually(partial(self.says, f"removed waiting job {self.SECOND}"), "what went")

            assert self.waiting_tokens() == [self.first], "only the selected job's reservation"

    async def test_remove_means_the_row_selected_when_the_line_opened(self) -> None:
        """`:remove` means the row selected when the line opened, even if that job has gone since."""
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press(*":remove")
            self.coordinator.cancel(self.first)
            await self.selected("2222222")
            await self.press("enter")
            await self.eventually(lambda: f"no waiting job {self.FIRST}" in self.message, "it had gone")

            assert self.waiting_tokens() == [self.second], "the row in its place stays"

    async def test_remove_on_the_running_run_removes_nothing(self) -> None:
        """`:remove` on the running run removes nothing and says only a waiting job can be."""
        self.record(run_log("build"))

        async with self.watch():
            await self.press("2")
            await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 3, "the queue")
            await self.press("g")
            await self.eventually(lambda: self.row_of("#queue-rows") == "running", "on it")
            await self.command(":remove")

            assert "only a waiting job can be removed" in self.message, "why not"
            assert self.waiting_tokens() == [self.first, self.second], "nothing is removed"

    async def test_remove_with_the_line_opened_on_another_tab_removes_nothing(self) -> None:
        """`:remove` typed on another tab removes nothing."""
        async with self.watch():
            await self.press("2")
            await self.selected("1111111")
            await self.press("1", *":run ")
            on_queue = self.tab
            await self.press(*["backspace"] * 4, *"remove", "enter")

            assert on_queue == "queue", "the Queue shows, its cursor on a waiting row"
            assert "only a waiting job can be removed" in self.message, "why not"
            assert self.waiting_tokens() == [self.first, self.second], "nothing is removed"


class TestBenchCommands(WatchCase):
    """The `:disable` and `:enable` commands, over a disabled bench."""

    def setUp(self) -> None:
        """A disabled bench."""
        self.disabled = self.records / "DISABLED"
        self.disabled.write_text(STOPPED)

    async def test_disable_stops_the_timer_once_and_says_so(self) -> None:
        """`:disable` stops the timer once and says so."""
        async with self.watch():
            await self.command(":disable")
            await self.eventually(lambda: self.message == "bench disabled", "what came of it")

            assert self.commands() == [stop_argv("bench-run")], "the timer is stopped once"

    async def test_a_command_that_is_none_of_them_says_so_and_changes_nothing(self) -> None:
        """A command that is none of them says so and changes neither the timer nor `DISABLED`."""
        async with self.watch():
            for text in (":disabel", ":remove 5"):
                with self.subTest(text):
                    await self.command(text)

                    await self.eventually(partial(self.says, f"unknown command {text}"), "the command is refused")
                    assert self.commands() == [], "the timer is left alone"
                    assert self.disabled.exists(), "DISABLED is left in place"

    async def test_a_failure_to_stop_or_start_the_timer_is_shown(self) -> None:
        """A failure of `systemctl` to stop or start the timer is shown."""
        async with self.watch():
            for verb, commands in (("stop", [":disable"]), ("start", [":enable", "y"])):
                with self.subTest(verb):
                    self.systemctl.answer(verb, returncode=1, stderr=f"no {verb}\n")
                    for each in commands:
                        await self.command(each)

                    await self.eventually(partial(self.says, f"systemctl failed: no {verb}"), "why not")

    async def test_enable_asks_and_y_enables(self) -> None:
        """`:enable` asks first, and `y` then Enter starts the timer and removes `DISABLED`."""
        async with self.watch():
            await self.command(":enable")
            asked, before = self.question, (self.disabled.exists(), self.commands())
            await self.press("y", "enter")
            await self.eventually(lambda: self.message == f"{BOARD} enabled", "what came of it")

            assert QUESTION in asked, "it asks first"
            assert before == (True, []), "nothing changes before the answer"
            assert self.commands() == [start_argv("bench-run")], "the timer is started"
            assert not self.disabled.exists(), "DISABLED is removed"

    async def test_any_other_answer_changes_nothing(self) -> None:
        """Any answer but `y` then Enter changes nothing."""
        async with self.watch():
            for keys in (["n", "enter"], ["enter"], ["escape"], ["Y", "enter"], ["y", "escape"]):
                with self.subTest(keys):
                    await self.command(":enable")
                    asked = self.question
                    await self.press(*keys)
                    await self.pilot.pause(0.1)

                    assert QUESTION in asked, "it asked"
                    assert self.commands() == [], "the timer is left alone"
                    assert self.disabled.exists(), "DISABLED stays"

    async def test_a_command_line_opened_after_the_question_was_left_is_a_plain_one(self) -> None:
        """A command line opened after the question was left is a plain one."""
        async with self.watch():
            await self.command(":enable")
            asked = self.question
            await self.press("tab")
            await self.command(":disable")
            await self.eventually(partial(self.says, "bench disabled"), "the command runs")

            assert QUESTION in asked, "it asked"
            assert self.commands() == [stop_argv("bench-run")], "only what was typed"

    async def test_without_a_run_unit_both_say_so_and_change_nothing(self) -> None:
        """With no `[run]` unit in the settings, `:disable` and `:enable` say so and change nothing."""
        settings_file().write_text(settings_file().read_text().replace(run_unit_settings(), ""))
        async with self.watch():
            for command in (":disable", ":enable"):
                with self.subTest(command):
                    await self.command(command)

                    assert "no [run] unit" in self.message, "why not"
                    assert self.question == "", "it asks nothing"
            await self.pilot.pause(0.1)

            assert self.systemctl.calls == [], "systemctl is not called"
            assert self.disabled.exists(), "DISABLED stays"

    async def test_a_message_shows_beside_the_question_and_y_still_answers_it(self) -> None:
        """A message shows beside the question, and `y` still answers it."""
        io = self.stub_io()
        held = io.jobs.side_effect = Held(RuntimeError("remote is down"))

        async with self.watch():
            await self.press("2")
            await self.eventually(held.started.is_set, "a read began")
            await self.command(":enable")
            held.released.set()
            await self.eventually(partial(self.says, "remote is down"), "the read failed")
            asked, io.jobs.side_effect = self.question, None
            await self.command("y")
            await self.eventually(partial(self.says, f"{BOARD} enabled"), "the answer is taken")

            assert QUESTION in asked, "the question stays"
            assert self.commands() == [start_argv("bench-run")], "the timer is started"


class TestBoards(WatchCase):
    """One board at a time: `b` / `B` switch, and only boards whose env.yaml is in are shown."""

    def setUp(self) -> None:
        """Boards `alpha` and `zero` are open; `beta`, between them by name, has no env.yaml."""
        self.alpha = self.add_board("alpha")
        self.add_board("beta", access=False)
        self.record(run_log(kind="test", ref="alpha-run", pr=None), records=self.alpha)
        self.record(run_log())

    @property
    def board_box(self) -> tuple[str, bool]:
        """The bottom bar's first box: its text, and whether it is outlined.

        Returns:
            The text and the outline.
        """
        box = self.app.query_one("#bottom").children[0]
        return str(box.render()).strip(), bool(box.styles.border_left[0])

    @property
    def history_whats(self) -> list[str]:
        """The what cell of each History row.

        Returns:
            The cells.
        """
        return [cells[1] for _, cells in self.table("#history-rows")]

    async def test_the_view_opens_on_the_first_board_by_name_named_in_an_outlined_box(self) -> None:
        """The view opens on the first board by name, named in an outlined box."""
        async with self.watch():
            box = self.board_box
            state_after_box = self.app.query_one("#bottom").children.index(self.app.query_one("#state"))

            assert box == ("alpha", True), f"the shown board's name, outlined: {box}"
            assert state_after_box == 1, "the state badge follows the board's box"
            assert "alpha-run" in self.shown("#title"), "alpha's run shows"

    async def test_b_shows_the_next_open_board_and_capital_b_the_previous(self) -> None:
        """`b` shows the next board with an env.yaml and `B` the previous."""
        async with self.watch():
            await self.press("b")
            after_b = self.board_box[0], "PR #31" in self.shown("#title")
            await self.press("B")
            after_capital_b = self.board_box[0], "alpha-run" in self.shown("#title")

            assert after_b == ("zero", True), f"b skips beta, which has no env.yaml: {after_b}"
            assert after_capital_b == ("alpha", True), f"B goes back: {after_capital_b}"

    async def test_history_is_the_shown_boards_records(self) -> None:
        """History lists the shown board's records."""
        async with self.watch():
            await self.press("3")
            alpha = self.history_whats
            await self.press("b", "3")
            await self.eventually(lambda: self.history_whats == ["PR #31"], "zero's records")

            assert alpha == ["alpha-run"], f"alpha's records only: {alpha}"

    async def test_enable_asks_for_the_shown_board_and_clears_only_its_disabled(self) -> None:
        """`:enable` asks for the shown board and clears only its `DISABLED`."""
        for records in (self.alpha, self.records):
            (records / "DISABLED").write_text(STOPPED)

        async with self.watch():
            await self.command(":enable")
            asked = self.question
            await self.press("y", "enter")
            await self.eventually(lambda: self.message == "alpha enabled", "what came of it")

            assert "Enable alpha? [y/N]" in asked, f"it names the shown board: {asked!r}"
            assert not (self.alpha / "DISABLED").exists(), "alpha's DISABLED is removed"
            assert (self.records / "DISABLED").exists(), "zero's DISABLED stays"

    async def test_run_starts_the_job_on_the_shown_board(self) -> None:
        """`:run` starts the job on the shown board."""
        io = self.stub_io()

        async with self.watch():
            await self.press("b")
            await self.command(":run HEAD")
            await self.eventually(lambda: io.start.called, "a job is started")

            assert self.started(io.start) == [("zero", "HEAD", None)], "on zero, the board shown"


class TestReads(WatchCase):
    """What a read does and does not do to the keys and the disk."""

    async def test_a_key_takes_effect_before_a_blocked_call_returns(self) -> None:
        """A key takes effect while a read, a preview, a start or a record read is blocked."""
        self.record(run_log())
        for name, keys, outcome in (
            ("jobs", ["2"], []),
            ("preview", [*":run x", "escape"], RuntimeError("no")),
            ("start", [*":run x", "enter"], (NAME, "5" * 40)),
            ("runs", [], []),
        ):
            with self.subTest(name):
                await self.key_while_blocked(name, keys, Held(outcome))

    async def key_while_blocked(self, name: str, keys: list[str], held: Held) -> None:
        """Press a key while a call is held, and assert it took effect before the call returned.

        Args:
            name: The call held: `jobs`, `preview`, `start` or `runs`.
            keys: The keys that begin the call.
            held: The held call.
        """
        io = self.stub_io()
        self.periods(read=OFTEN if name == "runs" else NEVER)
        async with self.watch():
            if name == "runs":
                self.monkeypatch.setattr(Records, "runs", held)
            else:
                getattr(io, name).side_effect = held
            await self.press(*keys)
            await self.eventually(held.started.is_set, "the call began")
            await self.press("3")
            tab, returned = self.tab, held.returned
            held.released.set()

            assert tab == "history", "the key took effect"
            assert not returned, "before the call returned"

    async def test_looking_around_and_cancelling_every_command_writes_nothing(self) -> None:
        """Looking around and cancelling every command writes nothing and starts no process."""
        io = self.stub_io([job()])
        self.record(
            run_log("target_suite", target_suite=queued("a") + started_log("a", 26, "boot")),
            target_suite=reports("a"),
        )
        self.record(run_log(), OLDER)
        (self.records / "DISABLED").write_text(STOPPED)
        processes = []
        self.monkeypatch.setattr(subprocess, "Popen", lambda argv, **kw: processes.append(argv))
        before = self.snapshot()

        async with self.watch():
            await self.press("[", "]", "enter", "space", "space", *"/boot", "enter", "n")
            await self.press("3", "j", "enter", "1", "?", "?", "2")
            await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 1, "the queue")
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

        assert typed == [":run main", ":remove", ":disable", ":enable"], "each was typed"
        assert QUESTION in asked, "the question was asked"
        assert self.snapshot() == before, "no byte and no mtime changes"
        assert processes == [], "no process is started"
        assert self.commands() == [], "systemctl is only asked whether the timer is active"
        called = {name for name in ("jobs", "preview", "start") if getattr(io, name).called}
        assert called == {"jobs", "preview"}, "the jobs are only read; none is started"

    def snapshot(self) -> dict[str, tuple[int, int, bytes | None]]:
        """Every entry of the clone and the records: kind, mtime and bytes.

        Returns:
            Per path, its kind, mtime and bytes.
        """
        found = {}
        for path in sorted([self.clone.root, *self.clone.root.rglob("*")]):
            info = path.lstat()
            body = path.read_bytes() if stat.S_ISREG(info.st_mode) else None
            found[str(path)] = (stat.S_IFMT(info.st_mode), info.st_mtime_ns, body)
        return found


class TestKeys(ToyWatchCase):
    """The keys: vim keys, bursts, the command line and help."""

    async def test_vim_keys_move_a_list_as_the_named_keys_do(self) -> None:
        """Each vim key moves a list as the named key does."""
        for i in range(60):
            self.record(run_log(), f"202611{i:02d}T030715Z")

        async with self.watch():
            await self.press("3")
            for vim, key, end in (
                ("j", "down", None),
                ("k", "up", None),
                ("g", "home", 0),
                ("G", "end", 59),
                ("ctrl+d", "pagedown", None),
                ("ctrl+u", "pageup", None),
            ):
                with self.subTest(vim):
                    by_vim, by_key = await self.from_row_30(vim), await self.from_row_30(key)

                    assert by_vim == by_key != 30, f"{vim} moves as {key} does"
                    assert end in (None, by_key), "to the first or last row"

    async def test_keys_that_arrive_together_act_in_the_order_typed(self) -> None:
        """Keys that arrive together act in the order typed."""
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)

        async with self.watch():
            await self.press("3")
            for key, character in (("j", "j"), ("enter", "\r")):
                self.app.post_message(events.Key(key, character))
            await self.eventually(lambda: self.tab == "run", "Enter opened a run")

            assert OLDER in self.shown("#title"), "the one j moved to"

    async def test_keys_typed_after_a_colon_in_one_burst_are_text(self) -> None:
        """Keys that arrive in one burst after a colon are text of the command line."""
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
            await self.eventually(lambda: self.typed == ":run 1n", "the whole burst is text")

            assert self.tab == "queue", "`:run ` showed the Queue, and the `1` did not take it back"

    async def test_keys_that_arrive_in_one_burst_act_as_if_typed_one_by_one(self) -> None:
        """Keys that arrive in one burst act as if typed one by one, each case checked by what it brings about."""
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)
        self.give_the_bench_a_clone()
        self.coordinator.hold(BOARD)
        first, _, third = (self.wait_in_line(f"hand-zero-{n}{n}{n}{n}{n}{n}{n}") for n in (1, 2, 3))
        self.periods(queue=OFTEN)
        names = {":": "colon", "/": "slash", " ": "space", "\r": "enter", "\b": "backspace"}
        for label, before, burst, outcome in (
            (
                "a key after a vim key",
                "",
                ["3", "down", "\r"],
                lambda: OLDER in self.shown("#title"),
            ),
            (
                "an edit before Enter",
                "",
                [*":run ab", "\b", "c", "\r"],
                lambda: self.says("ac does not resolve"),
            ),
            (
                "a search, then n",
                "",
                [*"/ab", "\r", "n"],
                lambda: self.says("no match for ab") and self.typed is None,
            ),
            (
                "a vim key after Esc",
                "2",
                [*":x", "escape", "j"],
                lambda: dict(self.table("#queue-rows"))[self.row_of("#queue-rows")][3] == "2222222",
            ),
            (
                "a command after a vim key",
                "2",
                ["j", *":remove", "\r"],
                lambda: self.waiting_tokens() == [first, third],
            ),
        ):
            with self.subTest(label):
                async with self.watch():
                    if before:
                        await self.press(before)
                        await self.eventually(lambda: self.tab == "queue", "the Queue shows")
                        await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 3, "rows")
                    for key in burst:
                        character = key if len(key) == 1 else None
                        self.app.post_message(events.Key(names.get(key, key), character))
                    await self.eventually(outcome, f"{label}: the keys acted in order")

    async def from_row_30(self, key: str) -> int:
        """The row a key moves History's cursor to from row 30.

        Args:
            key: The key.

        Returns:
            The row.
        """
        table = self.app.query_one("#history-rows", DataTable)
        table.move_cursor(row=30)
        await self.press(key)
        return table.cursor_row

    async def test_colon_semicolon_and_question_mark_open_what_they_name(self) -> None:
        """`:` and `;` open the command line on a colon, and `?` shows and hides the keys panel."""
        async with self.watch():
            for key in ":;":
                with self.subTest(key):
                    await self.press(key)

                    assert self.typed == ":", "the line is open on a colon"
                    await self.press("escape")
            await self.press("?")
            panels = [len(self.app.screen.query(HelpPanel))]
            await self.press("?")
            panels.append(len(self.app.screen.query(HelpPanel)))

            assert panels == [1, 0], "the keys panel, shown then hidden"

    async def test_in_the_command_line_a_key_is_text_and_esc_gives_the_list_focus(self) -> None:
        """In the command line a key is text, and Esc closes it and gives the list the focus."""
        async with self.watch():
            await self.press(*":q1j?")
            typed, tab = self.typed, self.tab
            await self.press("escape")

            assert (typed, tab) == (":q1j?", "run"), "no key acts"
            assert self.typed is None, "Esc closes the line"
            focused = self.app.focused
            assert focused is not None, "something has the focus"
            assert focused.id == "stages", "the view's list has focus"

    async def test_colon_q_ends_the_view(self) -> None:
        """`:q` ends the view without a failure."""
        async with self.watch():
            running = self.app.is_running
            await self.pilot.press(*":q", "enter")
            await self.eventually(lambda: not self.app.is_running, "it ends")

            assert running, "it was running"
            assert not self.app.return_code, "and that is no failure"


class TestCost(WatchCase):
    """The work a key and a live read cost on a large record.

    Attributes:
        BOUND: The most CPU time, in seconds, one action may cost.
    """

    BOUND = 0.5

    async def cpu(self, act: Callable[[], Awaitable[object]], *before: str) -> float:
        """The least CPU time, in seconds, of five goes at `act`, each after the keys `before`.

        Args:
            act: What is timed.
            *before: The keys pressed before each go.

        Returns:
            The CPU time.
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
            key: The key.
            *before: The keys pressed before each go.

        Returns:
            The CPU time.
        """
        return await self.cpu(partial(self.press, key), *before)

    def assert_within(self, costs: dict[str, float]) -> None:
        """Assert that each cost is within the bound.

        Args:
            costs: Each action's CPU time, in seconds.
        """
        over = {name: f"{cost * 1000:.0f} ms" for name, cost in costs.items() if cost > self.BOUND}
        assert over == {}, f"{over} over {self.BOUND * 1000:.0f} ms of {costs}"

    async def test_a_keys_cpu_is_bounded_on_a_large_record(self) -> None:
        """A key costs under the bound in CPU on a record of 600 runs, 200 tests and 12,000 build lines."""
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
            opened = self.tests[0][1:]
            costs["unfold"] = await self.key("space", "space")

            assert rows == 601, "every record is in History"
            assert opened == (True, lines), "the first test opened"
            self.assert_within(costs)

    async def test_a_live_reads_work_is_not_that_of_every_record_and_line(self) -> None:
        """A live read styles only the new line and not a cell per record."""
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

            assert (before, self.log.line_count) == (12_000, 12_001), "the new line shows"
            assert shown.call_count == 1, "only the new line is handled"
            assert 0 < cells.call_count < 500, "not a cell per record, with History hidden"

    async def test_a_long_tests_work_is_the_rows_drawn_and_the_lines_added(self) -> None:
        """A long test's work is the rows drawn when it opens and one row per line added."""
        lines = [f"line {i}" for i in range(12_000)]
        body = queued("a") + started_log("a", 26, *lines)
        self.record(run_log("target_suite", target_suite=body))
        self.live()

        async with self.watch():
            tree = self.app.query_one(Tree)
            await self.press("enter", "space")
            folded, cursor = self.tests[0][1], self.test_row
            with mock.patch.object(
                type(tree), "render_label", autospec=True, side_effect=type(tree).render_label
            ) as drawn:
                await self.press("space")
            opened, rows = self.tests[0][1], [leaf.id for leaf in tree.root.children[0].children]
            self.record(run_log("target_suite", target_suite=body + output("new")))
            await self.read()
            after = [leaf.id for leaf in tree.root.children[0].children]

            assert (folded, cursor, opened) == (False, "a", True), "the test was opened"
            assert len(rows) == 12_000, "with all of its lines"
            assert 0 < drawn.call_count <= 3 * tree.size.height, "only rows drawn are styled"
            assert len(after) == 12_001, "a new line is one row"
            assert after[:-1] == rows, "the rows before it are the same rows"


@pytest.mark.parametrize(("stdin", "stdout", "started"), [(False, True, 0), (True, False, 0), (True, True, 1)])
def test_without_a_terminal_it_says_so_returns_2_and_does_not_start(
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    bench_clone: SimpleNamespace,
    stdin: bool,
    stdout: bool,
    started: int,
) -> None:
    """`status.watch` starts the app only on a terminal, else exits 2 with an error line.

    Args:
        monkeypatch: Replaces `Watch`, stdin and stdout; restores them at teardown.
        capsys: Captures the error line.
        bench_clone: The fake state folder.
        stdin: Stdin is a terminal.
        stdout: Stdout is a terminal.
        started: How many times the app starts.
    """
    board = bench_clone.root / "boards" / BOARD
    board.mkdir(parents=True)
    (board / "env.yaml").write_text("targets: {}\n")
    app = mock.create_autospec(status.Watch)
    app.return_value.return_code = None
    monkeypatch.setattr(status, "Watch", app)
    monkeypatch.setattr(sys, "stdin", mock.Mock(isatty=lambda: stdin))
    monkeypatch.setattr(sys, "stdout", mock.Mock(isatty=lambda: stdout))

    code = status.watch(bench_clone.root)

    said = "" if started else "BENCH ERROR: bench status --watch needs a terminal\n"
    assert code == (0 if started else 2), "the exit code"
    assert capsys.readouterr().err == said, "the error line"
    assert app.return_value.run.call_count == started, "the app starts only on a terminal"


def test_with_no_board_that_has_an_env_yaml_it_says_so_returns_2_and_does_not_start(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], bench_clone: SimpleNamespace
) -> None:
    """With no board holding an env.yaml, `status.watch` exits 2 with an error line and does not start the app.

    Args:
        monkeypatch: Replaces `Watch`, stdin and stdout; restores them at teardown.
        capsys: Captures the error line.
        bench_clone: The fake state folder.
    """
    (bench_clone.root / "boards" / BOARD).mkdir(parents=True)
    app = mock.create_autospec(status.Watch)
    monkeypatch.setattr(status, "Watch", app)
    monkeypatch.setattr(sys, "stdin", mock.Mock(isatty=lambda: True))
    monkeypatch.setattr(sys, "stdout", mock.Mock(isatty=lambda: True))

    code = status.watch(bench_clone.root)

    assert code == 2, "the exit code"
    assert capsys.readouterr().err == "BENCH ERROR: no board has an env.yaml\n", "the error line"
    assert app.return_value.run.call_count == 0, "the app does not start"
