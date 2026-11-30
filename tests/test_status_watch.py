"""`status.Watch` under Textual's Pilot, over real records, git and a real coordinator.

The coordinator is a real `labgrid-coordinator`; nothing labgrid-shaped is faked.
"""

import asyncio
import contextlib
import json
import os
import re
import stat
import subprocess
import sys
import threading
import time
import unittest
from datetime import UTC, datetime
from functools import partial
from unittest import mock

import pytest
from helpers import (
    BOARD,
    add_settings,
    run_unit_settings,
    settings_file,
    source_repo,
    start_argv,
    stop_argv,
    write_bench_toml,
)
from status_helpers import (
    NAMES,
    OLDER,
    OLDEST,
    STAMP,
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

from wisebench import palette, status, view
from wisebench.bench_io import BenchIO
from wisebench.check import Check
from wisebench.labgrid_adapter import Place
from wisebench.records import Records

SIZE = (120, 34)
NEVER = 3600
OFTEN = 0.02
SEVERAL_A_SECOND = 0.2
QUESTION = "Enable zero-1?"
STOPPED = "2026-11-10T03:15:00+00:00\nthe board is gone\n"
UNRESOLVED = subprocess.CalledProcessError(128, ["git", "rev-parse"])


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
    """A bench clone with a records directory, and the watch view opened over it."""

    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, systemctl, monkeypatch, request):
        self.request = request
        self.clone = bench_clone
        self.systemctl, self.monkeypatch = systemctl, monkeypatch
        self.records = bench_clone.records
        self.alive = False
        add_settings(run_unit_settings())
        self.periods(read=NEVER, queue=NEVER)

    async def asyncSetUp(self):
        """Leave asyncio's debug mode, which `IsolatedAsyncioTestCase` turns on; it is slow."""
        asyncio.get_running_loop().set_debug(False)

    def periods(self, **seconds):
        """Set how often the disk and the queue are read."""
        for name, each in seconds.items():
            self.monkeypatch.setattr(status.Watch, f"{name.upper()}_EVERY", each)

    def record(self, text, name=STAMP, target_suite=()):
        """Write a run's `bench.log` and its target suite's report."""
        suite = self.records / name / "target_suite"
        suite.mkdir(parents=True, exist_ok=True)
        (suite / "report.jsonl").write_text("".join(json.dumps(r) + "\n" for r in target_suite))
        if self.alive and name == STAMP:
            text = self.with_pid(text)
        elif " pid=" in text.partition("\n")[0]:
            text = self.started_now(text)
        (suite.parent / "bench.log").write_text(text)

    @staticmethod
    def started_now(text):
        """`text` with its `run started` line stamped now, after this process began."""
        moment = datetime.now(UTC).isoformat(timespec="seconds")
        first, _, rest = text.partition("\n")
        return re.sub(r"^bench: \S+ ", f"bench: {moment} ", first) + "\n" + rest

    @classmethod
    def with_pid(cls, text):
        """`text` with this process's pid on its `run started` line: a run that is alive."""
        first, _, rest = text.partition("\n")
        return cls.started_now(f"{first} pid={os.getpid()}\n{rest}")

    def live(self):
        """Make the newest run's process alive: its `run started` line names a process that is."""
        self.alive = True
        log = self.records / STAMP / "bench.log"
        if log.exists():
            log.write_text(self.with_pid(log.read_text()))

    @contextlib.asynccontextmanager
    async def watch(self):
        """Open the view and wait for its first read of the records."""
        self.app = status.Watch(BOARD)
        async with self.app.run_test(size=SIZE) as self.pilot:
            count = len(list(self.records.glob("*/bench.log")))
            await self.eventually(lambda: self.records_read == count, "the records are read")
            await self.pilot.pause()
            yield
            self.app.workers.cancel_all()

    async def eventually(self, holds, meaning):
        """Wait for what a worker brings about, and assert it."""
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
        """Per test row: its name, whether it is open, and its output."""
        return [
            (
                node.data.name,
                node.is_expanded,
                [leaf.data for leaf in node.children],
            )
            for node in self.app.query_one(Tree).root.children
        ]

    @property
    def test_row(self):
        """What the cursor is on among the tests: a test's name, or a line of output."""
        data = self.app.query_one(Tree).cursor_node.data
        return data if isinstance(data, str) else data.name

    def table(self, selector):
        """A table's rows: each one's key and the text of its cells."""
        table = self.app.query_one(selector, DataTable)
        return [
            (row.key.value, [str(cell).strip() for cell in table.get_row(row.key)])
            for row in table.ordered_rows
        ]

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

    def says(self, text):
        """Whether the message holds `text`."""
        return text in self.message

    def commands(self):
        """The `systemctl` calls that change the timer."""
        return [call for call in self.systemctl.calls if "is-active" not in call]


