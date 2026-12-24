"""`bench test`: one job, started by the installed `bench`, on a real coordinator and a layer mock.

A job waits in labgrid's line for the builder unless its image is kept, builds in `builder/`,
then waits for its board and tests in the board's checkout. These tests read labgrid's own
reservations and holders; labgrid's scheduling is labgrid's to test, not ours.
"""

import os
import re
import signal
import subprocess
from collections.abc import Callable
from pathlib import Path
from typing import Any

import pytest

from tests.bench_host import HostCase, Reservation
from tests.helpers import (
    MACHINE,
    GitHub,
    add_settings,
    git,
    github_app,
    remove_settings,
    run_unit_settings,
    serve_as_github,
    until,
)
from wisebench.lab import bench_run

BUILDER_STEPS = ["precondition", "build", "bundle", "host_suite"]
BOARD_STEPS = ["precondition", "target_suite"]


class TestAJob(HostCase):
    """README "Commands" and "The job": a job's waits, its endings and what it leaves behind."""

    @pytest.fixture(autouse=True)
    def _bench(self, _host: None) -> None:
        """Make the board's place, the builder and the board, and their settings.

        Args:
            _host: Orders this fixture after the host is made.
        """
        self.coordinator.create_place("prod", machine=MACHINE)
        self.sha = self.layer.sha
        self.bench.add_builder(self.layer)
        self.bench.add_board("prod", self.layer)
        self.builder = str(self.root / "builder")
        self.checkout = str(self.bench.board("prod") / "checkout")
        add_settings(run_unit_settings())

    def start(self, *options: str, ref: str | None = None) -> subprocess.CompletedProcess[str]:
        """Run `bench test --board prod <options> <ref>`; `ref` defaults to the layer's commit.

        Args:
            *options: Options placed before the ref.
            ref: The ref to test; None takes the layer's commit.

        Returns:
            The completed `bench test` command.
        """
        return self.bench.run("test", "--board", "prod", *options, ref or self.sha)

    def launch_ci(self, sha: str) -> str:
        """Start a CI job on `prod` at `sha`, as the tick does, completing check 7.

        Args:
            sha: The commit to test.

        Returns:
            The job's labgrid name.
        """
        return bench_run.launch(self.bench.root, "prod", MACHINE, sha, sha, "run", check_id=7)

    def github_in_the_jobs(self, pause: float = 0, fails: str | None = None) -> GitHub:
        """Mock GitHub in the jobs, as `GitHub.serve_jobs` describes; the mock.

        Args:
            pause: Seconds each `complete` waits before it answers.
            fails: What a `complete` raises after its pause; None answers.

        Returns:
            The mock.
        """
        github_app(self.tmp)
        github = GitHub(self.monkeypatch)
        github.serve_jobs(self.tmp, pause=pause, fails=fails)
        return github

    def keep_image(self, sha: str | None = None) -> None:
        """Make the kept image folder of a commit, the layer's by default.

        Args:
            sha: The commit; None takes the layer's.
        """
        self.bench.keep_image(sha or self.sha)

    def reservation_for(self, place: str) -> Reservation | None:
        """Wait for a reservation whose filter names `place`; it, or None.

        Args:
            place: The place named.

        Returns:
            The reservation, or None.
        """
        found = self.coordinator.reservations_once(
            lambda found: any(each.filters.get("name") == place for each in found)
        )
        return next((each for each in found if each.filters.get("name") == place), None)

    def records_of(self, sha: str) -> list[str]:
        """The texts of the records whose started line names `sha` as its ref.

        Args:
            sha: The ref the records name.

        Returns:
            The records' texts.
        """
        texts = [each.read_text() for each in self.bench.records("prod")]
        return [each for each in texts if f"ref={sha}" in each]

    def bench_fault(self, record: Path) -> list[tuple[str, int, str, str, str]]:
        """What a CI job's bench fault completes check 7 with, for its `record`.

        Args:
            record: The run's `bench.log`.

        Returns:
            The completion `(check name, check_id, conclusion, title, summary)`.
        """
        summary = f"boards/prod/records/{record.parent.name}"
        return [(f"bench ({MACHINE})", 7, "failure", "bench fault", summary)]

    def test_bench_test_returns_while_its_job_waits_for_the_builder_at_hand_priority(self) -> None:
        """(i) `bench test`: the job is detached and waits under its own name at -1."""
        self.coordinator.hold("build")

        started = self.start()
        assert started.returncode == 0, f"bench test exits 0 having started the job: {started}"
        waiting = self.reservation_for("build")

        assert waiting is not None, f"the job reserves the place `build`, not {waiting}"
        assert waiting.prio == -1, f"a hand job waits at priority -1, not {waiting.prio}"
        assert waiting.user == f"hand-prod-{self.sha[:7]}", (
            f"the job's labgrid name says what it is, not {waiting.user!r}"
        )
        assert started.stdout == f"started hand-prod-{self.sha[:7]} {self.sha}\n", (
            f"bench test names the job it started and its commit: {started.stdout!r}"
        )

    @pytest.mark.parametrize(
        ("outcome", "start", "result", "fault", "completed"),
        [
            pytest.param(
                {"target_suite": "fail"},
                lambda case: case.start(),
                "failed",
                False,
                lambda case, record: [],
                id="target suite failed, by hand",
            ),
            pytest.param(
                {"target_suite": "fault"},
                lambda case: case.launch_ci(case.sha),
                "error",
                True,
                lambda case, record: case.bench_fault(record),
                id="fault while testing, CI",
            ),
            pytest.param(
                {"target_suite": "overrun"},
                lambda case: case.launch_ci(case.sha),
                "error",
                True,
                lambda case, record: case.bench_fault(record),
                id="overran, CI",
            ),
        ],
    )
    def test_a_job_ends_saying_how_and_leaves_nothing_held_reserved_or_written_beside_it(
        self,
        outcome: dict[str, str],
        start: Callable[[Any], object],
        result: str,
        fault: bool,
        completed: Callable[[Any, Path], list[tuple[str, int, str, str, str]]],
    ) -> None:
        """(ii) a detached job's ending: its exit, its stderr in the log, and its release.

        `fault` marks a bench fault, whose log ends with the traceback; `completed` gives what the
        job's check is completed with, given its record.

        Args:
            outcome: What the layer's suites do.
            start: Starts the job, given the case.
            result: The run's result the record ends with.
            fault: Whether the job ends as a bench fault.
            completed: The completions expected, given the case and the record.
        """
        github = self.github_in_the_jobs()
        self.layer.make(**outcome)

        start(self)
        alive = self.bench.jobs_after_waiting()
        reached = self.layer.steps("target_suite")
        assert reached, f"the job reached its target suite: {self.layer.steps()}"

        assert alive == [], f"the job ends: {alive}"
        record = self.assert_one_record("prod")
        text = record.read_text()
        assert re.search(rf" run {result}$", text, re.M), f"the record ends run {result}: {text}"
        expected, posted = completed(self, record), github.completed_in_jobs()
        assert posted == expected, f"the check is completed as {expected}: {posted}"
        tail = text.split(" run ")[-1]
        assert ("Traceback" in tail) == fault, f"a traceback ends the log iff a fault: {tail!r}"
        assert ("BenchFailureError" in tail) == fault, f"the fault's type iff a fault: {tail!r}"
        self.assert_nothing_left("prod")
        touched = self.bench.systemctl_calls()
        assert touched == [], f"the timer is never touched: {touched}"
        folder = self.bench.board("prod") / "records"
        written = sorted(each.name for each in folder.iterdir())
        runs = [record.parent.name]
        assert written == runs, f"records/ holds only the run folders {runs}: {written}"
        gate = self.bench.board("prod") / "env.yaml"
        assert gate.exists(), f"no ending touches the gate: {gate} is gone"

    def test_a_ci_job_sent_sigterm_while_holding_ends_as_a_bench_fault_and_releases(self) -> None:
        """(ii) a signal to a detached job holding its board."""
        github = self.github_in_the_jobs()
        self.keep_image()
        self.layer.make(target_suite="hang")
        self.launch_ci(self.sha)
        testing = until(lambda: self.layer.steps("target_suite"), bool, 30)
        assert testing, f"the job is in its target suite: {self.layer.steps()}"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"

        os.kill(pids[0], signal.SIGTERM)
        alive = self.bench.jobs_after_waiting(seconds=30)

        assert alive == [], f"the job ends: {alive}"
        record = self.assert_one_record("prod")
        text = record.read_text()
        assert re.search(r" run error$", text, re.M), f"the record's result is run error: {text}"
        completed = github.completed_in_jobs()
        assert completed == self.bench_fault(record), f"check 7 is a bench fault: {completed}"
        self.assert_nothing_left("prod")

    def test_a_waiting_job_sent_sigterm_ends_as_a_cancel(self) -> None:
        """(ii) a signal to a detached job waiting in its board's line."""
        self.keep_image()
        self.coordinator.hold("prod")
        self.start()
        waiting = self.reservation_for("prod")
        assert waiting is not None, f"the job waits for prod, not {waiting}"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"

        os.kill(pids[0], signal.SIGTERM)
        alive = self.bench.jobs_after_waiting(seconds=30)

        assert alive == [], f"the job ends: {alive}"
        touched = self.bench.systemctl_calls()
        assert touched == [], f"the timer is left alone: {touched}"
        left = self.coordinator.reservations()
        assert left == [], f"no reservation is left: {left}"
        record = self.assert_one_record("prod")
        text = record.read_text()
        result = re.search(r" run (passed|failed|error)$", text, re.M)
        assert result is None, f"its record has no result line: {text}"

    def test_cancelling_a_waiting_jobs_reservation_ends_the_job_before_it_builds(self) -> None:
        """(iii) the owner's cancel on labgrid and the waiting job meet."""
        self.coordinator.hold("build")
        self.start()
        waiting = self.reservation_for("build")
        assert waiting is not None, f"the job waits for build, not {waiting}"

        self.coordinator.cancel(waiting.token)
        alive = self.bench.jobs_after_waiting()
        self.coordinator.release("build")

        assert alive == [], f"the waiting job sees its reservation cancelled and exits: {alive}"
        built = self.layer.steps("build")
        assert built == [], f"the cancelled job never ran build: {built}"

    def test_a_job_waiting_behind_a_faulting_job_runs_normally(self) -> None:
        """(iii) two jobs meet on the board's line and its hold record."""
        second = self.layer.commit("second")
        for tree in (Path(self.builder), Path(self.checkout)):
            git(tree, "fetch", "-q", "origin")
        for sha in (self.sha, second):
            self.keep_image(sha)
        self.coordinator.hold("prod")
        self.github_in_the_jobs(pause=2, fails="GitHub is down")
        self.launch_ci(self.sha)
        waiting = self.reservation_for("prod")
        assert waiting is not None, f"the first job waits for prod, not {waiting}"
        self.launch_ci(second)
        both = self.coordinator.reservations_once(lambda found: len(found) == 2)
        assert len(both) == 2, f"both jobs wait for prod: {both}"

        self.coordinator.release("prod")
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"both jobs end: {alive}"
        firsts, seconds = self.records_of(self.sha), self.records_of(second)
        assert len(firsts) == 1, f"the first job leaves one record: {firsts}"
        assert re.search(r" run error$", firsts[0], re.M), f"the first job faulted: {firsts}"
        ran = [each.step for each in self.layer.steps() if each.head == second]
        assert ran == BOARD_STEPS, f"the second job runs its board steps: {ran}"
        assert len(seconds) == 1, f"the second job leaves one record: {seconds}"
        assert "stage target_suite passed" in seconds[0], f"the second job's suite ran: {seconds}"
        self.assert_nothing_left("prod")

    def test_bench_test_starts_its_job_without_a_run_unit(self) -> None:
        """(i) `bench test` on a host whose settings have no `[run]` table."""
        settings = remove_settings(run_unit_settings())
        assert "[run]" not in settings, f"the settings have no [run] table: {settings!r}"
        self.keep_image()
        self.coordinator.hold("prod")

        started = self.start()
        waiting = self.reservation_for("prod")

        assert started.returncode == 0, f"bench test exits 0 with no [run] unit: {started}"
        assert waiting is not None, f"the job waits in its board's line, not {waiting}"


