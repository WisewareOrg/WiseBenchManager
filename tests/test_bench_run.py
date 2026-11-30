"""`BenchRun.run`: `DISABLED`, the merge-queue entry taken, and the posted verdict."""

import inspect
import subprocess
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import ANY, create_autospec

import pytest
from helpers import (
    FakePlace,
    git,
    head_sha,
    marker_lines,
    repo_with_one_commit,
    stop_argv,
    stub_fetch,
    stub_merge_queue,
    write_bench_toml,
    write_lg_env,
    write_suite,
)

from wisebench import bench_run, bench_test
from wisebench.check import Check
from wisebench.config import Config
from wisebench.queue import Queue


def _config():
    return Config(
        hooks={"precondition": "true", "build": "true", "bundle": "true"},
        host_suite="host_suite",
        target_suite="target_suite",
        github_repo="acme/layer",
        github_app_id=1,
        github_private_key="/outside/the/tree/app.pem",
        github_check="bench",
    )


def _make_run(tmp_path, *, board="zero-1", tags=None):
    place = FakePlace(board, tags)
    run = bench_run.BenchRun(tmp_path, _config(), tmp_path / "records", place)
    run.place = place
    return run


def _make_clone_run(bench_clone):
    """A `BenchRun` in the clone's geometry: the records directory is beside the checkout."""
    return bench_run.BenchRun(bench_clone.checkout, _config(), bench_clone.records, FakePlace())


@pytest.fixture
def made(monkeypatch):
    """Point BenchRun at autospecced `Queue` and `Check` classes.

    The mocks take the real constructor and method signatures, so a test fails when either
    changes. A test sets `made.queue.return_value.take.return_value` (or `side_effect`) and
    `made.check.for_machine.return_value.post.side_effect`, and reads the recorded calls.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores the real classes at teardown.

    Returns:
        types.SimpleNamespace: `queue` and `check`, the mocked classes.
    """
    queue_class = create_autospec(Queue)
    queue_class.return_value.take.return_value = None
    check_class = create_autospec(Check)
    check_class.for_machine.return_value = check_class.return_value
    monkeypatch.setattr(bench_run, "Queue", queue_class)
    monkeypatch.setattr(bench_run, "Check", check_class)
    return SimpleNamespace(queue=queue_class, check=check_class)


def _posts(made):
    """The arguments of each `Check.post` call."""
    return [call.args for call in made.check.for_machine.return_value.post.call_args_list]


RUN_DIR = Path("records/20261110T030715Z")
_QUEUE_HEAD = {"kind": "run", "pr": 14, "title": "Add slot check", "sha": "cafef00d"}
_HAND_ENTRY = {
    "kind": "test",
    "id": 3,
    "added": "2026-11-12 09:00:00",
    "ref": "feature/x",
    "sha": "0123abcd",
    "set": "s1",
    "skip_build": True,
    "args": ["-k", "x"],
}


def _run_of(bench_test_class):
    """The mocked `BenchTest.run` of the one instance BenchRun built."""
    return bench_test_class.return_value.run


def _post_of(bench_test_class):
    """The `post` callable BenchRun handed to `BenchTest.run`."""
    return _run_of(bench_test_class).call_args.kwargs["post"]


def _run_posting(outcome):
    """A `BenchTest.run` side effect that calls `post(outcome)`, as the real one does."""

    def run(lg_env, pytest_args, post=None):
        post(outcome, RUN_DIR)

    return run


def _assert_bench_failure_path(tmp_path, systemctl, run_unit, reason_substring):
    """Common assertions for the bench-failure path: `DISABLED` written (two lines, the second
    the reason's first line), the configured unit's timer stopped, once."""
    disabled = (tmp_path / "records" / "DISABLED").read_text().splitlines()
    assert len(disabled) == 2
    assert reason_substring in disabled[1]
    assert "\n" not in disabled[1]
    assert systemctl.calls == [stop_argv(run_unit)]


