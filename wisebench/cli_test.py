"""`main`: `bench test`'s options, the exit-code mapping of the CI tick and of `bench status`, and
the state folder every subcommand needs.
"""

import argparse
import inspect
import subprocess
from unittest import mock

import pytest
from helpers import settings_file

from wisebench import cli
from wisebench.lab import bench_run, candidate


class TestTheTick:
    """README "Commands", `bench run`: the tick's exit code; the tick itself is a recorder."""

    @pytest.fixture(autouse=True)
    def _tick(self, bench_clone, monkeypatch, capsys):
        self.root, self.capsys = bench_clone.root, capsys
        self.tick = mock.create_autospec(bench_run.tick, return_value=None)
        monkeypatch.setattr(bench_run, "tick", self.tick)

    def test_main_run_returns_0_on_a_clean_cycle(self):
        """Main returns 0 on a clean bench run cycle."""
        ticked = cli.main(["run"])

        assert ticked == 0, f"a clean tick exits 0, not {ticked}"
        assert self.tick.call_args_list == [mock.call(self.root)], (
            f"one tick of the state folder: {self.tick.call_args_list}"
        )

    def test_main_run_returns_2_on_any_exception(self):
        """Main returns 2 when a bench run cycle raises, naming why."""
        self.tick.side_effect = candidate.BenchFailure("precondition exited 9")

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick that raises exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: precondition exited 9"), f"it says why: {err!r}"


class TestTheTestCommand:
    """README "Commands", `bench test`: each option reaches the start of the job; a ref that does
    not resolve is refused.
    """

    SHA = "5585caf" + "0" * 33

    @pytest.fixture(autouse=True)
    def _start(self, bench_clone, monkeypatch, capsys):
        """`start_by_hand` recorded, starting `hand-b-5585caf` at `SHA`."""
        self.root, self.capsys = bench_clone.root, capsys
        self.start = mock.create_autospec(
            bench_run.start_by_hand, return_value=("hand-b-5585caf", self.SHA)
        )
        monkeypatch.setattr(bench_run, "start_by_hand", self.start)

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
        assert out == f"started hand-b-5585caf {self.SHA}\n", f"the started line: {out!r}"

    def test_a_ref_that_does_not_resolve_exits_2_saying_so(self):
        self.start.side_effect = subprocess.CalledProcessError(128, ["git", "rev-parse"])

        exited = cli.main(["test", "--board", "b", "no-such-ref"])

        assert exited == 2, f"bench test refuses with exit 2, not {exited}"
        captured = self.capsys.readouterr()
        assert captured.err == "BENCH ERROR: no-such-ref does not resolve to a commit\n", (
            f"the refusal names the ref: {captured.err!r}"
        )
        assert captured.out == "", f"nothing is said started: {captured.out!r}"


@pytest.fixture
def watched(monkeypatch):
    """Record `status.watch`'s calls, return 7 from it, and unset `LG_ENV`."""
    from wisebench.tui import status

    calls = []

    def fake(*args, **kwargs):
        calls.append((args, kwargs))
        return 7

    monkeypatch.delenv("LG_ENV", raising=False)
    monkeypatch.setattr(status, "watch", fake)
    return calls


def test_main_status_watch_reaches_the_watch_loop_without_lg_env(watched, bench_clone):
    """`bench status --watch` skips `LG_ENV`, watches the state folder and returns its code."""
    assert cli.main(["status", "--watch"]) == 7
    assert watched == [((bench_clone.root,), {})]


def test_main_status_without_watch_exits_2_asking_for_it(watched, capsys):
    """`bench status` alone is an argument error that names `--watch`."""
    with pytest.raises(SystemExit) as raised:
        cli.main(["status"])
    assert raised.value.code == 2
    err = capsys.readouterr().err
    assert "--watch" in err
    assert "invalid choice" not in err
    assert watched == []


ARGV_BY_SUBCOMMAND = {
    "test": ["test", "HEAD", "--board", "bench"],
    "run": ["run"],
    "status": ["status", "--watch"],
    "exec": ["exec", "build", "--", "true"],
}

BAD_STATE_SETTINGS = {
    "no key": "",
    "relative path": '[state]\nfolder = "relative/state"\n',
}


def test_the_argv_table_covers_every_subcommand_of_the_parser():
    """A new subcommand fails here until the table below it covers it."""
    parser = cli.build_parser()
    subcommands = next(
        action for action in parser._actions if isinstance(action, argparse._SubParsersAction)
    ).choices

    assert set(subcommands) == set(ARGV_BY_SUBCOMMAND), (
        f"parser subcommands {sorted(subcommands)}, argv table {sorted(ARGV_BY_SUBCOMMAND)}"
    )


class TestTheStateFolderKey:
    """README "What a layer provides", `[state] folder`: `main` reads the `[state] folder` key after
    argparse and before any subcommand starts.
    """

    @pytest.fixture(autouse=True)
    def _cli(self, watched, capsys):
        self.watched, self.capsys = watched, capsys

    @pytest.mark.parametrize("settings", BAD_STATE_SETTINGS.values(), ids=BAD_STATE_SETTINGS.keys())
    @pytest.mark.parametrize("argv", ARGV_BY_SUBCOMMAND.values(), ids=ARGV_BY_SUBCOMMAND.keys())
    def test_every_subcommand_exits_2_naming_the_key_and_file_when_the_folder_is_unusable(
        self, argv, settings
    ):
        """The state folder key is absent or relative: exit 2, nothing started."""
        settings_file().write_text(settings)

        exited = cli.main(argv)

        err = self.capsys.readouterr().err
        assert exited == 2, f"{argv} exits {exited}, not 2"
        assert err.startswith("BENCH ERROR:"), f"stderr starts with BENCH ERROR: {err!r}"
        assert "[state] folder" in err, f"it names the key: {err!r}"
        assert str(settings_file()) in err, f"it names the settings file: {err!r}"
        assert self.watched == [], "the watch loop never started"

    @pytest.mark.parametrize("argv", ARGV_BY_SUBCOMMAND.values(), ids=ARGV_BY_SUBCOMMAND.keys())
    def test_every_subcommand_exits_2_when_there_is_no_settings_file(self, argv):
        """No settings file at all is the same refusal."""
        settings_file().unlink()

        exited = cli.main(argv)

        err = self.capsys.readouterr().err
        assert exited == 2, f"{argv} exits {exited}, not 2"
        assert "[state] folder" in err, f"it names the key: {err!r}"
        assert str(settings_file()) in err, f"it names the settings file: {err!r}"

    def test_help_exits_0_without_the_key(self):
        """Argparse runs before the key is read, so `--help` needs no settings."""
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["--help"])

        assert raised.value.code == 0

    def test_an_argument_error_exits_2_through_argparse_without_the_key(self):
        """A usage error is argparse's, not a `BENCH ERROR`, whether or not the key is set."""
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["status"])

        assert raised.value.code == 2
        assert "BENCH ERROR" not in self.capsys.readouterr().err
