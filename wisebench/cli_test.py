"""`main`: each subcommand's arguments and exit code, and the state folder every one needs."""

import argparse
import inspect
import subprocess
from unittest import mock

import pytest
from helpers import A_SHA, settings_file

from wisebench import cli
from wisebench.lab import bench_run, candidate, config
from wisebench.tui import status

ARGV_BY_SUBCOMMAND = {
    "test": ["test", "HEAD", "--board", "bench"],
    "run": ["run"],
    "status": ["status", "--watch"],
    "exec": ["exec", "build", "--", "true"],
}
SUBCOMMANDS = next(
    action
    for action in cli.build_parser()._actions
    if isinstance(action, argparse._SubParsersAction)
).choices


class CliCase:
    """The test's own state folder, `LG_ENV` unset, and what each subcommand starts recorded.

    `bench run`'s tick returns None, `bench test`'s start a job's name and `A_SHA`, `bench exec`
    status 0, and `bench status`'s watch 7.
    """

    @pytest.fixture(autouse=True)
    def _cli(self, bench_clone, monkeypatch, capsys):
        self.root, self.monkeypatch, self.capsys = bench_clone.root, monkeypatch, capsys
        monkeypatch.delenv("LG_ENV", raising=False)
        self.tick = self.record(bench_run, "tick", None)
        self.start = self.record(bench_run, "start_by_hand", ("hand-b-5585caf", A_SHA))
        self.exec = self.record(bench_run, "exec_command", 0)
        self.watch = self.record(status, "watch", 7)

    def record(self, module, name, answer):
        """Replace `module.name` with a recorder answering `answer`; the recorder."""
        recorder = mock.create_autospec(getattr(module, name), return_value=answer)
        self.monkeypatch.setattr(module, name, recorder)
        return recorder

    def started(self):
        """The subcommands whose work was started."""
        started = {"run": self.tick, "test": self.start, "exec": self.exec, "status": self.watch}
        return [name for name, recorder in started.items() if recorder.called]


class TestTheTick(CliCase):
    """README "Commands", `bench run`: the tick's exit code; the tick itself is a recorder."""

    def test_a_clean_cycle_exits_0(self):
        ticked = cli.main(["run"])

        assert ticked == 0, f"a clean tick exits 0, not {ticked}"
        calls = self.tick.call_args_list
        assert calls == [mock.call(self.root)], f"one tick of the state folder: {calls}"

    def test_a_cycle_that_raises_exits_2_saying_why(self):
        self.tick.side_effect = candidate.BenchFailure("precondition exited 9")

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick that raises exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: precondition exited 9"), f"it says why: {err!r}"


class TestTheTestCommand(CliCase):
    """README "Commands", `bench test`: each option reaches the start of the job.

    A ref that does not resolve is refused.
    """

    def test_each_option_reaches_the_start_and_the_started_line_is_printed(self):
        argv = ["test", "--board", "b", "-C", "d", "--set", "s", "--skip-build", "ref", "--", "a"]

        exited = cli.main(argv)

        assert exited == 0, f"bench test exits 0 having started the job, not {exited}"
        call = self.start.call_args
        given = inspect.signature(bench_run.start_by_hand).bind(*call.args, **call.kwargs).arguments
        assert given == {
            "root": self.root,
            "board": "b",
            "ref": "ref",
            "source": "d",
            "set_name": "s",
            "skip_build": True,
            "pytest_args": ["a"],
        }, f"each option reaches the start of the job: {given}"
        out = self.capsys.readouterr().out
        assert out == f"started hand-b-5585caf {A_SHA}\n", f"the started line: {out!r}"

    @pytest.mark.parametrize(
        ("raised", "says"),
        [
            (
                subprocess.CalledProcessError(128, ["git", "rev-parse"]),
                "BENCH ERROR: no-such-ref does not resolve to a commit\n",
            ),
            (
                candidate.BenchFailure("git fetch: fatal: could not read from remote repository"),
                "BENCH ERROR: git fetch: fatal: could not read from remote repository\n",
            ),
        ],
        ids=["the ref does not resolve", "the fetch fails"],
    )
    def test_a_job_that_cannot_be_started_exits_2_saying_why_and_nothing_is_started(
        self, raised, says
    ):
        self.start.side_effect = raised

        exited = cli.main(["test", "--board", "b", "no-such-ref"])

        assert exited == 2, f"bench test refuses with exit 2, not {exited}"
        captured = self.capsys.readouterr()
        assert captured.err == says, f"the one refusal line is {says!r}: {captured.err!r}"
        assert captured.out == "", f"nothing is said started: {captured.out!r}"


class TestTheStatusCommand(CliCase):
    """README "Commands", `bench status --watch`: the watch of the state folder, and only it."""

    def test_watch_watches_the_state_folder_without_lg_env_and_exits_with_its_code(self):
        exited = cli.main(["status", "--watch"])

        assert exited == 7, f"bench status --watch exits with the watch's 7, not {exited}"
        calls = self.watch.call_args_list
        assert calls == [mock.call(self.root)], f"one watch of the state folder: {calls}"

    def test_status_without_watch_is_an_argument_error_naming_watch(self):
        with pytest.raises(SystemExit) as raised:
            cli.main(["status"])

        assert raised.value.code == 2, f"an argument error exits 2, not {raised.value.code}"
        err = self.capsys.readouterr().err
        assert "--watch" in err, f"it names --watch: {err!r}"
        assert "invalid choice" not in err, f"it is not an unknown subcommand: {err!r}"
        assert self.started() == [], f"nothing is started: {self.started()}"


class TestTheStateFolderKey(CliCase):
    """README "What a layer provides", `[state] folder`: read after argparse, before any start.

    `config.state_folder` owns which settings are refused and what the refusal says; each
    subcommand's own fact is that the refusal ends it before its work starts.
    """

    def test_the_argv_table_has_one_row_per_subcommand_of_the_parser(self):
        rows, parsed = set(ARGV_BY_SUBCOMMAND), set(SUBCOMMANDS)

        assert rows == parsed, f"ARGV_BY_SUBCOMMAND has rows {rows}, the parser {parsed}"

    @pytest.mark.parametrize("argv", ARGV_BY_SUBCOMMAND.values(), ids=ARGV_BY_SUBCOMMAND.keys())
    def test_a_refused_state_folder_ends_each_subcommand_with_exit_2_before_it_starts(self, argv):
        settings_file().write_text("")
        with pytest.raises(ValueError) as refused:
            config.state_folder()

        exited = cli.main(argv)

        assert exited == 2, f"{argv} exits {exited}, not 2"
        err = self.capsys.readouterr().err
        says = f"BENCH ERROR: {refused.value}\n"
        assert err == says, f"the refusal is the one line {says!r}: {err!r}"
        assert self.started() == [], f"nothing is started: {self.started()}"

    def test_help_exits_0_without_the_key(self):
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["--help"])

        assert raised.value.code == 0, f"--help exits 0, not {raised.value.code}"

    def test_an_argument_error_exits_2_through_argparse_without_the_key(self):
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["status"])

        assert raised.value.code == 2, f"argparse exits 2, not {raised.value.code}"
        err = self.capsys.readouterr().err
        assert "BENCH ERROR" not in err, f"the usage error is argparse's: {err!r}"