class TestRun(WatchCase):
    async def test_a_live_run_shows_its_title_stages_output_and_state(self):
        self.record(run_log("build", build=output("hello")))
        self.live()

        async with self.watch():
            assert "PR #31" in self.shown("#title"), "the run's title"
            assert self.keys_of("#stages") == list(NAMES), "every stage of the run"
            assert list(self.log.lines) == ["hello"], "the open stage's output"
            assert "RUNNING" in self.shown("#state"), "the bench's state"

    async def test_a_run_whose_run_is_alive_is_running_and_one_whose_run_is_gone_is_not(self):
        gone = subprocess.Popen([sys.executable, "-c", "pass"])
        gone.wait()
        self.record(run_log("build", pid=gone.pid), OLDER)
        self.record(run_log("build", pid=os.getpid()))

        async with self.watch():
            alive = self.shown("#state")
            self.record(run_log("build", pid=gone.pid))
            await self.read()

            assert "RUNNING" in alive, "the run's process is alive"
            assert "RUNNING" not in self.shown("#state"), "the run's process is gone"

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

            assert followed == ["build", "bundle", "host_suite"], "it follows with nothing picked"
            assert picked == "bundle", "a picked stage stays"
            assert self.stage == "target_suite", "1 goes back to the stage running"

    async def test_output_appears_once_in_order_one_row_a_line(self):
        self.record(run_log("build", build=output("a", "b")))
        self.live()

        async with self.watch():
            self.record(run_log("build", build=output("a", "b", "", "x\N{LINE SEPARATOR}y", "c")))
            await self.read()

            rows = [line.strip() for line in self.log.lines]
            assert rows == ["a", "b", "", "x<2028>y", "c"], "each line once, blank lines included"

    async def test_another_stage_replaces_the_lines(self):
        self.record(run_log("build", precondition=output("p"), build=output("a", "b")))
        self.live()

        async with self.watch():
            await self.press("k")

            assert list(self.log.lines) == ["p"], "only the stage shown"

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

            assert at_end > 0, "the log is longer than its pane"
            assert held == 0, "scrolled up, it holds still"
            assert self.log.scroll_y == at_end + 2, "G follows the log as it grows"

    async def test_the_failure_box_shows_for_the_newest_run_of_a_disabled_bench_only(self):
        self.record(run_log("bundle", "error"))
        self.record(run_log("bundle", "failed"), OLDER)
        (self.records / "DISABLED").write_text(STOPPED)

        async with self.watch():
            newest = self.shown("#failure")
            await self.press("[")

            assert "the board is gone" in newest, "the reason it stopped"
            assert OLDER in self.shown("#title"), "a past run shows"
            assert self.shown("#failure") == "", "a past run is not the bench's fault"

    async def test_a_disabled_marker_that_cannot_be_read_still_shows_the_bench_stopped(self):
        self.record(run_log("bundle", "error"))
        (self.records / "DISABLED").mkdir()

        async with self.watch():
            await self.eventually(lambda: self.shown("#failure") != "", "the failure box")

            assert "the board is gone" not in self.shown("#failure"), "no reason was read"


class TestSuite(WatchCase):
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

            assert before == {"a": False, "b": True, "c": True, "d": False}, "running and failed"
            assert after == {"a": False, "b": True, "c": False, "d": False}, "c passed and closed"

    async def test_the_cursor_lands_on_the_first_failed_else_the_running_else_the_first(self):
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

    async def test_a_suites_own_output_is_the_first_row_open_when_the_stage_errored(self):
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

    async def test_a_fold_is_the_operators_and_a_test_opens_on_all_its_output(self):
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
            assert self.tests == [("a", True, ["passed"]), ("b", True, ["one", "two"])], (
                "opened on all of its output"
            )

    async def test_output_then_failure_lines_show_once_in_order_as_either_grows(self):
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

            assert (first, second) == ((True, False), (False, True)), "a match, then the next"

    async def test_search_matches_what_is_drawn_and_says_when_nothing_does(self):
        self.record(run_log("build", build=output("2026-11-10 03:10:00 - INFO     - NOTE: first")))
        self.live()

        async with self.watch():
            await self.command("/NOTE")
            found = self.message
            await self.command("/2026")

            assert found == "", "the drawn part matches"
            assert self.message == "no match for 2026", "kas's stamp is not drawn"

    async def test_search_opens_the_test_a_match_is_in_and_goes_to_its_line(self):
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
            self.live()
            await self.read()
            await self.press("3")
            live = self.result_shown
            await self.press("1")
            self.systemctl.answer("is-active", returncode=3)
            self.record(run_log())
            await self.read()
            await self.press("3")

            assert live == "running", "it was running"
            assert self.result_shown == "passed", "it ended"

    @property
    def result_shown(self):
        """The result History shows for the newest run."""
        return self.table("#history-rows")[0][1][3]

    async def test_enter_shows_the_run_under_the_cursor_and_the_newest_is_unnamed(self):
        self.three_runs()

        async with self.watch():
            await self.press("3", "j", "enter")
            past = self.tab, *self.run_shown
            await self.press("3", "g", "enter")

            assert past == ("run", OLDER, [OLDER]), "the run under the cursor, named on its tab"
            assert (self.tab, *self.run_shown) == ("run", STAMP, []), "the newest is unnamed"


