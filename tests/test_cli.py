"""`main`'s exit-code mapping for the CI tick and `bench status`, and the state folder it needs."""

import argparse
import contextlib
from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace
from typing import Any, NoReturn

import pytest
from bench_host import MACHINE, BenchHost, Coordinator, GitHub, ToyLayer, ToyWorld
from helpers import add_settings, run_unit_settings, settings_file

from wisebench import cli
from wisebench.lab import bench_test, check


class TestTheTick:
    """The tick's exit code, over one CI board, `zero`, held by someone else; GitHub faked."""

    @pytest.fixture(autouse=True)
    def _bench(
        self,
        bench_clone: SimpleNamespace,
        coordinator: Coordinator,
        tmp_path: Path,
        monkeypatch: pytest.MonkeyPatch,
        toy_world: ToyWorld,
        capsys: pytest.CaptureFixture[str],
    ) -> Iterator[None]:
        """Hold the CI place, lay out the toy bench and fake GitHub; kill the bench's jobs at teardown.

        Args:
            bench_clone: The fake state folder.
            coordinator: The real coordinator the places are made on.
            tmp_path: The test's own temporary directory.
            monkeypatch: Restores the environment and `Check` at teardown.
            toy_world: The session's world.
            capsys: Captures what `main` prints.

        Yields:
            None: While the bench is set up; its jobs are killed at teardown.
        """
        self.monkeypatch, self.capsys = monkeypatch, capsys
        coordinator.create_place("build")
        coordinator.create_place("zero", machine=MACHINE, ci="yes")
        coordinator.hold("zero")
        layer = ToyLayer(tmp_path / "layer", toy_world)
        self.sha = layer.sha
        bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, toy_world)
        bench.add_builder(layer)
        bench.add_board("zero", layer)
        bench.image(layer.sha).mkdir(parents=True)
        key = tmp_path / "app.pem"
        key.write_text("not-a-real-key")
        add_settings(f'[github]\nrepo = "acme/layer"\napp_id = 7\nprivate_key = "{key}"\ncheck = "bench"\n')
        self.github = GitHub(monkeypatch)
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(bench.kill_jobs)
            yield

    def test_main_run_returns_0_on_a_clean_cycle(self) -> None:
        """`main` returns 0 on a clean bench run cycle."""
        add_settings(run_unit_settings())

        ticked = cli.main(["run"])

        assert ticked == 0, f"a clean tick exits 0, not {ticked}"

    def test_main_run_returns_2_on_any_exception(self) -> None:
        """`main` returns 2 when a bench run cycle raises, naming why."""
        add_settings(run_unit_settings())

        def merge_queue(self: check.Check) -> NoReturn:
            """Fail as a merge queue read that hit a bench fault would.

            Args:
                self: The `Check`.

            Raises:
                bench_test.BenchFailure: Always.
            """
            raise bench_test.BenchFailure("precondition exited 9")

        self.monkeypatch.setattr(check.Check, "merge_queue", merge_queue)

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick that raises exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: precondition exited 9"), f"it says why: {err!r}"

    def test_main_run_returns_2_when_the_settings_have_no_run_table(self) -> None:
        """`main` returns 2 for bench run when the bench's settings have no [run] table."""
        self.github.entries = [{"pr": 1, "title": "t", "sha": self.sha}]

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick with no [run] unit exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert "[run] unit" in err, f"it names the missing [run] unit: {err!r}"


@pytest.fixture
def watched(monkeypatch: pytest.MonkeyPatch) -> list[tuple[tuple[Any, ...], dict[str, Any]]]:
    """Record `status.watch`'s calls, return 7 from it, and unset `LG_ENV`.

    Args:
        monkeypatch: Restores `status.watch` and `LG_ENV` at teardown.

    Returns:
        The `(args, kwargs)` of each call.
    """
    from wisebench.tui import status

    calls: list[tuple[tuple[Any, ...], dict[str, Any]]] = []

    def fake(*args: Any, **kwargs: Any) -> int:
        """Record the call; return 7.

        Args:
            *args: The call's positional arguments.
            **kwargs: The call's keyword arguments.

        Returns:
            7.
        """
        calls.append((args, kwargs))
        return 7

    monkeypatch.delenv("LG_ENV", raising=False)
    monkeypatch.setattr(status, "watch", fake)
    return calls


