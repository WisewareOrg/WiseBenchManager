"""`status.watch`: where the watch view starts, with `status.Watch` replaced by an autospec."""

import asyncio
import sys
import unittest
from types import SimpleNamespace
from unittest import mock

import pytest
from textual import constants
from textual.drivers.linux_driver import LinuxDriver

from wisebench.tui import status

BOARD = "zero"
NO_TERMINAL = "BENCH ERROR: bench status --watch needs a terminal\n"
NO_BOARD = "BENCH ERROR: no board has an env.yaml\n"


class TestStarting:
    """README "More than one board" and ADR 0006 rev 1, `bench status --watch`: where the view starts.

    It needs a terminal, or Textual's web driver, and a board whose env.yaml is in; otherwise it
    says why and returns 2.
    """

    @pytest.fixture(autouse=True)
    def _setup(
        self, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], bench_clone: SimpleNamespace
    ) -> None:
        """Name the state folder and make an empty board directory in it.

        Args:
            monkeypatch: Replaces the standard streams and `status.Watch`.
            capsys: Captures what the view says on stderr.
            bench_clone: The mock state folder.
        """
        self.monkeypatch, self.capsys, self.root = monkeypatch, capsys, bench_clone.root
        self.board = bench_clone.root / "boards" / BOARD
        self.board.mkdir(parents=True)

    def open_board(self) -> None:
        """Put the board's env.yaml in."""
        (self.board / "env.yaml").write_text("targets: {}\n")

    def on_a_terminal(self, stdin: bool, stdout: bool) -> None:
        """Make stdin and stdout answer `isatty` with these.

        Args:
            stdin: What `sys.stdin.isatty` answers.
            stdout: What `sys.stdout.isatty` answers.
        """
        self.monkeypatch.setattr(sys, "stdin", mock.Mock(isatty=lambda: stdin))
        self.monkeypatch.setattr(sys, "stdout", mock.Mock(isatty=lambda: stdout))

    def app(self) -> mock.NonCallableMagicMock:
        """Replace `status.Watch` by an autospec whose app selects the terminal driver.

        Returns:
            The autospec standing for `status.Watch`.
        """
        app = mock.create_autospec(status.Watch)
        app.return_value.return_code = None
        app.return_value.driver_class = LinuxDriver
        self.monkeypatch.setattr(status, "Watch", app)
        return app

    @pytest.mark.parametrize(
        ("stdin", "stdout", "code", "said", "runs"),
        [
            (False, True, 2, NO_TERMINAL, 0),
            (True, False, 2, NO_TERMINAL, 0),
            (True, True, 0, "", 1),
        ],
        ids=["no stdin terminal", "no stdout terminal", "on a terminal"],
    )
    def test_with_a_terminal_driver_the_watch_starts_only_on_a_terminal(
        self, stdin: bool, stdout: bool, code: int, said: str, runs: int
    ) -> None:
        """Served by Textual's web driver it starts without one.

        That case is
        `test_where_textual_selects_its_web_driver_the_watch_starts_without_a_terminal`.

        Args:
            stdin: Whether stdin is a terminal.
            stdout: Whether stdout is a terminal.
            code: The exit code the watch returns.
            said: The error line the watch writes.
            runs: How many times the app starts.
        """
        self.open_board()
        app = self.app()
        self.on_a_terminal(stdin, stdout)

        returned = status.watch(self.root)

        error = self.capsys.readouterr().err
        started = app.return_value.run.call_count
        assert returned == code, f"the exit code is {code}, not {returned}"
        assert error == said, f"the error line is {said!r}, not {error!r}"
        assert started == runs, f"the app starts {runs} times, not {started}"

    def test_where_textual_selects_its_web_driver_the_watch_starts_without_a_terminal(self) -> None:
        """Where textual selects its web driver the watch starts without a terminal."""
        self.open_board()
        self.monkeypatch.setattr(constants, "DRIVER", "textual.drivers.web_driver:WebDriver")
        run = mock.Mock()
        self.monkeypatch.setattr(status.Watch, "run", run)
        self.on_a_terminal(False, False)

        returned = status.watch(self.root)

        error = self.capsys.readouterr().err
        assert returned == 0, f"the exit code is 0, not {returned}"
        assert error == "", f"no error line: {error!r}"
        assert run.call_count == 1, f"it starts served once, not {run.call_count} times"

    @pytest.mark.parametrize("tty", [True, False], ids=["on a terminal", "without a terminal"])
    def test_with_no_board_that_has_an_env_yaml_it_says_so_returns_2_and_does_not_start(self, tty: bool) -> None:
        """With no board that has an env yaml it says so returns 2 and does not start.

        Args:
            tty: Whether stdin and stdout are terminals.
        """
        app = self.app()
        self.on_a_terminal(tty, tty)

        returned = status.watch(self.root)

        error = self.capsys.readouterr().err
        assert returned == 2, f"the exit code is 2, not {returned}"
        assert error == NO_BOARD, f"the error line is {NO_BOARD!r}, not {error!r}"
        assert app.call_count == 0, f"the app is not built: {app.call_count} builds"
        assert app.return_value.run.call_count == 0, f"the app does not start: {app.return_value.run.call_count} runs"


class TestInDaemonThread(unittest.IsolatedAsyncioTestCase):
    """ADR 0006 rev 1, `bench status --watch`: a call runs on a daemon thread, so quitting never waits for it."""

    async def test_a_call_cancelled_before_its_thread_runs_is_never_made(self) -> None:
        """A call cancelled before its thread runs is never made.

        Guards against a call the view cancelled being made once its thread starts (`in_daemon_thread`).
        """
        call = mock.Mock(return_value="read")
        started = []
        with mock.patch.object(
            status, "threading", mock.Mock(Thread=lambda **kwargs: mock.Mock(start=lambda: started.append(kwargs)))
        ):
            waiting = asyncio.create_task(status.in_daemon_thread(call, "arg"))
            await asyncio.sleep(0)
            waiting.cancel()
            with pytest.raises(asyncio.CancelledError):
                await waiting
        (thread,) = started
        thread["target"]()

        assert thread["daemon"], "the call runs on a daemon thread"
        assert call.call_args_list == [], f"a cancelled call is not made: {call.call_args_list!r}"