class LabgridCase(WatchCase):
    """A watch case with runs in labgrid's lines, read through a real coordinator."""

    @property
    def bench(self):
        """The toy bench over a real coordinator, set up when a test first asks for it."""
        return self.request.getfixturevalue("bench")

    def lines(self, board=BOARD):
        """The shown Queue's rows: each one's cells joined by spaces."""
        return [" ".join(cells) for _, cells in self.table("#queue-rows")]

    async def queue_has(self, count, board=BOARD):
        """Open the Queue and wait for `count` rows."""
        await self.press("2")
        await self.eventually(lambda: len(self.keys_of("#queue-rows")) == count, f"{count} rows")

    def row_text(self):
        """The text of the row the Queue's cursor is on."""
        rows = dict(self.table("#queue-rows"))
        return " ".join(rows[self.row_of("#queue-rows")])

    def github(self):
        """Serve one merge-queue entry, PR 31 `Add slot check`, through `Check`."""
        write_bench_toml(self.clone.checkout)
        add_settings('[github]\nrepo = "a/b"\napp_id = 1\nprivate_key = "/k"\ncheck = "bench"\n')
        entries = [{"pr": 31, "title": "Add slot check", "sha": "9" * 40, "checks": []}]
        self.monkeypatch.setattr(Check, "__init__", lambda self, *args: None)
        self.monkeypatch.setattr(Check, "merge_queue", lambda self: entries)

    def fill_line(self, *placed):
        """Put runs in the board's line: the first holds it, the rest wait, by priority and age.

        Args:
            *placed: `(name, priority)` pairs.
        """
        (holder, _), *waiting = placed
        self.bench.coordinator.acquire(BOARD, holder)
        for name, priority in waiting:
            self.bench.coordinator.reserve(BOARD, name, priority)


class TestQueue(LabgridCase):
    async def test_the_queue_lists_the_boards_holder_then_its_waiters_in_the_lines_order(self):
        self.fill_line(
            ("hand-zero-1-1111111-4242", -1),
            ("ci-zero-1-2222222-4242", -2),
            ("hand-zero-1-3333333-4242", -1),
        )

        async with self.watch():
            await self.queue_has(3)

            rows = self.lines()
            order = [next(w for w in row.split() if len(w) == 7 and w.isalnum()) for row in rows]
            assert [sha for sha in order if sha[0] in "123"] == ["1111111", "3333333", "2222222"]
            assert "by hand" in rows[0] and "by hand" in rows[1], "hand runs are by hand"
            assert "merge queue" in rows[2], "a CI run is the merge queue's"

    async def test_a_merge_queue_row_shows_the_runs_name(self):
        self.fill_line(("hand-zero-1-1111111-4242", -1), ("ci-zero-1-2222222-4242", -2))

        async with self.watch():
            await self.queue_has(2)

            rows = self.lines()
            assert "ci-zero-1-2222222-4242" in rows[1], rows
            assert "merge queue" in rows[1], rows

    async def test_the_queue_lists_the_shown_boards_line_only(self):
        self.bench.add_board("prod")
        self.fill_line(("hand-zero-1-1111111-4242", -1))
        self.bench.coordinator.acquire("prod", "hand-prod-2222222-4242")

        async with self.watch():
            await self.queue_has(1)

            assert "1111111" in self.lines()[0]

    async def test_the_queue_is_read_again_each_period_while_it_shows(self):
        self.periods(queue=SEVERAL_A_SECOND)

        async with self.watch():
            await self.queue_has(0)
            self.bench.coordinator.acquire(BOARD, "hand-zero-1-4444444-4242")
            await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 1, "a read")
            self.bench.coordinator.reserve(BOARD, "ci-zero-1-5555555-4242", -2)

            await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 2, "the next read")

    async def test_the_cursor_stays_on_its_run_through_the_reads(self):
        self.fill_line(
            ("hand-zero-1-1111111-4242", -1),
            ("hand-zero-1-2222222-4242", -1),
            ("hand-zero-1-3333333-4242", -1),
        )
        self.periods(queue=SEVERAL_A_SECOND)
        reads = []
        read = BenchIO.entries
        self.monkeypatch.setattr(BenchIO, "entries", lambda io: reads.append(1) or read(io))

        async with self.watch():
            await self.queue_has(3)
            await self.press("j", "j")
            on = self.row_of("#queue-rows")
            before = len(reads)
            for looks in range(1, 41):
                await self.pilot.pause(0.05)
                assert self.row_of("#queue-rows") == on, f"the cursor left {on} after {looks} looks"

            assert len(reads) - before >= 3, f"the queue was read {len(reads) - before} times"

    async def test_a_coordinator_that_cannot_be_read_is_said_and_the_rows_stay(self):
        self.fill_line(("hand-zero-1-1111111-4242", -1))
        self.periods(queue=SEVERAL_A_SECOND)

        async with self.watch():
            await self.queue_has(1)
            kept = self.lines()
            self.monkeypatch.setenv("LG_COORDINATOR", "127.0.0.1:1")

            await self.eventually(lambda: self.message != "", "why it failed")
            assert self.lines() == kept, "the rows there were"


