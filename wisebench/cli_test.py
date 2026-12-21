"""`main`: each subcommand's arguments and exit code, and the state folder every one needs."""

import argparse
import inspect
import subprocess
from unittest import mock

import pytest
from helpers import A_SHA, settings_file

from wisebench import cli
from wisebench.lab import bench_run, candidate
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
ARGV = {name: ARGV_BY_SUBCOMMAND[name] for name in SUBCOMMANDS}
BAD_STATE_SETTINGS = {
    "no key": "",
    "relative path": '[state]\nfolder = "relative/state"\n',
}


class CliCase:
    """The test's own state folder, `LG_ENV` unset, and `status.watch` recorded, returning 7."""

    @pytest.fixture(autouse=True)
    def _cli(self, bench_clone, monkeypatch, capsys):
        self.root, self.monkeypatch, self.capsys = bench_clone.root, monkeypatch, capsys
        monkeypatch.delenv("LG_ENV", raising=False)
        self.watch = mock.create_autospec(status.watch, return_value=7)
        monkeypatch.setattr(status, "watch", self.watch)


class TestTheTick(CliCase):
    """README "Commands", `bench run`: the tick's exit code; the tick itself is a recorder."""

    @pytest.fixture(autouse=True)
    def _tick(self, _cli):
        self.tick = mock.create_autospec(bench_run.tick, return_value=None)
        self.monkeypatch.setattr(bench_run, "tick", self.tick)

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

    @pytest.fixture(autouse=True)
    def _start(self, _cli):
        self.start = mock.create_autospec(
            bench_run.start_by_hand, return_value=("hand-b-5585caf", A_SHA)
        )
        self.monkeypatch.setattr(bench_run, "start_by_hand", self.start)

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
        assert self.watch.call_args_list == [], (
            f"the watch loop never started: {self.watch.call_args_list}"
        )


class TestTheStateFolderKey(CliCase):
    """README "What a layer provides", `[state] folder`: read after argparse, before any start.

    Every subcommand of the parser is in `ARGV`; one missing from `ARGV_BY_SUBCOMMAND` stops
    collection with a `KeyError`.
    """

    @pytest.mark.parametrize("settings", BAD_STATE_SETTINGS.values(), ids=BAD_STATE_SETTINGS.keys())
    @pytest.mark.parametrize("argv", ARGV.values(), ids=ARGV.keys())
    def test_every_subcommand_exits_2_naming_the_key_and_file_when_the_folder_is_unusable(
        self, argv, settings
    ):
        settings_file().write_text(settings)

        exited = cli.main(argv)

        err = self.capsys.readouterr().err
        assert exited == 2, f"{argv} exits {exited}, not 2"
        assert err.startswith("BENCH ERROR:"), f"stderr starts with BENCH ERROR: {err!r}"
        assert "[state] folder" in err, f"it names the key: {err!r}"
        assert str(settings_file()) in err, f"it names the settings file: {err!r}"
        assert self.watch.call_args_list == [], (
            f"the watch loop never started: {self.watch.call_args_list}"
        )

    @pytest.mark.parametrize("argv", ARGV.values(), ids=ARGV.keys())
    def test_every_subcommand_exits_2_when_there_is_no_settings_file(self, argv):
        settings_file().unlink()

        exited = cli.main(argv)

        err = self.capsys.readouterr().err
        assert exited == 2, f"{argv} exits {exited}, not 2"
        assert "[state] folder" in err, f"it names the key: {err!r}"
        assert str(settings_file()) in err, f"it names the settings file: {err!r}"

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
