"""`main`'s exit-code mapping, against autospecs of `BenchTest` and `BenchRun`."""

import os
import re
import signal
from unittest.mock import ANY, create_autospec

import pytest
from helpers import (
    BOARD,
    GITHUB_SETTINGS,
    FakePlace,
    add_settings,
    head_sha,
    stop_argv,
    stub_fetch,
    stub_merge_queue,
    write_bench_toml,
)

from wisebench import bench_run, bench_test, cli, queue
from wisebench.check import Check

BOARD_ARGS = ["--board", BOARD]


def _spy_add(monkeypatch, result=(7, "deadbeef", 3)):
    """Replace `Queue.add` with an autospec returning `result`; return it."""
    add = create_autospec(queue.Queue.add, return_value=result)
    monkeypatch.setattr(queue.Queue, "add", add)
    return add


def test_main_test_queues_the_run_and_prints_id_sha_and_place(monkeypatch, capsys):
    """`bench test` hands Queue.add its ref, set, skip-build flag and pytest args, then returns."""
    add = _spy_add(monkeypatch)

    assert (
        cli.main(["test", *BOARD_ARGS, "HEAD", "--set", "s1", "--skip-build", "--", "-k", "x"]) == 0
    )

    add.assert_called_once_with(ANY, "HEAD", "s1", True, ["-k", "x"], None)
    assert capsys.readouterr().out.splitlines() == ["queued 7 deadbeef place 3"]


def test_main_test_defaults_to_no_set_no_skip_build_and_no_pytest_args(monkeypatch):
    """`bench test <ref>` alone hands Queue.add set None, skip-build False and no pytest args."""
    add = _spy_add(monkeypatch)
    assert cli.main(["test", *BOARD_ARGS, "HEAD"]) == 0
    add.assert_called_once_with(ANY, "HEAD", None, False, [], None)


@pytest.mark.parametrize("command", [["test", "HEAD"], ["unqueue", "1"], ["run"]])
def test_every_command_that_acts_on_a_board_requires_the_board(command, capsys):
    with pytest.raises(SystemExit) as raised:
        cli.main(command)

    assert raised.value.code == 2
    assert "--board" in capsys.readouterr().err


@pytest.mark.parametrize("command", [["test", "HEAD"], ["unqueue", "1"], ["run"]])
def test_a_name_that_is_not_a_board_exits_2_naming_it_and_acts_on_nothing(command, capsys):
    assert cli.main([command[0], "--board", "nope", *command[1:]]) == 2

    captured = capsys.readouterr()
    assert captured.err.startswith("BENCH ERROR: no board 'nope'")
    assert captured.out == ""


def test_main_test_queues_in_the_boards_own_folder_and_no_other(monkeypatch, capsys, bench_clone):
    """`bench test` queues in `boards/<name>/records/queue.db`, whatever the working directory."""
    other = bench_clone.root / "boards" / "prod"
    (other / "records").mkdir(parents=True)
    stub_merge_queue(monkeypatch, bench_clone.checkout)
    sha = head_sha(bench_clone.checkout)

    assert cli.main(["test", *BOARD_ARGS, "HEAD"]) == 0

    out = capsys.readouterr().out
    assert re.fullmatch(rf"queued \d+ {sha} place 1\n", out)
    assert (bench_clone.records / "queue.db").is_file()
    assert not (other / "records" / "queue.db").exists()
    entries = queue.Queue(bench_clone.checkout, bench_clone.records).entries()
    assert [(entry["ref"], entry["sha"]) for entry in entries] == [("HEAD", sha)]


def test_main_test_queues_for_a_board_whose_env_yaml_is_out(monkeypatch, capsys, bench_clone):
    """Anyone may queue; a board without access is waited on, not refused."""
    (bench_clone.board_dir / "env.yaml").unlink()
    stub_merge_queue(monkeypatch, bench_clone.checkout)

    assert cli.main(["test", *BOARD_ARGS, "HEAD"]) == 0

    assert (bench_clone.records / "queue.db").is_file()


