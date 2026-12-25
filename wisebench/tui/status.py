"""Status: `bench status --watch`, Textual's own widgets over one board's records and labgrid.

Writes go through `BenchIO` only; nothing here takes a lock or runs git.
"""

import asyncio
import concurrent.futures
import sys
import threading
from collections.abc import Callable, Iterator
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from textual import events, on, work
from textual.app import App
from textual.binding import Binding
from textual.containers import Horizontal
from textual.drivers.web_driver import WebDriver
from textual.reactive import var
from textual.widget import Widget
from textual.widgets import (
    ContentSwitcher,
    DataTable,
    HelpPanel,
    Input,
    Static,
    Tab,
    Tabs,
)

from wisebench.lab import state
from wisebench.lab.labgrid_adapter import LabgridError
from wisebench.tui import palette, rules, view
from wisebench.tui.bench_io import BenchIO
from wisebench.tui.command_line import CommandLine
from wisebench.tui.history_view import HistoryView
from wisebench.tui.queue_view import QueueView
from wisebench.tui.rows import Rows
from wisebench.tui.run_view import RunView, StagePane

VIM = {
    "j": "down",
    "k": "up",
    "h": "left",
    "l": "right",
    "g": "home",
    "G": "end",
    "ctrl+d": "pagedown",
    "ctrl+u": "pageup",
}


async def in_daemon_thread[T](call: Callable[..., T], *args: object) -> T:
    """Run `call` on a daemon thread, so quitting never waits for it.

    See ADR 0006 rev 1.

    Args:
        call: What to run.
        *args: Its arguments.

    Returns:
        What `call` returned; whatever `call` raised is raised to the caller.

    Raises:
        Exception: Whatever `call` raised.
    """
    future = concurrent.futures.Future()

    def run() -> None:
        """Call `call` and put what came of it in the future, unless it was cancelled."""
        if future.set_running_or_notify_cancel():
            try:
                future.set_result(call(*args))
            except Exception as exc:
                future.set_exception(exc)

    threading.Thread(target=run, daemon=True).start()
    return await asyncio.wrap_future(future)