class TestRunCommand(LabgridCase):
    def started(self, sha, board=BOARD):
        """The run a `bench test` of `sha` on `board` starts, as the coordinator names it."""
        return f"hand-{board}-{sha[:7]}"

    async def test_run_starts_a_run_for_the_commit_the_ref_names_here_or_in_a_directory(self):
        here = self.bench.commit("here")
        there = source_repo(self.clone.elsewhere / "src")
        self.bench.coordinator.acquire("build", "interactive")

        async with self.watch():
            await self.command(f":run {here}")
            await self.command(":run -C src HEAD")

            await self.eventually(
                lambda: self.bench.waiting("build") == [self.started(here), self.started(there)],
                "a run each, at the commit the ref names",
            )

    async def test_a_ref_that_does_not_resolve_starts_nothing_and_says_so(self):
        self.bench.coordinator.acquire("build", "interactive")

        async with self.watch():
            await self.command(":run nosuch")
            await self.eventually(
                lambda: self.message == "nosuch does not resolve to a commit", "why not"
            )

            assert self.bench.coordinator.waiting("build") == [], "nothing is waiting"
            assert self.bench.processes() == [], "no run"

    async def test_a_disabled_board_starts_no_run_and_says_so(self):
        sha = self.bench.commit("x")
        (self.records / "DISABLED").write_text(STOPPED)
        self.bench.coordinator.acquire("build", "interactive")

        async with self.watch():
            await self.command(f":run {sha}")
            await self.eventually(lambda: self.message != "", "a word on why")

            assert self.bench.coordinator.waiting("build") == [], "nothing is waiting"

    async def test_typing_run_shows_the_queue_and_what_the_ref_would_run(self):
        assert self.bench.builder.is_dir(), "the preview resolves in the builder"
        async with self.watch():
            await self.press(*":run")
            before = self.tab
            await self.press(*" HEAD")
            await self.eventually(
                lambda: '"toy layer", clean tree' in self.shown("#preview"), "the commit's subject"
            )

            assert (before, self.tab) == ("run", "queue"), "the Queue shows once a ref is typed"

    async def test_the_preview_says_the_builder_is_not_clean_when_it_has_a_change(self):
        (self.bench.builder / "tracked.txt").write_text("changed\n")

        async with self.watch():
            await self.press(*":run HEAD")

            await self.eventually(
                lambda: (
                    "clean tree" not in self.shown("#preview")
                    and "toy layer" in self.shown("#preview")
                ),
                "the preview says the tree is not clean",
            )


class TestWhichRun(LabgridCase):
    """With several runs live, the Run tab follows the one whose name holds the board."""

    CI, HAND = "ci-zero-1-aaaaaaa-4242", "hand-zero-1-bbbbbbb-4242"

    def two_live_runs(self):
        """The CI run (older record) and a newer hand run, both with a live process."""
        self.github()
        pid = os.getpid()
        self.record(run_log("build", kind="run", pr=31, pid=pid, name=self.CI), OLDER)
        newer = run_log("checkout", kind="test", ref="feature/x", pr=None, pid=pid, name=self.HAND)
        self.record(newer)

    async def test_the_run_that_holds_the_board_is_shown_though_a_newer_one_is_live(self):
        self.two_live_runs()
        self.fill_line((self.CI, -2), (self.HAND, -1))

        async with self.watch():
            await self.eventually(lambda: OLDER in self.shown("#title"), "the holder's record")

            await self.press("2")
            await self.eventually(lambda: len(self.keys_of("#queue-rows")) == 2, "the queue")
            running, waiting = self.lines()
            assert "running" in running and "PR #31" in running, running
            assert "running" not in waiting and "feature/x" in waiting, waiting

    async def test_with_no_run_holding_the_board_the_newest_live_run_is_shown(self):
        self.two_live_runs()
        self.bench.coordinator.acquire("build", "interactive")
        self.bench.coordinator.reserve("build", self.CI, -2)
        self.bench.coordinator.reserve("build", self.HAND, -1)

        async with self.watch():
            await self.eventually(lambda: STAMP in self.shown("#title"), "the newest record")

            assert OLDER not in self.shown("#title")

    async def test_one_live_run_asks_labgrid_nothing(self):
        asked = []
        for method in ("holder", "line"):
            self.monkeypatch.setattr(
                Place, method, lambda self, *args, method=method: asked.append(method)
            )
        self.record(run_log("build", kind="run", pr=31, pid=os.getpid(), name=self.CI))

        async with self.watch():
            await self.pilot.pause(0.2)

            assert "RUNNING" in self.shown("#state")
        assert asked == []

    async def test_a_coordinator_that_cannot_be_asked_leaves_the_newest_live_run_shown(self):
        self.two_live_runs()
        self.monkeypatch.setenv("LG_COORDINATOR", "127.0.0.1:1")

        async with self.watch():
            await self.eventually(lambda: STAMP in self.shown("#title"), "the newest record")

            assert "RUNNING" in self.shown("#state")


