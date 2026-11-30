"""`bench`'s commands: which exist, and the argument errors that end them before any work."""

import subprocess

import pytest
from helpers import BOARD, GITHUB_SETTINGS, add_settings, repo_with_one_commit, run_unit_settings

from wisebench import cli


@pytest.fixture
def watched(monkeypatch):
    """Record `status.watch`'s calls and return 7 from it."""
    from wisebench import status

    calls = []

    def fake(*args, **kwargs):
        calls.append((args, kwargs))
        return 7

    monkeypatch.setattr(status, "watch", fake)
    return calls


def test_main_status_watch_reaches_the_watch_loop_and_names_no_board(watched):
    """`bench status --watch` takes no board: the view switches between them."""
    assert cli.main(["status", "--watch"]) == 7
    assert watched == [((), {})]


def test_main_status_without_watch_exits_2_asking_for_it(watched, capsys):
    """`bench status` alone is an argument error that names `--watch`."""
    with pytest.raises(SystemExit) as raised:
        cli.main(["status"])
    assert raised.value.code == 2
    err = capsys.readouterr().err
    assert "--watch" in err
    assert "invalid choice" not in err
    assert watched == []


def test_main_run_returns_2_when_the_settings_have_no_run_table(bench_clone):
    """The CI tick has no unit to name without a `[run]` table in the bench's settings."""
    add_settings(GITHUB_SETTINGS)

    assert cli.main(["run"]) == 2


def test_main_test_refuses_a_ref_that_is_not_a_commit(tmp_path, capsys, bench_clone):
    """An unresolvable ref exits 2 with the named error and starts nothing."""
    origin = tmp_path / "origin"
    origin.mkdir()
    repo_with_one_commit(origin)
    subprocess.run(
        ["git", "clone", "-q", str(origin), str(bench_clone.root / "builder")], check=True
    )

    assert cli.main(["test", "--board", BOARD, "no-such-ref"]) == 2

    captured = capsys.readouterr()
    assert captured.err.strip() == "BENCH ERROR: no-such-ref does not resolve to a commit"
    assert captured.out == ""


def test_main_run_returns_2_when_the_layers_bench_toml_is_missing(bench_clone, capsys):
    """The CI tick exits 2 when the layer has no bench.toml, the settings being whole."""
    add_settings(GITHUB_SETTINGS)
    add_settings(run_unit_settings())

    assert cli.main(["run"]) == 2

    err = capsys.readouterr().err
    assert err.startswith("BENCH ERROR") and "bench.toml" in err