class Watch(App):
    """The watch view of one board at a time: Run, Queue and History.

    Attributes:
        READ_EVERY: Seconds between reads of the records.
        QUEUE_EVERY: Seconds between reads of the queue while its tab shows.
        CSS_PATH: The stylesheet.
        ENABLE_COMMAND_PALETTE: Textual's command palette is off.
        BINDINGS: The keys and the actions they run.
        tab: The view showing.
        record: The run chosen; None is the newest, followed.
        seen: The read of the disk.
        entries: The waiting jobs of the shown board.
        typed: The directory and ref typed after `:run `; None when none is.
        previewed: The ref typed and what previewing it came to.
    """

    READ_EVERY = 1
    QUEUE_EVERY = 30
    CSS_PATH = "status.tcss"
    ENABLE_COMMAND_PALETTE = False
    BINDINGS = [
        Binding("b", "board(1)", "next board"),
        Binding("B", "board(-1)", "previous board"),
        Binding("1", "live", "Run, the board's run"),
        Binding("2", "tab('queue')", "Queue"),
        Binding("3", "tab('history')", "History"),
        Binding("colon,semicolon", "command(':')", ":run :remove :disable :enable :q"),
        Binding("slash", "command('/')", "search the log"),
        Binding("n", "find", "next match"),
        Binding("left_square_bracket", "step(1)", "older run"),
        Binding("right_square_bracket", "step(-1)", "newer run"),
        Binding("question_mark", "keys", "these keys"),
        Binding("escape", "close", "back to the list"),
        *(Binding(vim, f"simulate_key('{key}')", f"as {key}") for vim, key in VIM.items()),
        Binding("q", "quit", "quit"),
        Binding("ctrl+c", "quit", "quit", priority=True, show=False),
    ]
    tab = var("run", init=False)
    record = var[str | None](None, init=False)
    seen = var(rules.NOTHING, init=False)
    entries = var(list, init=False)
    typed = var[tuple[str | None, str] | None](None, init=False)
    previewed = var[tuple[str, dict[str, Any] | Exception] | None](None, init=False)

    def __init__(self, root: Path) -> None:
        """A view of the first board of the state folder `root` whose `env.yaml` is in.

        Args:
            root: The bench's state folder.
        """
        super().__init__()
        self.register_theme(palette.THEME)
        self.theme = palette.THEME.name
        self.root = root
        self.io = BenchIO(root, state.boards(root)[0])
        self.unreadable = False
        self.animation_level = "none"

    async def on_event(self, event: events.Event) -> None:
        """Act on a key at once, so that keys read together act in the order typed.

        A key posted to a widget acts only after it has bubbled back up, and a key read meanwhile is
        posted to the focus the first one left; so a key is resolved here, against the bindings of
        the focus as it stands, and nothing is posted. A vim key stands for the key it names, except
        in the command line, where every printable key is text.

        Args:
            event: The event.

        Returns:
            None.
        """
        if not isinstance(event, events.Key) or event.is_forwarded:
            await super().on_event(event)
            return
        typing = isinstance(self.focused, Input)
        if typing and event.is_printable:
            await self.focused.on_event(event)
            return
        key = event.key if typing else VIM.get(event.key, event.key)
        if bound := self.screen.active_bindings.get(key):
            await self.run_action(bound.binding.action, bound.node)

    def compose(self) -> Iterator[Widget]:
        """Lay out the tab line, the views, the status bar and the command line.

        Yields:
            Widget: The widgets.
        """
        with Horizontal(id="top"):
            yield Static("bench", id="brand")
            yield Tabs(
                Tab("1 Run", id="tab-run"),
                Tab("2 Queue", id="tab-queue"),
                Tab("3 History", id="tab-history"),
            )
            yield Static(id="clock")
        with ContentSwitcher(initial="run", id="views").data_bind(current=Watch.tab):
            yield RunView(id="run").data_bind(Watch.seen, Watch.record)
            yield QueueView(id="queue").data_bind(Watch.seen, Watch.entries, Watch.previewed)
            yield HistoryView(id="history").data_bind(Watch.seen, Watch.tab)
        with Horizontal(id="bottom"):
            yield Static(f" {self.io.board} ", id="board")
            yield Static(id="state")
            yield Static(palette.KEYS, id="keys")
        yield Static(id="message")
        yield CommandLine(id="command-row")

    def on_mount(self) -> None:
        """Start the clock and the reads."""
        self.query_one("#stages").focus()
        self.query_one("#clock", Static).set_interval(1, self.tick)
        self.tick()
        self.read_disk()

    def tick(self) -> None:
        """Show the time."""
        self.query_one("#clock", Static).update(view.clock(datetime.now(UTC)))

    async def read_now(self) -> None:
        """Read the shown board's records and state off the screen's thread, and show them.

        A read of a board that is no longer the shown one is dropped. A read that fails because
        labgrid cannot be read says why and keeps the last read.

        Returns:
            None.
        """
        io = self.io
        try:
            seen = await in_daemon_thread(io.look)
        except LabgridError as exc:
            if self.is_running and io is self.io:
                self.unreadable = True
                self.say(exc)
            return
        if self.is_running and io is self.io:
            if self.unreadable:
                self.unreadable = False
                self.say("")
            self.seen = seen

    @work
    async def read_disk(self) -> None:
        """Read the records and the bench every `READ_EVERY` seconds.

        Returns:
            None.
        """
        while True:
            await self.read_now()
            if not self.is_running:
                return
            await asyncio.sleep(self.READ_EVERY)

    @work(exclusive=True, group="board")
    async def action_board(self, by: int) -> None:
        """Show the next or previous board whose `env.yaml` is in, and read it at once.

        Args:
            by: 1 the next, -1 the previous, in name order, round.

        Returns:
            None.
        """
        boards = state.boards(self.root)
        if not boards:
            return
        board = boards[(boards.index(self.io.board) + by) % len(boards)] if self.io.board in boards else boards[0]
        self.io = BenchIO(self.root, board)
        self.query_one("#board", Static).update(f" {self.io.board} ")
        self.record, self.entries, self.seen = None, [], rules.NOTHING
        self.query_one(RunView).picked = None
        self.read_queue()
        await self.read_now()

    @work(exclusive=True, group="queue")
    async def read_queue(self) -> None:
        """Read the waiting jobs every `QUEUE_EVERY` seconds while the Queue shows.

        Returns:
            None.
        """
        while self.is_running and self.tab == "queue":
            try:
                entries, error = await in_daemon_thread(self.io.jobs), None
            except Exception as exc:
                entries, error = None, exc
            if not self.is_running:
                return
            if error is None:
                self.entries = entries
            else:
                self.say(error)
            await asyncio.sleep(self.QUEUE_EVERY)

    @work(exclusive=True, group="preview")
    async def read_preview(self) -> None:
        """Read what the `:run` typed would queue, off the screen's thread.

        Returns:
            None.
        """
        if self.typed is None:
            return
        source, ref = self.typed
        try:
            outcome = await in_daemon_thread(self.io.preview, ref, source)
        except Exception as exc:
            outcome = exc
        if self.is_running:
            self.previewed = ref, outcome

    def watch_seen(self) -> None:
        """Show the state; leave a run that is gone."""
        if self.record and all(run.record != self.record for run in self.seen.runs):
            self.record = None
        self.query_one("#state", Static).update(view.state_line(self.seen))

    def watch_typed(self) -> None:
        """Preview the run typed."""
        self.previewed = None
        self.read_preview()

    def watch_record(self) -> None:
        """Name a past run on its tab."""
        label = palette.styled(f"1 Run  {self.record}" if self.record else "1 Run")
        self.query_one("#tab-run", Tab).label = label

    def say(self, text: object) -> None:
        """Show a message under the status bar.

        Args:
            text: The message; blank clears it.
        """
        message = self.query_one("#message", Static)
        message.update(palette.styled(str(text)))
        message.display = bool(text)

    def watch_tab(self) -> None:
        """Mark the tab, and read the queue when it shows."""
        with self.prevent(Tabs.TabActivated):
            self.query_one(Tabs).active = f"tab-{self.tab}"
        self.read_queue()

    def on_tabs_tab_activated(self, event: Tabs.TabActivated) -> None:
        """Show the view of the tab chosen.

        Args:
            event: The tab.
        """
        self.tab = event.tab.id.removeprefix("tab-")

    def action_tab(self, name: str) -> None:
        """Show a view and focus its list.

        Args:
            name: The view.
        """
        self.tab = name
        self.screen.set_focus(self.query_one(f"#{name} Rows"))

    def action_live(self) -> None:
        """Show the newest run, at the stage the bench's state calls for."""
        self.record = None
        self.query_one(RunView).picked = None
        self.action_tab("run")

    def open_run(self, record: str) -> None:
        """Show a run in Run; the newest is followed, not named.

        Args:
            record: The run's record; nothing happens when no such run is read.
        """
        runs = self.seen.runs
        if record in [run.record for run in runs]:
            self.record = None if record == runs[0].record else record
            self.action_tab("run")

    def action_step(self, by: int) -> None:
        """Show the next older or newer run.

        Args:
            by: 1 older, -1 newer.
        """
        runs, run = self.seen.runs, self.query_one(RunView).run
        if run and self.tab == "run" and 0 <= (at := runs.index(run) + by) < len(runs):
            self.open_run(runs[at].record)

    @on(DataTable.RowSelected, "#history-rows")
    def show_record(self, event: DataTable.RowSelected) -> None:
        """Enter in History: show that run.

        Args:
            event: The row.
        """
        if event.row_key.value is not None:
            self.open_run(event.row_key.value)

    def action_keys(self) -> None:
        """Show or hide Textual's keys panel."""
        if self.screen.query(HelpPanel):
            self.action_hide_help_panel()
        else:
            self.action_show_help_panel()

    def action_command(self, text: str, question: str = "") -> None:
        """Open the command line; `:remove` means the queue row selected at this moment.

        Args:
            text: What it starts with.
            question: What it asks, when it takes an answer, not a command.
        """
        self.say("")
        target = self.query_one("#queue-rows", Rows).key if self.tab == "queue" else None
        job = next((each for each in self.entries if each["token"] == target), None)
        self.query_one(CommandLine).open(text, job, question)

    def action_close(self) -> None:
        """Close the command line."""
        self.say("")
        self.query_one(CommandLine).display = False
        self.typed = None
        self.action_tab(self.tab)

    def on_input_changed(self, event: Input.Changed) -> None:
        """Show the Queue while `:run` is typed, and what it would queue.

        Args:
            event: The change.
        """
        is_open = self.query_one(CommandLine).display
        if is_open and event.value.startswith(":run "):
            self.tab = "queue"
        self.typed = rules.typed_run(event.value) if is_open else None

    def on_input_submitted(self, event: Input.Submitted) -> None:
        """Run the command typed, or take the answer to `:enable`.

        Args:
            event: The command line.
        """
        line, text = self.query_one(CommandLine), event.value.strip()
        self.action_close()
        if not line.asked:
            self.command(text, line.target)
        elif text == "y":
            self.write(self.io.enable)

    def command(self, text: str, target: dict | None) -> None:
        """Do what a command typed says.

        Args:
            text: The command.
            target: The waiting job that was selected when the line was opened.
        """
        if text in (":disable", ":enable") and self.io.unit is None:
            self.say("no [run] unit in the bench's settings file")
        elif text == ":q":
            self.exit()
        elif text == ":disable":
            self.write(self.io.disable)
        elif text == ":enable":
            self.action_command("", "Start the timer? [y/N]")
        elif text == ":remove":
            if target is not None:
                self.write(self.io.remove, target["token"], target["name"])
            else:
                self.say("only a waiting job can be removed")
        elif typed := rules.typed_run(text):
            self.write(self.io.queue_run, *typed)
        elif text.startswith("/"):
            self.action_find(text[1:])
        else:
            self.say(f"unknown command {text}")

    @work
    async def write(self, call: Callable[..., str], *args: object) -> None:
        """Make a change off the screen's thread, say what came of it, and read the queue again.

        It runs on asyncio's executor, which the process joins at exit, so `q` waits for a change
        in flight.

        Args:
            call: Makes the change and returns what to say.
            *args: Its arguments.
        """
        try:
            said = await asyncio.to_thread(call, *args)
        except Exception as exc:
            said = exc
        if self.is_running:
            self.say(said)
            self.read_queue()

    def action_find(self, pattern: str | None = None) -> None:
        """Go to the next line holding the search.

        Args:
            pattern: A new search; None goes on with the last.
        """
        if missing := self.query_one(StagePane).find(pattern):
            self.say(f"no match for {missing}")


def watch(root: Path) -> int:
    """Run the watch view until the user quits.

    Args:
        root: The bench's state folder.

    Returns:
        int: The app's return code, 0 when it has none (quit or Ctrl-C); 2 when no board has an
        `env.yaml` (checked first), or when neither on a terminal nor served by Textual's web
        driver.
    """
    if not state.boards(root):
        print("BENCH ERROR: no board has an env.yaml", file=sys.stderr)
        return 2
    app = Watch(root)
    served = issubclass(app.driver_class, WebDriver)
    if not (served or (sys.stdin.isatty() and sys.stdout.isatty())):
        print("BENCH ERROR: bench status --watch needs a terminal", file=sys.stderr)
        return 2
    app.run(mouse=False)
    return app.return_code or 0