def test_main_test_refuses_a_ref_that_is_not_a_commit(monkeypatch, capsys, bench_clone):
    """An unresolvable ref exits 2 with the named error and queues nothing."""
    stub_merge_queue(monkeypatch, bench_clone.checkout)

    assert cli.main(["test", *BOARD_ARGS, "no-such-ref"]) == 2

    captured = capsys.readouterr()
    assert captured.err.strip() == "BENCH ERROR: no-such-ref does not resolve to a commit"
    assert captured.out == ""
    assert queue.Queue(bench_clone.checkout, bench_clone.records).entries() == []


def test_main_unqueue_removes_a_queued_run(monkeypatch, capsys, bench_clone):
    """`bench unqueue <id>` removes the entry and prints `removed <id>`."""
    stub_merge_queue(monkeypatch, bench_clone.checkout)
    store = queue.Queue(bench_clone.checkout, bench_clone.records)
    entry_id, _, _ = store.add("HEAD", None, False, [])
    other_id, _, _ = store.add("HEAD", None, False, [])

    assert cli.main(["unqueue", *BOARD_ARGS, str(entry_id)]) == 0

    assert capsys.readouterr().out.splitlines() == [f"removed {entry_id}"]
    assert [entry["id"] for entry in store.entries()] == [other_id]


def test_main_unqueue_of_an_id_not_queued_exits_2(monkeypatch, capsys, bench_clone):
    """`bench unqueue <id>` of a run that is not queued exits 2 with the named error."""
    stub_merge_queue(monkeypatch, bench_clone.checkout)

    assert cli.main(["unqueue", *BOARD_ARGS, "99"]) == 2

    captured = capsys.readouterr()
    assert captured.err.strip() == "BENCH ERROR: no queued run 99"
    assert captured.out == ""


def test_main_unqueue_of_a_run_already_taken_exits_2(monkeypatch, capsys, bench_clone):
    """A taken (running) entry cannot be unqueued."""
    stub_fetch(monkeypatch)
    stub_merge_queue(monkeypatch, bench_clone.checkout)
    store = queue.Queue(bench_clone.checkout, bench_clone.records)
    entry_id, _, _ = store.add("HEAD", None, False, [])
    assert store.take()["id"] == entry_id

    assert cli.main(["unqueue", *BOARD_ARGS, str(entry_id)]) == 2
    assert capsys.readouterr().err.strip() == f"BENCH ERROR: no queued run {entry_id}"


def _write_bench_toml(repo):
    write_bench_toml(repo)
    add_settings(GITHUB_SETTINGS)


@pytest.fixture
def made_run(monkeypatch):
    """Replace `BenchRun` and `Place` in `cli` with an autospec and a fake.

    The mock takes the real constructor and `run` signatures, so a test fails when either
    changes.

    Args:
        monkeypatch (pytest.MonkeyPatch): pytest's own monkeypatch fixture.

    Returns:
        unittest.mock.MagicMock: The mocked class; `.return_value.run` is the run.
    """
    mock = create_autospec(bench_run.BenchRun)
    monkeypatch.setattr(cli, "BenchRun", mock)
    monkeypatch.setattr(cli, "Place", FakePlace)
    return mock


def test_main_run_runs_the_boards_checkout_config_records_place_and_env_yaml(made_run, bench_clone):
    """`bench run --board` builds its run from the board's folder, whatever the directory, and
    gives it the board's `env.yaml` as the labgrid env."""
    _write_bench_toml(bench_clone.checkout)
    write_bench_toml(bench_clone.elsewhere)

    assert cli.main(["run", *BOARD_ARGS]) == 0

    ((checkout, config, result_dir, place),) = [call.args for call in made_run.call_args_list]
    assert checkout == bench_clone.checkout
    assert result_dir == bench_clone.records
    assert config.github_check == "bench"
    assert place.name == BOARD
    made_run.return_value.run.assert_called_once_with(str(bench_clone.board_dir / "env.yaml"))


