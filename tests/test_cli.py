"""`bench`'s commands: which exist, and the argument errors that end them before any work."""

import pytest
from helpers import GITHUB_SETTINGS, add_settings

from wisebench import cli


def test_bench_test_requires_the_board(capsys):
    with pytest.raises(SystemExit) as raised:
        cli.main(["test", "HEAD"])

    assert raised.value.code == 2
    assert "--board" in capsys.readouterr().err


def test_bench_unqueue_is_gone(capsys):
    with pytest.raises(SystemExit) as raised:
        cli.main(["unqueue", "--board", "zero-1", "1"])

    assert raised.value.code == 2
    assert "invalid choice" in capsys.readouterr().err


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