def test_main_status_watch_reaches_the_watch_loop_without_lg_env(
    watched: list[tuple[tuple[Any, ...], dict[str, Any]]], bench_clone: SimpleNamespace
) -> None:
    """`bench status --watch` skips `LG_ENV`, watches the state folder and returns its code.

    Args:
        watched: The recorded `status.watch` calls.
        bench_clone: The fake state folder.
    """
    assert cli.main(["status", "--watch"]) == 7
    assert watched == [((bench_clone.root,), {})]


def test_main_status_without_watch_exits_2_asking_for_it(
    watched: list[tuple[tuple[Any, ...], dict[str, Any]]], capsys: pytest.CaptureFixture[str]
) -> None:
    """`bench status` alone is an argument error that names `--watch`.

    Args:
        watched: The recorded `status.watch` calls.
        capsys: Captures what `main` prints.
    """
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


def test_the_argv_table_covers_every_subcommand_of_the_parser() -> None:
    """A new subcommand fails here until the table below it covers it."""
    parser = cli.build_parser()
    subcommands = next(action for action in parser._actions if isinstance(action, argparse._SubParsersAction)).choices

    assert set(subcommands) == set(ARGV_BY_SUBCOMMAND), (
        f"parser subcommands {sorted(subcommands)}, argv table {sorted(ARGV_BY_SUBCOMMAND)}"
    )


class TestTheStateFolderKey:
    """`main` reads the `[state] folder` key after argparse and before any subcommand starts."""

    @pytest.fixture(autouse=True)
    def _cli(self, watched: list[tuple[tuple[Any, ...], dict[str, Any]]], capsys: pytest.CaptureFixture[str]) -> None:
        """Keep the recorded watch calls and the capture.

        Args:
            watched: The recorded `status.watch` calls.
            capsys: Captures what `main` prints.
        """
        self.watched, self.capsys = watched, capsys

    @pytest.mark.parametrize("settings", BAD_STATE_SETTINGS.values(), ids=BAD_STATE_SETTINGS.keys())
    @pytest.mark.parametrize("argv", ARGV_BY_SUBCOMMAND.values(), ids=ARGV_BY_SUBCOMMAND.keys())
    def test_every_subcommand_exits_2_naming_the_key_and_file_when_the_folder_is_unusable(
        self, argv: list[str], settings: str
    ) -> None:
        """The state folder key is absent or relative: exit 2, nothing started.

        Args:
            argv: A subcommand's arguments.
            settings: The settings file's text.
        """
        settings_file().write_text(settings)

        exited = cli.main(argv)

        err = self.capsys.readouterr().err
        assert exited == 2, f"{argv} exits {exited}, not 2"
        assert err.startswith("BENCH ERROR:"), f"stderr starts with BENCH ERROR: {err!r}"
        assert "[state] folder" in err, f"it names the key: {err!r}"
        assert str(settings_file()) in err, f"it names the settings file: {err!r}"
        assert self.watched == [], "the watch loop never started"

    @pytest.mark.parametrize("argv", ARGV_BY_SUBCOMMAND.values(), ids=ARGV_BY_SUBCOMMAND.keys())
    def test_every_subcommand_exits_2_when_there_is_no_settings_file(self, argv: list[str]) -> None:
        """No settings file at all is the same refusal.

        Args:
            argv: A subcommand's arguments.
        """
        settings_file().unlink()

        exited = cli.main(argv)

        err = self.capsys.readouterr().err
        assert exited == 2, f"{argv} exits {exited}, not 2"
        assert "[state] folder" in err, f"it names the key: {err!r}"
        assert str(settings_file()) in err, f"it names the settings file: {err!r}"

    def test_help_exits_0_without_the_key(self) -> None:
        """`argparse` runs before the key is read, so `--help` needs no settings."""
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["--help"])

        assert raised.value.code == 0

    def test_an_argument_error_exits_2_through_argparse_without_the_key(self) -> None:
        """A usage error is argparse's, not a `BENCH ERROR`, whether or not the key is set."""
        settings_file().write_text("")

        with pytest.raises(SystemExit) as raised:
            cli.main(["status"])

        assert raised.value.code == 2
        assert "BENCH ERROR" not in self.capsys.readouterr().err
