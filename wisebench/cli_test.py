"""`main`: each subcommand's arguments and exit code, and the state folder every one needs."""

import argparse
import inspect
import runpy
import subprocess
import sys
from types import ModuleType, SimpleNamespace
from unittest import mock

import pytest

from tests.helpers import A_SHA, settings_file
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
    action for action in cli.build_parser()._actions if isinstance(action, argparse._SubParsersAction)
).choices


class CliCase:
    """The test's own state folder, `LG_ENV` unset, and what each subcommand starts recorded.

    `bench run`'s tick returns None, `bench test`'s start a job's name and `A_SHA`, `bench exec`
    status 0, and `bench status`'s watch 7.
    """

    @pytest.fixture(autouse=True)
    def _cli(
        self, bench_clone: SimpleNamespace, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
    ) -> None:
        """Hold the state folder, unset `LG_ENV` and record each subcommand's work.

        Args:
            bench_clone: The mock state folder and settings file.
            monkeypatch: pytest's monkeypatch fixture.
            capsys: pytest's output capture.
        """
        self.root, self.monkeypatch, self.capsys = bench_clone.root, monkeypatch, capsys
        monkeypatch.delenv("LG_ENV", raising=False)
        self.tick = self.record(bench_run, "tick", None)
        self.start = self.record(bench_run, "start_by_hand", ("hand-b-5585caf", A_SHA))
        self.exec = self.record(bench_run, "exec_command", 0)
        self.watch = self.record(status, "watch", 7)

    def record(self, module: ModuleType, name: str, answer: object) -> mock.MagicMock:
        """Replace `module.name` with a recorder answering `answer`; the recorder.

        Args:
            module: The module holding the function.
            name: The function's name in the module.
            answer: What the recorder returns.

        Returns:
            The recorder.
        """
        recorder = mock.create_autospec(getattr(module, name), return_value=answer)
        self.monkeypatch.setattr(module, name, recorder)
        return recorder

    def started(self) -> list[str]:
        """The subcommands whose work was started.

        Returns:
            The names of the subcommands whose recorder was called.
        """
        started = {"run": self.tick, "test": self.start, "exec": self.exec, "status": self.watch}
        return [name for name, recorder in started.items() if recorder.called]


class TestTheTick(CliCase):
    """README "Commands", `bench run`: the tick's exit code; the tick itself is a recorder."""

    def test_a_clean_cycle_exits_0(self) -> None:
        """A tick that finishes cleanly exits 0, after one tick of the state folder."""
        ticked = cli.main(["run"])

        assert ticked == 0, f"a clean tick exits 0, not {ticked}"
        calls = self.tick.call_args_list
        assert calls == [mock.call(self.root)], f"one tick of the state folder: {calls}"

    def test_a_cycle_that_raises_exits_2_saying_why(self) -> None:
        """A tick that raises exits 2 and says why."""
        self.tick.side_effect = candidate.BenchFailureError("precondition exited 9")

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick that raises exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: precondition exited 9"), f"it says why: {err!r}"


class TestTheTestCommand(CliCase):
    """README "Commands", `bench test`: each option reaches the start of the job.

    A ref that does not resolve is refused.
    """

    def test_each_option_reaches_the_start_and_the_started_line_is_printed(self) -> None:
        """Each `bench test` option reaches the start of the job, and the started line is printed."""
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
                candidate.BenchFailureError("git fetch: fatal: could not read from remote repository"),
                "BENCH ERROR: git fetch: fatal: could not read from remote repository\n",
            ),
        ],
        ids=["the ref does not resolve", "the fetch fails"],
    )
    def test_a_job_that_cannot_be_started_exits_2_saying_why_and_nothing_is_started(
        self, raised: Exception, says: str
    ) -> None:
        """A job that cannot be started exits 2 saying why, and says nothing is started.

        Args:
            raised: What the start raises.
            says: The refusal line expected on stderr.
        """
        self.start.side_effect = raised

        exited = cli.main(["test", "--board", "b", "no-such-ref"])

        assert exited == 2, f"bench test refuses with exit 2, not {exited}"
        captured = self.capsys.readouterr()
        assert captured.err == says, f"the one refusal line is {says!r}: {captured.err!r}"
        assert captured.out == "", f"nothing is said started: {captured.out!r}"