class TestQueueRows(LabgridCase):
    """A queue row is what the owner's artboard shows, fed by labgrid, the record and GitHub."""

    HOLDER, HAND, CI = (
        "hand-zero-1-ffffff0-4242",
        "hand-zero-1-ccccccc-4242",
        "ci-zero-1-bbbbbbb-4242",
    )

    def holder_is_the_live_run(self):
        """The holder has the only live record, so it is the running row and the others wait."""
        pid = os.getpid()
        self.record(
            run_log("build", kind="test", ref="holder-ref", pr=None, name=self.HOLDER, pid=pid),
            OLDER,
        )

    async def rows(self, count):
        """Open the Queue and return its rows once it has `count`."""
        await self.queue_has(count)
        return self.lines()

    async def test_a_hand_row_shows_its_ref_its_sha_and_when_its_reservation_was_made(self):
        self.holder_is_the_live_run()
        self.record(
            run_log("checkout", kind="test", ref="feature/rauc-retry", pr=None, name=self.HAND),
            OLDEST,
        )
        self.fill_line((self.HOLDER, -1), (self.HAND, -1))

        async with self.watch():
            hand = (await self.rows(2))[1]

        created = self.bench.coordinator.reservation_of(self.HAND)["created"]
        added = datetime.fromtimestamp(created).astimezone().strftime("%H:%M")
        for shown in ("by hand", "feature/rauc-retry", "ccccccc", added):
            assert shown in hand, (shown, hand)

    async def test_a_ci_row_shows_its_pr_and_the_merge_queues_title_and_no_added_time(self):
        self.github()
        self.holder_is_the_live_run()
        self.record(run_log("checkout", kind="run", pr=31, name=self.CI), OLDEST)
        self.fill_line((self.HOLDER, -1), (self.CI, -2))

        async with self.watch():
            ci = (await self.rows(2))[1]

        assert "merge queue" in ci and "PR #31 Add slot check" in ci, ci
        created = self.bench.coordinator.reservation_of(self.CI)["created"]
        assert datetime.fromtimestamp(created).astimezone().strftime("%H:%M") not in ci, ci

    async def test_an_interactive_holder_keeps_its_row_while_a_live_run_waits_for_the_board(self):
        run = "hand-zero-1-aaaaaaa-4242"
        self.record(run_log("checkout", kind="test", ref="x", pr=None, name=run, pid=os.getpid()))
        self.fill_line(("interactive", 0), (run, -1))

        async with self.watch():
            rows = await self.rows(2)

        assert any("interactive" in row for row in rows), rows
        assert sum("by hand x" in row for row in rows) == 1, "the waiting run shows once"

    async def test_a_name_that_is_no_runs_is_a_hand_row_with_no_sha(self):
        self.fill_line((self.HOLDER, -1), ("interactive", 0))

        async with self.watch():
            row = (await self.rows(2))[1]

        assert "by hand" in row and "interactive" in row, row

    async def test_a_reservation_with_no_record_shows_its_name(self):
        self.fill_line((self.HOLDER, -1), ("hand-zero-1-9999999-4242", -1))

        async with self.watch():
            row = (await self.rows(2))[1]

        assert "hand-zero-1-9999999-4242" in row, row