def test_main_run_applies_the_bench_env_over_the_callers_environment(
    made_run, monkeypatch, bench_clone
):
    _write_bench_toml(bench_clone.checkout)
    monkeypatch.setenv("LG_USERNAME", "caller")
    bench_clone.bench_env.write_text('# the timer\'s environment\n\nLG_USERNAME="from-file"\n')

    assert cli.main(["run", *BOARD_ARGS]) == 0

    assert os.environ["LG_USERNAME"] == "from-file"


def test_main_run_of_a_board_without_env_yaml_does_nothing_and_is_not_a_fault(
    made_run, capsys, bench_clone
):
    """No `env.yaml`, no access: nothing is built, held or disabled."""
    _write_bench_toml(bench_clone.checkout)
    (bench_clone.board_dir / "env.yaml").unlink()

    assert cli.main(["run", *BOARD_ARGS]) == 0

    assert "no access" in capsys.readouterr().out
    made_run.assert_not_called()
    assert not (bench_clone.records / "DISABLED").exists()


def test_main_run_returns_2_on_any_exception(made_run, bench_clone):
    """main returns 2 when a bench run cycle raises."""
    _write_bench_toml(bench_clone.checkout)
    made_run.return_value.run.side_effect = bench_test.BenchFailure("precondition exited 9")
    assert cli.main(["run", *BOARD_ARGS]) == 2


def test_main_run_returns_2_when_the_layers_bench_toml_is_missing(bench_clone, capsys):
    """main returns 2 for bench run when the checkout has no bench.toml, settings being whole."""
    add_settings(GITHUB_SETTINGS)
    assert not (bench_clone.checkout / "bench.toml").exists()

    assert cli.main(["run", *BOARD_ARGS]) == 2

    err = capsys.readouterr().err
    assert err.startswith("BENCH ERROR") and "bench.toml" in err


def test_main_run_on_sigterm_writes_disabled_and_stops_the_boards_timer(
    bench_test_class, systemctl, monkeypatch, bench_clone
):
    """main exits 2 on SIGTERM, writing DISABLED and stopping the board's timer."""
    _write_bench_toml(bench_clone.checkout)
    monkeypatch.setattr(cli, "Place", FakePlace)

    queue_class = create_autospec(queue.Queue)
    queue_class.return_value.take.return_value = {
        "kind": "run",
        "pr": 1,
        "title": "t",
        "sha": "deadbeef",
    }
    monkeypatch.setattr(bench_run, "Queue", queue_class)
    monkeypatch.setattr(bench_run, "Check", create_autospec(Check))
    bench_test_class.return_value.run.side_effect = lambda *a, **kw: os.kill(
        os.getpid(), signal.SIGTERM
    )

    assert cli.main(["run", *BOARD_ARGS]) == 2

    disabled = (bench_clone.records / "DISABLED").read_text().splitlines()
    assert "TimeoutStartSec" in disabled[1]
    assert systemctl.calls == [stop_argv(f"bench-run@{BOARD}")]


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
    """`bench status --watch` takes no board, the view switches between them, and returns its code."""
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


def _corrupt_queue_db(bench_clone):
    (bench_clone.records / "queue.db").write_bytes(b"this is not a sqlite database" * 100)


@pytest.mark.parametrize("argv", [["test", "HEAD"], ["unqueue", "1"]], ids=["test", "unqueue"])
def test_main_queue_commands_on_an_unreadable_queue_db_exit_2_with_a_bench_error(
    monkeypatch, capsys, argv, bench_clone
):
    """A fault other than a bad ref ends `bench test`/`unqueue` as BENCH ERROR and exit 2."""
    _corrupt_queue_db(bench_clone)
    stub_merge_queue(monkeypatch, bench_clone.checkout)

    assert cli.main([argv[0], *BOARD_ARGS, *argv[1:]]) == 2

    captured = capsys.readouterr()
    assert captured.err.startswith("BENCH ERROR: ")
    assert "Traceback" not in captured.err