def test_run_exits_quietly_when_no_job_is_queued(
    made, bench_test_class, systemctl, monkeypatch, tmp_path, capsys
):
    """run exits quietly when the queue has no job, and creates no run directory."""
    made.queue.return_value.take.return_value = None
    run = _make_run(tmp_path)
    run.run("env.yaml")
    assert "no job" in capsys.readouterr().out
    bench_test_class.assert_not_called()
    assert not (tmp_path / "records").exists()


def test_run_refuses_while_disabled_exists(
    made, bench_test_class, systemctl, monkeypatch, tmp_path, capsys
):
    """run refuses while DISABLED exists."""
    (tmp_path / "records").mkdir()
    (tmp_path / "records" / "DISABLED").write_text("2026-10-12T00:00:00+00:00\nbench failure\n")
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    run = _make_run(tmp_path)
    run.run("env.yaml")
    assert "disabled" in capsys.readouterr().out
    bench_test_class.assert_not_called()


def test_run_tests_the_merge_entrys_sha_then_posts_success(
    made, bench_test_class, systemctl, monkeypatch, bench_clone
):
    """run tests the merge entry's sha, then posts success naming the run's record folder.

    The summary is the records directory's name and the run's stamp, not an absolute path.
    """
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    run = _make_clone_run(bench_clone)
    run.run("env.yaml")

    assert systemctl.calls == []
    bench_test_class.assert_called_once_with(
        bench_clone.checkout,
        "cafef00d",
        None,
        kind="run",
        pr=14,
        result_dir=bench_clone.records,
        place=ANY,
        machine="raspberrypi0-wifi",
    )
    _run_of(bench_test_class).assert_called_once_with("env.yaml", [], post=ANY)
    assert _posts(made) == []
    _post_of(bench_test_class)(None, RUN_DIR)
    assert _posts(made) == [("cafef00d", "success", "PASS", "records/20261110T030715Z")]


def test_run_posts_failure_on_a_candidate_failure_and_does_not_raise(
    made, bench_test_class, systemctl, monkeypatch, bench_clone
):
    """run posts failure on a candidate failure, without raising or disabling the timer."""
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _run_of(bench_test_class).side_effect = bench_test.CandidateFailure(
        "target_suite failed\nextra detail"
    )
    run = _make_clone_run(bench_clone)
    run.run("env.yaml")
    _post_of(bench_test_class)(
        bench_test.CandidateFailure("target_suite failed\nextra detail"), RUN_DIR
    )

    assert systemctl.calls == []
    assert _posts(made) == [
        ("cafef00d", "failure", "target_suite failed", "records/20261110T030715Z")
    ]


