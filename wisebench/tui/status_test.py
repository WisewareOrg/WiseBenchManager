"""`status.watch`: where the watch view starts, with `status.Watch` replaced by an autospec."""

import sys
from unittest import mock

import pytest
from textual import constants
from textual.drivers.linux_driver import LinuxDriver
from textual.drivers.web_driver import WebDriver

from wisebench.tui import status

BOARD = "zero"
NO_TERMINAL = "BENCH ERROR: bench status --watch needs a terminal\n"
NO_BOARD = "BENCH ERROR: no board has an env.yaml\n"


class TestStarting:
    """README "More than one board" and ADR 0006, `bench status --watch`: where the view starts.

    It needs a terminal, or Textual's web driver, and a board whose env.yaml is in; otherwise it
    says why and returns 2.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch, capsys, bench_clone):
        self.monkeypatch, self.capsys, self.root = monkeypatch, capsys, bench_clone.root
        self.board = bench_clone.root / "boards" / BOARD
        self.board.mkdir(parents=True)

    def open_board(self):
        """Put the board's env.yaml in."""
        (self.board / "env.yaml").write_text("targets: {}\n")

    def on_a_terminal(self, stdin, stdout):
        """Make stdin and stdout answer `isatty` with these."""
        self.monkeypatch.setattr(sys, "stdin", mock.Mock(isatty=lambda: stdin))
        self.monkeypatch.setattr(sys, "stdout", mock.Mock(isatty=lambda: stdout))

    def app(self, driver=LinuxDriver):
        """Replace `status.Watch` by an autospec whose app selects `driver`; the autospec."""
        app = mock.create_autospec(status.Watch)
        app.return_value.return_code = None
        app.return_value.driver_class = driver
        self.monkeypatch.setattr(status, "Watch", app)
        return app

    @pytest.mark.parametrize(
        ("stdin", "stdout", "driver", "code", "said", "runs"),
        [
            (False, True, LinuxDriver, 2, NO_TERMINAL, 0),
            (True, False, LinuxDriver, 2, NO_TERMINAL, 0),
            (True, True, LinuxDriver, 0, "", 1),
            (False, False, WebDriver, 0, "", 1),
        ],
        ids=["no stdin terminal", "no stdout terminal", "on a terminal", "served"],
    )
    def test_without_a_terminal_or_textuals_web_driver_it_says_so_returns_2_and_does_not_start(
        self, stdin, stdout, driver, code, said, runs
    ):
        self.open_board()
        app = self.app(driver)
        self.on_a_terminal(stdin, stdout)

        returned = status.watch(self.root)

        error = self.capsys.readouterr().err
        started = app.return_value.run.call_count
        assert returned == code, f"the exit code is {code}, not {returned}"
        assert error == said, f"the error line is {said!r}, not {error!r}"
        assert started == runs, f"the app starts {runs} times, not {started}"

    def test_where_textual_selects_its_web_driver_the_watch_starts_without_a_terminal(self):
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
    def test_with_no_board_that_has_an_env_yaml_it_says_so_returns_2_and_does_not_start(self, tty):
        app = self.app()
        self.on_a_terminal(tty, tty)

        returned = status.watch(self.root)

        error = self.capsys.readouterr().err
        assert returned == 2, f"the exit code is 2, not {returned}"
        assert error == NO_BOARD, f"the error line is {NO_BOARD!r}, not {error!r}"
        assert app.call_count == 0, f"the app is not built: {app.call_count} builds"
        assert app.return_value.run.call_count == 0, (
            f"the app does not start: {app.return_value.run.call_count} runs"
        )
