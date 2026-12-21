"""`bench_state`: liveness from labgrid's users, the timer's state, the run unit and closed boards.

The systemctl calls are recorded by the root conftest's `systemctl` mock.
"""

import subprocess

import pytest
from helpers import run_unit_settings, settings_file, start_argv, stop_argv
from status_helpers import STAMP, mark

from wisebench.lab import bench_state
from wisebench.tui import runlog

FAILURES = [
    pytest.param(
        dict(returncode=1, stderr="Unit bench-run.timer not found.\n"),
        "systemctl failed: Unit bench-run.timer not found.",
        id="stderr",
    ),
    pytest.param(dict(returncode=5, stderr=""), "systemctl failed: exit 5", id="no stderr"),
    pytest.param(
        dict(raises=OSError("no systemctl")), "systemctl failed: no systemctl", id="oserror"
    ),
    pytest.param(
        dict(raises=subprocess.TimeoutExpired("systemctl", 1)),
        f"systemctl failed: {subprocess.TimeoutExpired('systemctl', 1)}",
        id="timeout",
    ),
]


CHANGES = [
    pytest.param(bench_state.stop_timer, "stop", stop_argv, id="disable"),
    pytest.param(bench_state.enable, "start", start_argv, id="enable"),
]
NAME = "ci-zero-5585caf"


def live_run(*extra, started="run started kind=run ref=main pr=1 name=" + NAME):
    """A `kind=run` run with only a start marker, then `extra` log text."""
    return runlog.parse_run(STAMP, mark(started) + "".join(extra), {})


class TestTheTimer:
    """README "Running it", the watch view: `:disable` and `:enable` change the CI timer.

    The bottom bar reports the timer's state.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, systemctl):
        self.systemctl = systemctl

    def assert_one_call(self):
        """Fail unless one systemctl call was made; it, as `(argv, keyword arguments)`."""
        calls = self.systemctl.invocations
        assert len(calls) == 1, f"one systemctl call is made: {calls}"
        return calls[0]

    @pytest.mark.parametrize(("change", "verb", "argv"), CHANGES)
    def test_a_change_runs_its_verb_on_the_timer_unit_with_the_query_timeout(
        self, change, verb, argv
    ):
        returned = change("bench-run")

        command, kwargs = self.assert_one_call()
        assert returned is None, f"a change that worked returns None, not {returned!r}"
        assert command == argv("bench-run"), f"the timer unit is sent {verb}: {command}"
        assert kwargs["timeout"] == 1, f"the call has the 1 s query timeout: {kwargs}"

    @pytest.mark.parametrize(("change", "verb", "argv"), CHANGES)
    @pytest.mark.parametrize(("answer", "text"), FAILURES)
    def test_a_change_that_fails_returns_the_failure_text_and_does_not_raise(
        self, change, verb, argv, answer, text
    ):
        self.systemctl.answer(verb, **answer)

        returned = change("bench-run")

        assert returned == text, f"the failure text is {text!r}, not {returned!r}"

    @pytest.mark.parametrize(
        ("answer", "expected"),
        [
            (dict(returncode=0), "on"),
            (dict(returncode=3), "off"),
            (dict(returncode=1), "—"),
            (dict(raises=FileNotFoundError("systemctl")), "—"),
            (dict(raises=subprocess.TimeoutExpired("systemctl", 1)), "—"),
        ],
        ids=["active", "inactive", "failed", "no systemctl", "timeout"],
    )
    def test_the_timer_is_asked_with_is_active_and_a_one_second_timeout(self, answer, expected):
        self.systemctl.answer("is-active", **answer)

        state = bench_state.timer_state("bench-run")

        command, kwargs = self.assert_one_call()
        assert state == expected, f"the timer reads {expected!r}, not {state!r}"
        assert command == ["systemctl", "--user", "is-active", "bench-run.timer"], (
            f"the timer unit is asked is-active: {command}"
        )
        assert kwargs["timeout"] == 1, f"the call has the 1 s query timeout: {kwargs}"

    @pytest.mark.parametrize(
        ("newest", "unit", "answer", "live", "timer"),
        [
            (live_run(), "bench-run", dict(returncode=0), True, "on"),
            (None, "bench-run", dict(returncode=3), False, "off"),
            (live_run(), None, dict(returncode=0), True, "—"),
        ],
        ids=["live with the timer on", "idle with the timer off", "no run unit: no timer"],
    )
    def test_read_bench_gives_liveness_and_the_timer(self, newest, unit, answer, live, timer):
        self.systemctl.answer("is-active", **answer)

        read = bench_state.read_bench(newest, unit, {NAME})

        assert read.live == live, f"the bench is live only while its run holds the board: {read}"
        assert read.timer == timer, f"the timer is its state, or the dash with no unit: {read}"


class TestLiveness:
    """README "Running it", the watch view: the run whose name holds the board's place is live."""

    @pytest.mark.parametrize(
        ("run", "users", "expected"),
        [
            (live_run(), {NAME, "someone"}, True),
            (live_run(), {"someone"}, False),
            (live_run(), set(), False),
            (live_run(mark("run passed", 9)), {NAME}, False),
            (live_run(started="run started kind=run ref=main pr=1"), {NAME}, False),
        ],
        ids=[
            "its name holds the board",
            "another name",
            "nobody",
            "result line",
            "record from main",
        ],
    )
    def test_a_run_is_live_only_with_no_result_line_and_its_name_among_labgrids_users(
        self, run, users, expected
    ):
        live = bench_state.is_live(run, users)

        assert live is expected, f"is_live is {live} for users {users}, not {expected}"

    def test_the_run_started_line_names_the_run(self):
        run = live_run()

        assert run.name == NAME, f"the run's name is read from its started line, not {run.name!r}"


class TestTheRunUnit:
    """README "What a layer provides": the settings file's `[run] unit` names the CI timer."""

    @pytest.fixture(autouse=True)
    def _setup(self):
        """No settings file, though the root conftest writes one."""
        self.file = settings_file()
        self.file.parent.mkdir(parents=True, exist_ok=True)
        self.file.unlink(missing_ok=True)

    @pytest.mark.parametrize(
        ("settings", "unit"),
        [
            (None, None),
            ("[run\nunit = ", None),
            ('[github]\nrepo = "a/b"\n', None),
            (run_unit_settings(), "bench-run"),
        ],
        ids=["no file", "invalid toml", "no [run] table", "a [run] unit"],
    )
    def test_read_run_unit_is_the_settings_run_unit_and_none_without_one(self, settings, unit):
        if settings is not None:
            self.file.write_text(settings)

        read = bench_state.read_run_unit()

        assert read == unit, f"the run unit is {unit!r}, not {read!r}"


class TestAClosedBoard:
    """README "More than one board": a board is closed while its `env.yaml` is out."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path):
        self.board = tmp_path / "prod"
        (self.board / "records").mkdir(parents=True)

    @pytest.mark.parametrize(
        ("env_yaml", "stale", "reason"),
        [
            (True, False, None),
            (True, True, None),
            (False, False, "prod has no env.yaml"),
        ],
        ids=["env.yaml present", "env.yaml present beside a stale DISABLED", "env.yaml absent"],
    )
    def test_a_board_is_closed_only_by_a_missing_env_yaml(self, env_yaml, stale, reason):
        if env_yaml:
            (self.board / "env.yaml").write_text("targets: {}\n")
        if stale:
            (self.board / "records" / "DISABLED").write_text("2026-11-13T00:00:00+00:00\nboom\n")

        closed = bench_state.closed(self.board)

        assert closed == reason, f"the board is closed for {reason!r}, not {closed!r}"
