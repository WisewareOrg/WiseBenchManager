"""`main`'s exit-code mapping, against autospecs of `BenchTest` and `BenchRun`."""

from unittest.mock import create_autospec

import pytest
from helpers import (
    GITHUB_SETTINGS,
    add_settings,
    run_unit_settings,
    write_bench_toml,
)

from wisebench import bench_run, bench_test, cli


def _write_bench_toml(repo):
    write_bench_toml(repo)
    add_settings(GITHUB_SETTINGS)
    add_settings(run_unit_settings())


@pytest.fixture
def made_run(monkeypatch):
    """Set a harmless `LG_ENV` and replace `BenchRun` in `cli` with an autospec.

    The mock takes the real constructor and `run` signatures, so a test fails when either
    changes.

    Args:
        monkeypatch (pytest.MonkeyPatch): pytest's own monkeypatch fixture.

    Returns:
        unittest.mock.MagicMock: The mocked class; `.return_value.run` is the run.
    """
    monkeypatch.setenv("LG_ENV", "unused.yaml")
    mock = create_autospec(bench_run.BenchRun)
    monkeypatch.setattr(cli, "BenchRun", mock)
    return mock


def test_main_run_returns_0_on_a_clean_cycle(made_run, monkeypatch, tmp_path, bench_clone):
    """main returns 0 on a clean bench run cycle."""
    _write_bench_toml(bench_clone.checkout)
    assert cli.main(["run"]) == 0
    made_run.return_value.run.assert_called_once_with("unused.yaml")


def test_main_run_returns_2_on_any_exception(made_run, monkeypatch, tmp_path, bench_clone):
    """main returns 2 when a bench run cycle raises."""
    _write_bench_toml(bench_clone.checkout)
    made_run.return_value.run.side_effect = bench_test.BenchFailure("precondition exited 9")
    assert cli.main(["run"]) == 2


def test_main_run_returns_2_when_the_settings_have_no_run_table(monkeypatch, bench_clone):
    """main returns 2 for bench run when the bench's settings have no [run] table."""
    write_bench_toml(bench_clone.checkout)
    add_settings(GITHUB_SETTINGS)
    monkeypatch.setenv("LG_ENV", "unused.yaml")
    assert cli.main(["run"]) == 2


@pytest.fixture
def watched(monkeypatch):
    """Record `status.watch`'s calls, return 7 from it, and unset `LG_ENV`."""
    from wisebench import status

    calls = []

    def fake(*args, **kwargs):
        calls.append((args, kwargs))
        return 7

    monkeypatch.delenv("LG_ENV", raising=False)
    monkeypatch.setattr(status, "watch", fake)
    return calls


def test_main_status_watch_reaches_the_watch_loop_without_lg_env(watched, bench_clone):
    """`bench status --watch` skips `LG_ENV`, watches the clone's records and returns its code."""
    assert cli.main(["status", "--watch"]) == 7
    assert watched == [((bench_clone.checkout, bench_clone.records), {})]


def test_main_status_without_watch_exits_2_asking_for_it(watched, capsys):
    """`bench status` alone is an argument error that names `--watch`."""
    with pytest.raises(SystemExit) as raised:
        cli.main(["status"])
    assert raised.value.code == 2
    err = capsys.readouterr().err
    assert "--watch" in err
    assert "invalid choice" not in err
    assert watched == []