class TestRemoveCommand(LabgridCase):
    def setUp(self):
        """A board held by one run, with a hand run and a CI run waiting for it."""
        self.hand, self.ci = "hand-zero-1-aaaaaaa-4242", "ci-zero-1-bbbbbbb-4242"
        self.fill_line(("hand-zero-1-ffffff0-4242", -1), (self.hand, -1), (self.ci, -2))

    def waiting(self):
        """The names waiting for the board."""
        return self.bench.coordinator.waiting(BOARD)

    async def selected(self, text):
        """Wait for the cursor to be on the row that shows `text`."""

        def on_row():
            keys = self.keys_of("#queue-rows")
            rows = dict(self.table("#queue-rows"))
            return keys and text in " ".join(rows[self.row_of("#queue-rows")])

        await self.eventually(on_row, f"the cursor is on {text}")

    async def said(self):
        """Wait until the command has said what came of it."""
        await self.eventually(lambda: self.message != "", "the command said what came of it")

    async def test_remove_cancels_the_reservation_of_the_selected_run_only(self):
        async with self.watch():
            await self.queue_has(3)
            await self.press("j")
            await self.selected("aaaaaaa")
            await self.command(":remove")

            await self.eventually(lambda: self.waiting() == [self.ci], "only the selected run")

    async def test_remove_means_the_row_selected_when_the_line_opened(self):
        self.periods(queue=SEVERAL_A_SECOND)
        async with self.watch():
            await self.queue_has(3)
            await self.press("j")
            await self.selected("aaaaaaa")
            await self.press(*":remove")
            self.bench.coordinator.cancel(self.hand)
            await self.selected("ffffff0")
            assert self.message == "", "nothing is said before the command runs"
            await self.press("enter")
            await self.said()

            assert self.waiting() == [self.ci], "the run in its place stays"

    async def test_remove_on_the_run_that_holds_the_board_cancels_nothing(self):
        async with self.watch():
            await self.queue_has(3)
            await self.selected("ffffff0")
            assert self.message == "", "nothing is said before the command runs"
            await self.command(":remove")
            await self.said()

            assert self.bench.coordinator.holder(BOARD) == "hand-zero-1-ffffff0-4242"
            assert self.waiting() == [self.hand, self.ci], "nobody left the line"

    async def test_remove_with_the_line_opened_on_another_tab_removes_nothing(self):
        async with self.watch():
            await self.queue_has(3)
            await self.press("j")
            await self.selected("aaaaaaa")
            await self.press("1")
            assert self.message == "", "nothing is said before the command runs"
            await self.command(":remove")
            await self.said()

            assert self.waiting() == [self.hand, self.ci], "nothing is removed"


class TestTwinRuns(LabgridCase):
    """Two runs of one commit on one board differ by the pid their names end in."""

    FIRST, SECOND = "hand-zero-1-aaaaaaa-100", "hand-zero-1-aaaaaaa-200"

    async def test_remove_cancels_the_selected_run_and_not_its_twin(self):
        self.fill_line(("hand-zero-1-ffffff0-4242", -1), (self.FIRST, -1), (self.SECOND, -1))
        self.periods(queue=NEVER)

        async with self.watch():
            await self.queue_has(3)
            await self.press("j")
            await self.command(":remove")

            await self.eventually(
                lambda: self.bench.coordinator.waiting(BOARD) == [self.SECOND], "the first goes"
            )


class TestBenchCommands(LabgridCase):
    def setUp(self):
        """A disabled bench."""
        self.disabled = self.records / "DISABLED"
        self.disabled.write_text(STOPPED)

    async def test_disable_stops_the_timer_once_and_says_so(self):
        async with self.watch():
            await self.command(":disable")
            await self.eventually(lambda: self.message == "bench disabled", "what came of it")

            assert self.commands() == [stop_argv("bench-run")], "the timer is stopped once"

    async def test_disable_and_enable_act_on_the_timer_the_settings_run_unit_names(self):
        path = settings_file()
        path.write_text(path.read_text().replace('unit = "bench-run"', 'unit = "scratch-unit"'))
        self.disabled.write_text(STOPPED)

        async with self.watch():
            await self.command(":disable")
            await self.eventually(lambda: self.message == "bench disabled", "stopped")
            await self.command(":enable")
            await self.press("y", "enter")
            await self.eventually(lambda: self.message == "bench enabled", "started")

            assert self.commands() == [stop_argv("scratch-unit"), start_argv("scratch-unit")]
            assert [
                "systemctl",
                "--user",
                "is-active",
                "scratch-unit.timer",
            ] in self.systemctl.calls

    async def test_a_command_that_is_none_of_them_says_so_and_changes_nothing(self):
        async with self.watch():
            for text in (":disabel", ":remove 5"):
                with self.subTest(text):
                    await self.command(text)

                    await self.eventually(
                        partial(self.says, f"unknown command {text}"), "the command is refused"
                    )
                    assert self.commands() == [], "the timer is left alone"
                    assert self.disabled.exists(), "DISABLED is left in place"

    async def test_a_failure_to_stop_or_start_the_timer_is_shown(self):
        async with self.watch():
            for verb, commands in (("stop", [":disable"]), ("start", [":enable", "y"])):
                with self.subTest(verb):
                    self.systemctl.answer(verb, returncode=1, stderr=f"no {verb}\n")
                    for each in commands:
                        await self.command(each)

                    await self.eventually(
                        partial(self.says, f"systemctl failed: no {verb}"), "why not"
                    )

    async def test_enable_asks_and_y_enables(self):
        async with self.watch():
            await self.command(":enable")
            asked, before = self.question, (self.disabled.exists(), self.commands())
            await self.press("y", "enter")
            await self.eventually(lambda: self.message == "bench enabled", "what came of it")

            assert QUESTION in asked, "it asks first"
            assert before == (True, []), "nothing changes before the answer"
            assert self.commands() == [start_argv("bench-run")], "the timer is started"
            assert not self.disabled.exists(), "DISABLED is removed"

    async def test_any_other_answer_changes_nothing(self):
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

    async def test_a_command_line_opened_after_the_question_was_left_is_a_plain_one(self):
        async with self.watch():
            await self.command(":enable")
            asked = self.question
            await self.press("tab")
            await self.command(":disable")
            await self.eventually(partial(self.says, "bench disabled"), "the command runs")

            assert QUESTION in asked, "it asked"
            assert self.commands() == [stop_argv("bench-run")], "only what was typed"

    async def test_without_a_run_unit_both_say_so_and_change_nothing(self):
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

    async def test_a_message_shows_beside_the_question_and_y_still_answers_it(self):
        self.monkeypatch.setenv("LG_COORDINATOR", "127.0.0.1:1")
        self.periods(queue=SEVERAL_A_SECOND)

        async with self.watch():
            await self.press("2")
            await self.eventually(lambda: self.message != "", "a read failed")
            await self.command(":enable")
            await self.eventually(lambda: self.message != "", "the next read failed")
            asked = self.question
            await self.command("y")
            await self.eventually(partial(self.says, "bench enabled"), "the answer is taken")

            assert QUESTION in asked, "the question stays"
            assert self.commands() == [start_argv("bench-run")], "the timer is started"