def test_run_on_a_bench_failure_writes_disabled_stops_the_timer_and_reraises(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """run on a BenchFailure writes DISABLED, stops the timer, and reraises."""
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _run_of(bench_test_class).side_effect = bench_test.BenchFailure("precondition exited 9")
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(bench_test.BenchFailure, match="precondition exited 9"):
        run.run("env.yaml")

    assert _posts(made) == [], "nothing is posted"
    _assert_bench_failure_path(tmp_path, systemctl, "bench-run@scratch", "precondition exited 9")


def test_run_on_a_failed_merge_queue_read_writes_disabled_and_stops_the_timer(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """run on a failed merge-queue read writes DISABLED and stops the timer."""
    made.queue.return_value.take.side_effect = RuntimeError("graphql down")
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(RuntimeError, match="graphql down"):
        run.run("env.yaml")

    assert _posts(made) == [], "nothing is posted"
    _assert_bench_failure_path(tmp_path, systemctl, "bench-run@scratch", "graphql down")
    bench_test_class.assert_not_called()


def test_run_on_check_construction_failing_writes_disabled_and_stops_the_timer(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """run on Check construction failing writes DISABLED and stops the timer."""
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    made.check.for_machine.side_effect = OSError("private key path does not exist")
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(OSError, match="private key"):
        run.run("env.yaml")

    assert _posts(made) == [], "nothing is posted"
    _assert_bench_failure_path(tmp_path, systemctl, "bench-run@scratch", "private key")
    bench_test_class.assert_not_called()


def test_run_on_post_failing_after_a_candidate_failure_writes_disabled_and_stops_the_timer(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """run on Check.post failing after a candidate failure writes DISABLED, stops the timer."""
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _run_of(bench_test_class).side_effect = _run_posting(
        bench_test.CandidateFailure("target_suite failed")
    )
    made.check.for_machine.return_value.post.side_effect = RuntimeError("github is down")
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(RuntimeError, match="github is down"):
        run.run("env.yaml")

    _assert_bench_failure_path(tmp_path, systemctl, "bench-run@scratch", "github is down")


def test_run_on_post_failing_after_a_pass_writes_disabled_and_stops_the_timer(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """run on Check.post failing after a pass writes DISABLED and stops the timer."""
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _run_of(bench_test_class).side_effect = _run_posting(None)
    made.check.for_machine.return_value.post.side_effect = RuntimeError("github is down")
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(RuntimeError, match="github is down"):
        run.run("env.yaml")

    _assert_bench_failure_path(tmp_path, systemctl, "bench-run@scratch", "github is down")


def test_run_disabled_reason_is_only_the_exceptions_first_line(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """DISABLED's reason is only the exception's first line."""
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _run_of(bench_test_class).side_effect = bench_test.BenchFailure(
        "first line\nsecond line\nthird line"
    )
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(bench_test.BenchFailure):
        run.run("env.yaml")

    disabled = (tmp_path / "records" / "DISABLED").read_text().splitlines()
    assert len(disabled) == 2
    assert disabled[1] == "first line"
    assert systemctl.calls == [stop_argv("bench-run@scratch")]


def test_run_prints_a_failing_systemctl_stop_but_still_reraises(
    made, bench_test_class, systemctl, monkeypatch, tmp_path, capsys
):
    """A failing `systemctl stop` is printed as `bench run: systemctl failed: <stderr>`, and the
    original fault is re-raised."""
    systemctl.answer("stop", returncode=1, stderr="Unit scratch-unit.timer not found.\n")
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _run_of(bench_test_class).side_effect = bench_test.BenchFailure("precondition exited 9")
    run = _make_run(tmp_path, board="scratch")

    with pytest.raises(bench_test.BenchFailure, match="precondition exited 9"):
        run.run("env.yaml")

    assert capsys.readouterr().err == (
        "bench run: systemctl failed: Unit scratch-unit.timer not found.\n"
    )
    assert (tmp_path / "records" / "DISABLED").exists()


def test_a_real_candidate_failure_is_posted_once_inside_the_posted_stage_before_run_failed(
    made, systemctl, monkeypatch, tmp_path
):
    """BenchRun on the real BenchTest posts a target-suite failure once, in `stage posted`."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    git(tmp_path, "remote", "add", "origin", str(tmp_path))
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=False)
    lg_env = write_lg_env(tmp_path)
    sha = head_sha(tmp_path)
    made.queue.return_value.take.return_value = {
        "kind": "run",
        "pr": 14,
        "title": "Add slot check",
        "sha": sha,
    }
    seen = []
    made.check.for_machine.return_value.post.side_effect = lambda sha, conclusion, title, summary: (
        seen.append((conclusion, title, marker_lines(tmp_path)))
    )

    _make_run(tmp_path).run(lg_env)

    assert systemctl.calls == []
    assert len(seen) == 1
    conclusion, title, lines_at_post = seen[0]
    assert (conclusion, title) == ("failure", "target_suite failed")
    assert lines_at_post[-1] == "stage posted started"
    final = marker_lines(tmp_path)
    assert final[-3:] == ["stage posted started", "stage posted passed", "run failed"]


def _bound(signature, call, *leading):
    """The arguments of a recorded mock `call` bound to `signature`, defaults applied."""
    bound = signature.bind(*leading, *call.args, **call.kwargs)
    bound.apply_defaults()
    return bound.arguments


def _ctor_args(bench_test_class):
    """The arguments BenchRun constructed `BenchTest` with, by parameter name."""
    signature = inspect.signature(bench_test.BenchTest.__init__)
    return _bound(signature, bench_test_class.call_args, None)


def _run_args(bench_test_class):
    """The arguments BenchRun called `BenchTest.run` with, by parameter name."""
    signature = inspect.signature(bench_test.BenchTest.run)
    return _bound(signature, _run_of(bench_test_class).call_args, None)


def test_run_takes_from_the_queue_in_the_records_directory(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """BenchRun reads the queue at `Queue(checkout, result_dir)`, where `bench test` writes."""
    made.queue.return_value.take.return_value = None
    _make_run(tmp_path).run("env.yaml")
    made.queue.assert_called_once_with(tmp_path, tmp_path / "records", None)


def test_run_of_a_hand_entry_reaches_bench_test_as_kind_test_with_the_queued_options(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """A hand entry runs as kind=test: ref as typed, the queued sha, set, skip_build and args."""
    made.queue.return_value.take.return_value = dict(_HAND_ENTRY)
    _make_run(tmp_path).run("env.yaml")

    bench_test_class.assert_called_once()
    ctor = _ctor_args(bench_test_class)
    assert ctor["checkout"] == tmp_path
    assert ctor["ref"] == "feature/x"
    assert ctor["sha"] == "0123abcd"
    assert ctor["set_name"] == "s1"
    assert ctor["skip_build"] is True
    assert ctor["kind"] == "test" == _HAND_ENTRY["kind"]
    assert ctor["result_dir"] == tmp_path / "records"
    _run_of(bench_test_class).assert_called_once()
    run_args = _run_args(bench_test_class)
    assert run_args["lg_env"] == "env.yaml"
    assert run_args["pytest_args"] == ["-k", "x"]
    assert systemctl.calls == []


def test_run_of_a_hand_entry_builds_no_check_and_posts_nothing(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """A hand run constructs no `Check` and hands `BenchTest.run` no `post`."""
    made.queue.return_value.take.return_value = dict(_HAND_ENTRY)
    _make_run(tmp_path).run("env.yaml")

    made.check.for_machine.assert_not_called()
    assert _posts(made) == []
    assert _run_args(bench_test_class)["post"] is None


def test_run_of_a_hand_entry_with_a_candidate_failure_returns_without_disabling(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """A hand run's CandidateFailure: no DISABLED, no timer stop, normal return, no post."""
    made.queue.return_value.take.return_value = dict(_HAND_ENTRY)
    _run_of(bench_test_class).side_effect = bench_test.CandidateFailure("target_suite failed")

    _make_run(tmp_path).run("env.yaml")

    assert not (tmp_path / "records" / "DISABLED").exists()
    assert systemctl.calls == []
    made.check.for_machine.assert_not_called()
    assert _posts(made) == []


@pytest.mark.parametrize(
    "fault",
    [
        bench_test.BenchFailure("precondition exited 9"),
        RuntimeError("tree is dirty: [' M x']"),
        subprocess.CalledProcessError(128, ["git", "checkout", "0123abcd"]),
    ],
    ids=["bench-failure", "dirty-tree", "checkout-failure"],
)
def test_run_of_a_hand_entry_with_any_other_failure_is_a_bench_fault(
    made, bench_test_class, systemctl, monkeypatch, tmp_path, fault
):
    """Anything but CandidateFailure from a hand run writes DISABLED, stops the timer, raises."""
    made.queue.return_value.take.return_value = dict(_HAND_ENTRY)
    _run_of(bench_test_class).side_effect = fault

    with pytest.raises(type(fault)):
        _make_run(tmp_path, board="scratch").run("env.yaml")

    disabled = (tmp_path / "records" / "DISABLED").read_text().splitlines()
    assert len(disabled) == 2
    assert systemctl.calls == [stop_argv("bench-run@scratch")]
    assert _posts(made) == []


def test_run_of_an_entry_queued_by_the_real_queue_reaches_bench_test_with_what_was_queued(
    bench_test_class, systemctl, monkeypatch, tmp_path
):
    """What `Queue.add` stores is what `BenchRun.run` reads: no hand-copied entry between them."""
    repo_with_one_commit(tmp_path)
    sha = head_sha(tmp_path)
    stub_fetch(monkeypatch)
    stub_merge_queue(monkeypatch, tmp_path)
    Queue(tmp_path, tmp_path / "records").add("HEAD", "s1", True, ["-k", "x"])

    _make_run(tmp_path).run("env.yaml")

    ctor = _ctor_args(bench_test_class)
    assert ctor["ref"] == "HEAD"
    assert ctor["sha"] == sha
    assert ctor["set_name"] == "s1"
    assert ctor["skip_build"] is True
    assert ctor["kind"] == "test"
    assert _run_args(bench_test_class)["pytest_args"] == ["-k", "x"]
    assert systemctl.calls == []


def test_run_routes_on_kind_so_a_merge_entry_carrying_an_id_still_takes_the_merge_path(
    made, bench_test_class, systemctl, monkeypatch, tmp_path
):
    """A merge entry is run as kind=run with a Check even if it has an `id` key."""
    made.queue.return_value.take.return_value = {**_QUEUE_HEAD, "id": 99}
    _make_run(tmp_path).run("env.yaml")

    made.check.for_machine.assert_called_once()
    assert _ctor_args(bench_test_class)["kind"] == "run" == _QUEUE_HEAD["kind"]
    assert _run_args(bench_test_class)["post"] is not None


def test_run_releases_a_stale_hold_before_it_reads_the_place_and_takes(
    made, bench_test_class, systemctl, tmp_path
):
    run = _make_run(tmp_path)
    run.run("env.yaml")

    assert run.place.calls == ["release_stale", "tags"]


def test_a_ci_boards_queue_reads_the_merge_queue_for_its_machine(
    made, bench_test_class, systemctl, tmp_path
):
    run = _make_run(tmp_path, tags={"machine": "raspberrypi3", "ci": "yes"})
    run.run("env.yaml")

    made.queue.assert_called_once_with(tmp_path, tmp_path / "records", "raspberrypi3")


def test_a_board_not_tagged_ci_gives_its_queue_no_machine_to_read_the_merge_queue_for(
    made, bench_test_class, systemctl, tmp_path
):
    run = _make_run(tmp_path, tags={"machine": "raspberrypi3", "ci": "no"})
    run.run("env.yaml")

    made.queue.assert_called_once_with(tmp_path, tmp_path / "records", None)


def test_the_merge_entrys_check_is_built_for_the_boards_machine(
    made, bench_test_class, systemctl, tmp_path
):
    made.queue.return_value.take.return_value = _QUEUE_HEAD
    _make_run(tmp_path, tags={"machine": "raspberrypi3", "ci": "yes"}).run("env.yaml")

    made.check.for_machine.assert_called_once_with(_config(), "raspberrypi3")


def test_a_place_without_a_machine_tag_is_a_bench_fault(
    made, bench_test_class, systemctl, tmp_path
):
    run = _make_run(tmp_path, tags={"ci": "yes"})

    with pytest.raises(bench_test.BenchFailure, match="no machine tag"):
        run.run("env.yaml")

    assert (tmp_path / "records" / "DISABLED").exists()
    assert systemctl.calls == [stop_argv("bench-run@zero-1")]


def test_a_disabled_board_does_not_reach_labgrid(made, bench_test_class, tmp_path):
    (tmp_path / "records").mkdir()
    (tmp_path / "records" / "DISABLED").write_text("x\ny\n")
    run = _make_run(tmp_path)
    run.run("env.yaml")

    assert run.place.calls == []