class TestTheExecCommand(CliCase):
    """README "Commands", `bench exec`: the place and the command after `--` reach the exec.

    The exec's status is the exit code; a refusal is exit 2 saying why.
    """

    def test_the_place_and_the_command_reach_the_exec_and_its_status_is_the_exit_code(self) -> None:
        """The place and the command after `--` reach the exec, whose status is the exit code."""
        self.exec.return_value = 5

        exited = cli.main(["exec", "zero", "--", "make", "-j2"])

        assert exited == 5, f"bench exec exits with the command's 5, not {exited}"
        calls = self.exec.call_args_list
        assert calls == [mock.call(self.root, "zero", ["make", "-j2"])], f"the place and the command: {calls}"

    def test_an_exec_that_raises_exits_2_saying_why(self) -> None:
        """An exec that is refused exits 2 and says why."""
        self.exec.side_effect = RuntimeError("nowhere is neither build nor a board with an env.yaml")

        exited = cli.main(["exec", "nowhere", "--", "true"])

        assert exited == 2, f"a refused exec exits 2, not {exited}"
        err = self.capsys.readouterr().err
        says = "BENCH ERROR: nowhere is neither build nor a board with an env.yaml\n"
        assert err == says, f"the one refusal line is {says!r}: {err!r}"


class TestRunAsAProgram(CliCase):
    """README "Commands": `python -m wisebench.cli` exits with the code `main` returns."""

    def test_the_exit_code_of_the_program_is_the_code_main_returns(self) -> None:
        """Run as a program, `status --watch` exits with the watch's code."""
        self.monkeypatch.setattr(sys, "argv", ["bench", "status", "--watch"])

        with pytest.raises(SystemExit) as raised:
            runpy.run_path(inspect.getfile(cli), run_name="__main__")

        assert raised.value.code == 7, f"the program exits with the watch's 7, not {raised.value.code}"
        calls = self.watch.call_args_list
        assert calls == [mock.call(self.root)], f"one watch of the state folder: {calls}"


class TestTheStatusCommand(CliCase):
    """README "Commands", `bench status --watch`: the watch of the state folder, and only it."""

    def test_watch_watches_the_state_folder_without_lg_env_and_exits_with_its_code(self) -> None:
        """`status --watch` watches the state folder and exits with the watch's code."""
        exited = cli.main(["status", "--watch"])

        assert exited == 7, f"bench status --watch exits with the watch's 7, not {exited}"
        calls = self.watch.call_args_list
        assert calls == [mock.call(self.root)], f"one watch of the state folder: {calls}"

    def test_status_without_watch_is_an_argument_error_naming_watch(self) -> None:
        """`status` without `--watch` is an argument error naming `--watch`, and starts nothing."""
        with pytest.raises(SystemExit) as raised:
            cli.main(["status"])

        assert raised.value.code == 2, f"an argument error exits 2, not {raised.value.code}"
        err = self.capsys.readouterr().err
        assert "--watch" in err, f"it names --watch: {err!r}"
        assert "invalid choice" not in err, f"it is not an unknown subcommand: {err!r}"
        started = self.started()
        assert started == [], f"nothing is started: {started}"


class TestTheStateFolderKey(CliCase):
    """README "What a layer provides", `[state] folder`: read after argparse, before any start.

    `config.state_folder` owns which settings are refused and what the refusal says; each
    subcommand's own fact is that the refusal ends it before its work starts.
    """

    @pytest.mark.parametrize("subcommand", SUBCOMMANDS)
    def test_a_refused_state_folder_ends_each_subcommand_with_exit_2_before_it_starts(self, subcommand: str) -> None:
        """A refused state folder ends each subcommand with exit 2 before its work starts.

        Args:
            subcommand: The subcommand under test.
        """
        argv = ARGV_BY_SUBCOMMAND.get(subcommand)
        settings_file().write_text("")
        with pytest.raises(ValueError) as refused:
            config.state_folder()
        assert argv is not None, f"ARGV_BY_SUBCOMMAND has no argv for `bench {subcommand}`"

        exited = cli.main(argv)

        assert exited == 2, f"{argv} exits {exited}, not 2"
        err = self.capsys.readouterr().err
        says = f"BENCH ERROR: {refused.value}\n"
        assert err == says, f"the refusal is the one line {says!r}: {err!r}"
        started = self.started()
        assert started == [], f"nothing is started: {started}"

    def test_help_exits_0_without_the_key(self) -> None:
        """`--help` exits 0 without the state folder key."""
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["--help"])

        assert raised.value.code == 0, f"--help exits 0, not {raised.value.code}"

    def test_an_argument_error_exits_2_through_argparse_without_the_key(self) -> None:
        """An argument error exits 2 through argparse without the state folder key."""
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["status"])

        assert raised.value.code == 2, f"argparse exits 2, not {raised.value.code}"
        err = self.capsys.readouterr().err
        assert "BENCH ERROR" not in err, f"the usage error is argparse's: {err!r}"