class TestReads(LabgridCase):
    async def test_a_key_takes_effect_before_a_blocked_call_returns(self):
        self.record(run_log())
        await self.key_while_blocked("runs", [], Held([]))

    async def key_while_blocked(self, name, keys, held):
        """Press a key while a call is held, and assert it took effect before the call returned."""
        self.periods(read=OFTEN)
        async with self.watch():
            self.monkeypatch.setattr(Records, name, held)
            await self.press(*keys)
            await self.eventually(held.started.is_set, "the call began")
            await self.press("3")
            tab, returned = self.tab, held.returned
            held.released.set()

            assert tab == "history", "the key took effect"
            assert not returned, "before the call returned"

    async def test_looking_around_and_cancelling_every_command_writes_nothing(self):
        self.fill_line(("hand-zero-1-1111111-4242", -1))
        self.record(
            run_log("target_suite", target_suite=queued("a") + started_log("a", 26, "boot")),
            target_suite=reports("a"),
        )
        self.record(run_log(), OLDER)
        (self.records / "DISABLED").write_text(STOPPED)
        processes = []
        with self.monkeypatch.context() as patch:
            patch.setattr(subprocess, "Popen", lambda argv, **kw: processes.append(argv))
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
            started = [argv for argv in processes if argv[0] != "git"]
            assert started == [], "no run process started; the preview only reads with git"
            assert self.commands() == [], "systemctl is only asked whether the timer is active"
            assert self.bench.coordinator.holder(BOARD) == "hand-zero-1-1111111-4242", (
                "labgrid is only read"
            )

    def snapshot(self):
        """Every entry of the clone and the records: kind, mtime and bytes."""
        found = {}
        for path in sorted([self.clone.root, *self.clone.root.rglob("*")]):
            info = path.lstat()
            body = path.read_bytes() if stat.S_ISREG(info.st_mode) else None
            found[str(path)] = (stat.S_IFMT(info.st_mode), info.st_mtime_ns, body)
        return found


