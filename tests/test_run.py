"""Whole runs through `bench test`, against a real coordinator and a toy layer.

A run is a detached process waiting in labgrid's lines: first the builder (place `build`), then its
board. The toy layer's hooks and suites record what they see; see `toy.py`.
"""

import json
import os
import subprocess

import pytest
from helpers import BOARD, MACHINE, add_settings, head_sha, run_unit_settings
from labgrid_helpers import eventually
from toy import name_of

BUILDER_STAGES = ["precondition-builder", "build", "bundle", "host_suite"]
BOARD_STAGES = ["precondition-board", "target_suite"]


def start(bench, sha, board=BOARD, *extra):
    """Run `bench test` for `sha` on `board`; it must return 0."""
    done = bench.cli("test", "--board", board, *extra, sha)
    assert done.returncode == 0, done.stderr
    return done


def finished(bench):
    """Wait for every run to end."""
    bench.idle()


def test_a_run_that_has_no_image_waits_in_the_builders_line_not_the_boards(bench):
    bench.coordinator.acquire("build", "interactive")
    sha = bench.commit()

    done = start(bench, sha)

    name = name_of("hand", BOARD, sha)
    assert done.stdout.split()[:2] == ["started", name]
    eventually(lambda: bench.coordinator.waiting("build") == [name], "the run waits for build")
    assert bench.coordinator.waiting(BOARD) == []
    assert bench.stages() == []


def test_a_hand_run_waits_at_priority_minus_1(bench):
    bench.coordinator.acquire("build", "interactive")
    sha = bench.commit()
    start(bench, sha)
    name = name_of("hand", BOARD, sha)

    eventually(lambda: bench.coordinator.reservation_of(name), "the run has a reservation")

    assert bench.coordinator.reservation_of(name)["prio"] == -1.0


def test_bench_test_returns_while_its_run_goes_on(bench):
    bench.coordinator.acquire("build", "interactive")
    sha = bench.commit()

    start(bench, sha)

    assert bench.processes(), "the run is still running after bench test returned"