class TestAnEmptyHost(HostCase):
    """README "Commands" and "The job": a host that holds only its configuration.

    The ssh URL of the project is read from git's own `url.insteadOf`, so the clone comes from the
    layer mock's local origin.
    """

    @pytest.fixture(autouse=True)
    def _bench(self, _host: None) -> None:
        """Make the board's place and the settings of a host with no clone.

        Args:
            _host: Orders this fixture after the host is made.
        """
        self.coordinator.create_place("prod", machine=MACHINE)
        self.bench.open_board("prod")
        serve_as_github(self.layer.origin)
        add_settings(run_unit_settings())

    def test_a_full_job_runs_in_trees_of_the_clone_it_makes_at_its_commit_to_a_passed_record(self) -> None:
        """(i) `bench test --set <set> <ref> -- <args>` from an empty host, run to its end."""
        sha = self.layer.sha
        builder, checkout = self.bench.root / "builder", self.bench.board("prod") / "checkout"
        self.bench_env.write_text('# the timer\'s environment\nBENCH_FROM_FILE="from it"\n')

        started = self.bench.run("test", "--board", "prod", "--set", "replay", sha, "--", "-x")
        alive = self.bench.jobs_after_waiting()

        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert alive == [], f"the job ends: {alive}"
        expected = {self.bench.clone.resolve(), builder.resolve(), checkout.resolve()}
        trees = self.bench.worktrees()
        assert trees == expected, f"the trees the job ran in are worktrees of the one clone: {trees}"
        ran = [(each.step, each.cwd) for each in self.layer.steps()]
        assert ran == [(step, str(builder)) for step in BUILDER_STEPS] + [
            (step, str(checkout)) for step in BOARD_STEPS
        ], f"the builder's steps run in builder/, then the board's in its checkout: {ran}"
        heads = {each.head for each in self.layer.steps()}
        assert heads == {sha}, f"every step runs at the job's commit {sha}: {heads}"
        bundle = self.bench.image(sha) / f"update-bundle-{MACHINE}.raucb"
        image = list(bundle.parent.iterdir())
        assert image == [bundle], f"the image folder holds only the hook's bundle {bundle}: {image}"
        suites = self.layer.steps("target_suite")
        assert len(suites) == 1, f"the target suite runs once: {suites}"
        (suite,) = suites
        assert suite.args[suite.args.index("--bench-image") + 1] == str(bundle), (
            f"the target suite is given the kept bundle as --bench-image: {suite.args}"
        )
        assert suite.image == str(bundle), f"its bench_image fixture is the kept bundle: {suite}"
        for each in self.layer.steps():
            if each.step.endswith("_suite"):
                own = Path(each.cwd) / ".venv"
                assert Path(each.module).is_relative_to(own), (
                    f"{each.step} imported wisebench from {each.module}, not from its own {own}"
                )
        assert suite.env.get("BENCH_SET") == "replay", f"--set reaches the suite: {suite.env}"
        assert suite.args[-1] == "-x", f"arguments after -- reach the suite last: {suite.args}"
        assert suite.env.get("BENCH_FROM_FILE") == "from it", f"bench.env's value reaches the target suite: {suite.env}"
        record = self.assert_one_record("prod")
        text = record.read_text()
        run_started = next(line for line in text.splitlines() if "run started" in line)
        assert run_started.endswith(f" name=hand-prod-{sha[:7]}"), (
            f"the run started line ends with the job's labgrid name: {run_started!r}"
        )
        assert text.rstrip().endswith("run passed"), (
            f"the job's record in boards/prod/records/ ends with its result: {record}"
        )
        self.assert_nothing_left("prod")