class TestKeys(LabgridCase):
    async def test_vim_keys_move_a_list_as_the_named_keys_do(self):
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

    async def test_keys_that_arrive_together_act_in_the_order_typed(self):
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)

        async with self.watch():
            await self.press("3")
            for key, character in (("j", "j"), ("enter", "\r")):
                self.app.post_message(events.Key(key, character))
            await self.eventually(lambda: self.tab == "run", "Enter opened a run")

            assert OLDER in self.shown("#title"), "the one j moved to"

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
            await self.eventually(lambda: self.typed == ":run 1n", "the whole burst is text")

            assert self.tab == "queue", "`:run ` showed the Queue, and the `1` did not take it back"

    async def test_keys_that_arrive_in_one_burst_act_as_if_typed_one_by_one(self):
        for name in (STAMP, OLDER, OLDEST):
            self.record(run_log(), name)
        waiting = [(f"hand-zero-1-{n}-4242", -1) for n in ("2222222", "3333333")]
        self.fill_line(("hand-zero-1-1111111-4242", -1), *waiting)
        self.periods(queue=NEVER)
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
                lambda: "2222222" in self.row_text(),
            ),
            (
                "a command after a vim key",
                "2",
                ["j", *":remove", "\r"],
                lambda: self.bench.coordinator.waiting(BOARD) == ["hand-zero-1-3333333-4242"],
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

    async def from_row_30(self, key):
        """The row a key moves History's cursor to from row 30."""
        table = self.app.query_one("#history-rows", DataTable)
        table.move_cursor(row=30)
        await self.press(key)
        return table.cursor_row

    async def test_colon_semicolon_and_question_mark_open_what_they_name(self):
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

    async def test_in_the_command_line_a_key_is_text_and_esc_gives_the_list_focus(self):
        async with self.watch():
            await self.press(*":q1j?")
            typed, tab = self.typed, self.tab
            await self.press("escape")

            assert (typed, tab) == (":q1j?", "run"), "no key acts"
            assert self.typed is None, "Esc closes the line"
            assert self.app.focused.id == "stages", "the view's list has focus"

    async def test_colon_q_ends_the_view(self):
        async with self.watch():
            running = self.app.is_running
            await self.pilot.press(*":q", "enter")
            await self.eventually(lambda: not self.app.is_running, "it ends")

            assert running, "it was running"
            assert not self.app.return_code, "and that is no failure"


class TestCost(WatchCase):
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
            opened = self.tests[0][1:]
            costs["unfold"] = await self.key("space", "space")

            assert rows == 601, "every record is in History"
            assert opened == (True, lines), "the first test opened"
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

            assert (before, self.log.line_count) == (12_000, 12_001), "the new line shows"
            assert shown.call_count == 1, "only the new line is handled"
            assert 0 < cells.call_count < 500, "not a cell per record, with History hidden"

    async def test_a_long_tests_work_is_the_rows_drawn_and_the_lines_added(self):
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


@pytest.mark.parametrize(
    ("stdin", "stdout", "started"), [(False, True, 0), (True, False, 0), (True, True, 1)]
)
def test_without_a_terminal_it_says_so_returns_2_and_does_not_start(
    monkeypatch, capsys, bench_clone, stdin, stdout, started
):
    app = mock.create_autospec(status.Watch)
    app.return_value.return_code = None
    monkeypatch.setattr(status, "Watch", app)
    monkeypatch.setattr(sys, "stdin", mock.Mock(isatty=lambda: stdin))
    monkeypatch.setattr(sys, "stdout", mock.Mock(isatty=lambda: stdout))

    code = status.watch()

    said = "" if started else "BENCH ERROR: bench status --watch needs a terminal\n"
    assert code == (0 if started else 2), "the exit code"
    assert capsys.readouterr().err == said, "the error line"
    assert app.return_value.run.call_count == started, "the app starts only on a terminal"


class TestBoards(LabgridCase):
    def board(self, name, access=True):
        """Make a board's folder; its `env.yaml` is in when `access`. Returns its records."""
        folder = self.clone.root / "boards" / name
        (folder / "records").mkdir(parents=True)
        if access:
            (folder / "env.yaml").write_text("targets: {}\n")
        return folder / "records"

    def record_in(self, records, text, name=STAMP):
        """Write a run's `bench.log` in another board's records."""
        (records / name).mkdir()
        (records / name / "bench.log").write_text(text)

    @property
    def shown_board(self):
        """The name in the box at the left of the status bar."""
        return self.shown("#board")

    async def test_the_status_bar_opens_with_the_shown_boards_name(self):
        async with self.watch():
            assert self.shown_board == BOARD

    async def test_b_and_capital_b_show_the_next_and_previous_board_by_name_and_wrap(self):
        self.board("prod")
        self.board("pi3a")

        async with self.watch():
            names = []
            for key in ("b", "b", "b", "B", "B", "B"):
                await self.press(key)
                names.append(self.shown_board)

        assert names == ["pi3a", "prod", BOARD, "prod", "pi3a", BOARD]

    async def test_a_board_without_an_env_yaml_is_never_shown(self):
        self.board("prod", access=False)

        async with self.watch():
            await self.press("b")

            assert self.shown_board == BOARD, "the one board with access stays"

    async def test_switching_shows_the_other_boards_runs_and_none_of_the_first(self):
        other = self.board("prod")
        self.record(run_log(), STAMP)
        self.record_in(other, run_log(ref="prod-ref", pr=None, kind="test"), OLDER)

        async with self.watch():
            await self.press("3")
            assert self.keys_of("#history-rows") == [STAMP]
            await self.press("b")
            await self.eventually(
                lambda: self.keys_of("#history-rows") == [OLDER], "the other board's runs"
            )
            await self.press("B")
            await self.eventually(lambda: self.keys_of("#history-rows") == [STAMP], "back")

    async def test_the_enable_question_names_the_board_shown(self):
        self.board("prod")

        async with self.watch():
            await self.press("b")
            await self.command(":enable")

            assert "Enable prod?" in self.question