def test_a_run_builds_in_the_builder_then_tests_in_the_boards_checkout(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    assert bench.stages(sha) == BUILDER_STAGES + BOARD_STAGES
    for stage in BUILDER_STAGES:
        event = bench.event(stage, sha)
        assert event["cwd"] == str(bench.builder.resolve()), stage
        assert event["head"] == sha, stage
    for stage in BOARD_STAGES:
        event = bench.event(stage, sha)
        assert event["cwd"] == str((bench.boards[BOARD] / "checkout").resolve()), stage
        assert event["head"] == sha, stage


def test_the_run_holds_the_builder_for_the_builder_stages_and_its_board_for_the_boards_stages(
    bench,
):
    sha = bench.commit()
    name = name_of("hand", BOARD, sha)

    start(bench, sha)
    finished(bench)

    for stage in BUILDER_STAGES:
        holders = bench.event(stage, sha)["holders"]
        assert holders.get("build") == name, stage
        assert holders.get(BOARD) != name, stage
    for stage in BOARD_STAGES:
        holders = bench.event(stage, sha)["holders"]
        assert holders.get(BOARD) == name, stage
        assert holders.get("build") != name, stage


def test_the_run_holds_nothing_and_has_no_reservation_when_it_ends(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    assert bench.coordinator.holder("build") is None
    assert bench.coordinator.holder(BOARD) is None
    assert bench.coordinator.reservations() == []


def test_bench_holds_build_is_set_for_every_hook_and_suite_run_while_the_builder_is_held(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    for stage in BUILDER_STAGES:
        assert bench.event(stage, sha)["env"]["BENCH_HOLDS_BUILD"] == "1", stage
    for stage in BOARD_STAGES:
        assert bench.event(stage, sha)["env"]["BENCH_HOLDS_BUILD"] is None, stage


def test_every_stage_runs_under_the_runs_labgrid_name_as_lg_username(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    names = {e["env"]["LG_USERNAME"] for e in bench.events()}
    assert names == {name_of("hand", BOARD, sha)}


def test_every_stage_sees_the_boards_machine_and_a_hand_runs_priority(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    for event in bench.events():
        assert event["env"]["BENCH_MACHINE"] == MACHINE, event["stage"]
        assert event["env"]["BENCH_PRIORITY"] == "-1", event["stage"]
        assert event["env"]["BENCH_SHA"] == sha, event["stage"]


def test_the_builder_stages_get_the_partial_folder_and_the_target_suite_the_final_one(bench):
    sha = bench.commit()
    final = bench.images / sha / MACHINE

    start(bench, sha)
    finished(bench)

    for stage in ("precondition-builder", "build", "bundle"):
        assert bench.event(stage, sha)["env"]["BENCH_IMAGE_DIR"] == f"{final}.partial", stage
    assert bench.event("target_suite", sha)["env"]["BENCH_IMAGE_DIR"] == str(final)


def test_the_final_folder_does_not_exist_while_the_bundle_hook_runs_and_does_when_the_run_ends(
    bench,
):
    sha = bench.commit()
    final = bench.images / sha / MACHINE

    start(bench, sha)
    finished(bench)

    assert bench.event("bundle", sha)["final_exists"] is False
    assert (final / "image.bin").read_text() == sha
    assert not final.with_name(f"{MACHINE}.partial").exists()


def test_a_finished_run_leaves_its_record_in_the_boards_records_folder(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    assert len(bench.runs(BOARD)) == 1
    assert "run passed" in bench.log_text(BOARD)
    assert not (bench.boards[BOARD] / "records" / "DISABLED").exists()


def test_a_failing_target_suite_is_the_candidates_failure_and_leaves_no_disabled(bench):
    sha = bench.commit()
    bench.fail("target_suite", sha)

    start(bench, sha)
    finished(bench)

    assert "run failed" in bench.log_text(BOARD)
    assert not (bench.boards[BOARD] / "records" / "DISABLED").exists()
    assert bench.coordinator.holder(BOARD) is None
    assert bench.coordinator.reservations() == []


def test_a_failing_bundle_hook_leaves_no_final_image_folder_and_never_reaches_the_board(bench):
    sha = bench.commit()
    bench.fail("bundle", sha)

    start(bench, sha)
    finished(bench)

    assert not (bench.images / sha / MACHINE).exists()
    assert bench.stages(sha) == ["precondition-builder", "build", "bundle"]
    assert "run failed" in bench.log_text(BOARD)
    assert not (bench.boards[BOARD] / "records" / "DISABLED").exists()
    assert bench.coordinator.holder("build") is None


def test_a_run_whose_image_exists_skips_the_builder(bench):
    sha = bench.commit()
    image = bench.images / sha / MACHINE
    image.mkdir(parents=True)
    (image / "image.bin").write_text("kept")
    bench.coordinator.acquire("build", "interactive")

    start(bench, sha)
    finished(bench)

    assert bench.stages(sha) == BOARD_STAGES
    assert bench.event("target_suite", sha)["image"] == "kept"
    assert bench.event("target_suite", sha)["env"]["BENCH_IMAGE_DIR"] == str(image)
    assert bench.coordinator.holder("build") == "interactive"


def test_a_run_of_another_machines_image_is_not_the_image_of_this_board(bench):
    sha = bench.commit()
    other = bench.images / sha / "raspberrypi3"
    other.mkdir(parents=True)
    (other / "image.bin").write_text("another machine's")

    start(bench, sha)
    finished(bench)

    assert bench.stages(sha) == BUILDER_STAGES + BOARD_STAGES


def test_skip_build_skips_the_builder_and_the_build(bench):
    sha = bench.commit()
    bench.coordinator.acquire("build", "interactive")

    start(bench, sha, BOARD, "--skip-build")
    finished(bench)

    assert bench.stages(sha) == BOARD_STAGES
    assert bench.coordinator.waiting("build") == []


def test_a_builder_held_by_one_run_makes_the_next_run_wait_for_it(bench):
    first, second = bench.commit("one"), bench.commit("two")
    bench.hold("build", first)

    start(bench, first)
    bench.reached("build", first)
    start(bench, second)

    eventually(
        lambda: bench.coordinator.waiting("build") == [name_of("hand", BOARD, second)],
        "the second run waits for build",
    )
    assert bench.coordinator.holder("build") == name_of("hand", BOARD, first)
    assert bench.stages(second) == []
    bench.release("build", first)
    finished(bench)
    assert bench.stages(second) == BUILDER_STAGES + BOARD_STAGES


def test_a_build_runs_while_another_run_holds_a_board(bench):
    bench.add_board("prod")
    first, second = bench.commit("one"), bench.commit("two")
    bench.hold("target_suite", first)
    bench.hold("host_suite", second)
    start(bench, first, BOARD)
    bench.reached("target_suite", first)

    start(bench, second, "prod")

    bench.reached("host_suite", second)
    assert bench.coordinator.holder(BOARD) == name_of("hand", BOARD, first)
    assert bench.coordinator.holder("build") == name_of("hand", "prod", second)
    bench.release("host_suite", second)
    bench.release("target_suite", first)
    finished(bench)


def test_two_runs_never_hold_one_board(bench):
    first, second = bench.commit("one"), bench.commit("two")
    for sha in (first, second):
        image = bench.images / sha / MACHINE
        image.mkdir(parents=True)
        (image / "image.bin").write_text(sha)
    bench.hold("target_suite", first)
    start(bench, first)
    bench.reached("target_suite", first)

    start(bench, second)

    eventually(
        lambda: bench.coordinator.waiting(BOARD) == [name_of("hand", BOARD, second)],
        "the second run waits for the board",
    )
    assert bench.coordinator.holder(BOARD) == name_of("hand", BOARD, first)
    assert bench.stages(second) == []
    bench.release("target_suite", first)
    finished(bench)
    assert bench.stages(second) == BOARD_STAGES


def test_a_bench_fault_in_the_boards_precondition_writes_the_boards_disabled(bench):
    sha = bench.commit()
    bench.fail("precondition-board", sha)

    start(bench, sha)
    finished(bench)

    assert (bench.boards[BOARD] / "records" / "DISABLED").is_file()
    assert bench.stages(sha) == BUILDER_STAGES + ["precondition-board"]
    assert bench.coordinator.holder(BOARD) is None
    assert bench.coordinator.reservations() == []


def test_a_bench_fault_writes_only_the_runs_boards_disabled_and_stops_no_timer(bench):
    bench.add_board("prod")
    sha = bench.commit()
    bench.fail("precondition-board", sha)

    start(bench, sha, "prod")
    finished(bench)

    assert (bench.boards["prod"] / "records" / "DISABLED").is_file()
    assert not (bench.boards[BOARD] / "records" / "DISABLED").exists()
    assert bench.systemctl_calls() == []


@pytest.mark.parametrize("held", ["build", BOARD])
def test_a_run_whose_reservation_is_cancelled_while_it_waits_ends_with_nothing_written(bench, held):
    sha = bench.commit()
    if held == BOARD:
        image = bench.images / sha / MACHINE
        image.mkdir(parents=True)
        (image / "image.bin").write_text(sha)
    bench.coordinator.acquire(held, "interactive")
    start(bench, sha)
    name = name_of("hand", BOARD, sha)
    eventually(lambda: bench.coordinator.waiting(held) == [name], "the run waits")

    bench.coordinator.cancel(name)
    finished(bench)

    assert bench.runs(BOARD) == []
    assert not (bench.boards[BOARD] / "records" / "DISABLED").exists()
    assert bench.stages() == []
    assert bench.coordinator.holder(held) == "interactive"
    assert bench.coordinator.reservation_of(name) is None


def test_a_commit_only_a_source_directory_holds_is_fetched_into_each_tree_without_writing_a_ref(
    bench, tmp_path
):
    source = tmp_path / "source"
    subprocess.run(["git", "clone", "-q", bench.layer, source], check=True)
    (source / "unpushed.txt").write_text("work\n")
    for args in (
        ["add", "-A"],
        ["-c", "user.name=x", "-c", "user.email=x@x", "commit", "-q", "-m", "wip"],
    ):
        subprocess.run(["git", *args], cwd=source, check=True, capture_output=True)
    sha = head_sha(source)
    refs = {
        tree: subprocess.run(
            ["git", "for-each-ref"], cwd=tree, capture_output=True, text=True, check=True
        ).stdout
        for tree in (bench.builder, bench.boards[BOARD] / "checkout")
    }

    start(bench, sha, BOARD, "-C", str(source))
    finished(bench)

    assert bench.event("build", sha)["head"] == sha
    assert bench.event("target_suite", sha)["head"] == sha
    for tree, before in refs.items():
        after = subprocess.run(
            ["git", "for-each-ref"], cwd=tree, capture_output=True, text=True, check=True
        ).stdout
        assert after == before, tree


def test_disabled_holds_a_time_line_then_the_reason_as_the_exceptions_first_line_only(bench):
    sha = bench.commit()
    bench.fail("precondition-board", sha)

    start(bench, sha)
    finished(bench)

    disabled = (bench.boards[BOARD] / "records" / "DISABLED").read_text().splitlines()
    assert len(disabled) == 2
    assert disabled[1] == "precondition exited 1"


SHIM = """import inspect
import json
import os

log = os.environ.get("TOY_CHECK_LOG")
if log:
    from wisebench.check import Check

    wanted = ["self", "check_id", "conclusion", "title", "summary"]
    assert list(inspect.signature(Check.complete).parameters) == wanted

    def init(self, repo, app_id, private_key, check):
        self.logged_name = check

    def complete(self, check_id, conclusion, title, summary):
        record = {"name": self.logged_name, "check_id": check_id, "conclusion": conclusion}
        record.update(title=title, summary=summary)
        with open(log, "a") as out:
            out.write(json.dumps(record) + "\\n")

    Check.__init__ = init
    Check.complete = complete
"""
CHECK = "bench-pipeline"


@pytest.fixture
def verdicts(bench, monkeypatch, tmp_path):
    """A way to read the verdicts a CI run posts: `Check` is replaced inside the run's process.

    Returns:
        callable: The posted verdicts, one dict each, in order.
    """
    shim = tmp_path / "shim-check"
    shim.mkdir()
    (shim / "sitecustomize.py").write_text(SHIM)
    log = tmp_path / "check.log"
    monkeypatch.setenv("TOY_CHECK_LOG", str(log))
    monkeypatch.setenv("PYTHONPATH", f"{shim}:{os.environ['PYTHONPATH']}")
    add_settings(f'[github]\nrepo = "a/b"\napp_id = 1\nprivate_key = "/k"\ncheck = "{CHECK}"\n')
    add_settings(run_unit_settings())
    return lambda: (
        [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
    )


def ci_run_args(sha):
    """The command line of a CI run of `sha` that completes check run 7 for PR 3."""
    return ("run", "--board", BOARD, "--sha", sha, "--ref", sha, "--kind", "run") + (
        "--pr",
        "3",
        "--check-id",
        "7",
    )


def test_a_ci_run_that_passes_completes_its_check_with_success_and_pass(bench, verdicts):
    sha = bench.commit()

    done = bench.cli(*ci_run_args(sha))

    assert done.returncode == 0, done.stderr
    (posted,) = verdicts()
    assert (posted["name"], posted["check_id"]) == (f"{CHECK} ({MACHINE})", 7)
    assert (posted["conclusion"], posted["title"]) == ("success", "PASS")


def test_a_ci_run_whose_stage_fails_completes_its_check_with_failure_and_the_first_line(
    bench, verdicts
):
    sha = bench.commit()
    bench.fail("target_suite", sha)

    done = bench.cli(*ci_run_args(sha))

    assert done.returncode == 0, done.stderr
    (posted,) = verdicts()
    assert (posted["check_id"], posted["conclusion"]) == (7, "failure")
    assert posted["title"] == "target_suite failed"


def test_a_ci_run_whose_reservation_is_cancelled_completes_its_check_as_cancelled(bench, verdicts):
    sha = bench.commit()
    bench.coordinator.acquire("build", "interactive")
    name = name_of("ci", BOARD, sha)
    process = bench.spawn(*ci_run_args(sha))
    eventually(lambda: bench.coordinator.waiting("build") == [name], "the run waits for build")

    bench.coordinator.cancel(name)

    assert process.wait(30) == 0
    (posted,) = verdicts()
    assert (posted["check_id"], posted["conclusion"]) == (7, "cancelled")


def test_a_ci_run_with_a_bench_fault_posts_nothing_and_disables_its_board(bench, verdicts):
    sha = bench.commit()
    bench.fail("precondition-board", sha)

    bench.cli(*ci_run_args(sha))

    assert verdicts() == []
    assert (bench.boards[BOARD] / "records" / "DISABLED").is_file()


def test_two_runs_of_one_commit_for_one_machine_build_it_once(bench):
    bench.add_board("prod")
    sha = bench.commit()
    bench.coordinator.acquire("build", "interactive")
    start(bench, sha, BOARD)
    start(bench, sha, "prod")
    eventually(lambda: len(bench.coordinator.waiting("build")) == 2, "both wait for the builder")

    bench.coordinator.release("build", "interactive")
    finished(bench)

    assert bench.stages(sha).count("build") == 1, bench.stages(sha)
    assert bench.stages(sha).count("target_suite") == 2, bench.stages(sha)
    for board in (BOARD, "prod"):
        assert not (bench.boards[board] / "records" / "DISABLED").exists(), board
        assert "run passed" in bench.log_text(board), board
