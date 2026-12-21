"""`bench test`: one job, started by the installed `bench` command, against a real labgrid
coordinator and a layer mock.

A job waits in labgrid's line for the builder unless its image is kept, builds in `builder/`,
then waits for its board and tests in the board's checkout. These tests read labgrid's own
reservations and holders; labgrid's scheduling is labgrid's to test, not ours.
"""

import contextlib
import os
import re
import signal

import pytest
from bench_host import GITHUB_REPO, MACHINE, BenchHost, GitHub, LayerMock, eventually, until
from helpers import add_settings, git, run_unit_settings, settings_file

from wisebench.lab import bench_run

BUILDER_STEPS = ["precondition", "build", "bundle", "host_suite"]
BOARD_STEPS = ["precondition", "target_suite"]


class TestAJob:
    """README "Commands" and "The job": a job's waits, its endings and what it leaves behind."""

    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch, layer_project):
        self.coordinator = coordinator
        coordinator.create_place("build")
        coordinator.create_place("prod", machine=MACHINE)
        self.tmp, self.monkeypatch = tmp_path, monkeypatch
        self.layer = LayerMock(tmp_path / "layer", layer_project)
        self.sha = self.layer.sha
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, layer_project)
        self.bench.add_builder(self.layer)
        self.bench.add_board("prod", self.layer)
        self.builder = str(bench_clone.root / "builder")
        self.checkout = str(self.bench.board("prod") / "checkout")
        add_settings(run_unit_settings())
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def start(self, *options, ref=None):
        """Run `bench test --board prod <options> <ref>`; `ref` defaults to the layer's commit."""
        return self.bench.run("test", "--board", "prod", *options, ref or self.sha)

    def launch_ci(self, sha):
        """Start a CI job on `prod` at `sha`, as the tick does, completing check 7."""
        return bench_run.launch(self.bench.root, "prod", MACHINE, sha, sha, "run", check_id=7)

    def github_in_the_jobs(self, pause=0, fails=None):
        """Fake GitHub in the jobs, as `GitHub.serve_jobs` describes; the fake."""
        add_settings(
            '[github]\nrepo = "acme/layer"\napp_id = 7\nprivate_key = "/unread.pem"\n'
            'check = "bench"\n'
        )
        github = GitHub(self.monkeypatch)
        github.serve_jobs(self.tmp, pause=pause, fails=fails)
        return github

    def keep_image(self, sha=None):
        """Make the kept image folder of a commit, the layer's by default."""
        self.bench.keep_image(sha or self.sha)

    def reservation_for(self, place):
        """Wait for a reservation whose filter names `place`; it, or None."""
        found = self.coordinator.reservations_once(
            lambda found: any(each.filters.get("name") == place for each in found)
        )
        return next((each for each in found if each.filters.get("name") == place), None)

    def record_of(self, sha):
        """The text of the one record whose started line names `sha` as its ref."""
        texts = [each.read_text() for each in self.bench.records("prod")]
        (text,) = [each for each in texts if f"ref={sha}" in each]
        return text

    def steps(self, name):
        """The layer mock's logged steps called `name`."""
        return [each for each in self.layer.steps() if each.step == name]

    def bench_fault(self, record):
        """What a CI job's bench fault completes check 7 with, for its `record`."""
        summary = f"boards/prod/records/{record.parent.name}"
        return [(f"bench ({MACHINE})", 7, "failure", "bench fault", summary)]

    def job_in_its_target_suite(self):
        """Wait for the one job to be in its target suite; its pid."""
        for attempt in eventually():
            with attempt:
                assert self.steps("target_suite"), "the job is in its target suite"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"
        return pids[0]

    def test_bench_test_returns_while_its_job_waits_for_the_builder_at_hand_priority(self):
        """(i) `bench test`: the job is detached and waits under its own name at -1."""
        self.coordinator.hold("build")

        started = self.start()
        assert started.returncode == 0, f"bench test exits 0 having started the job: {started}"
        waiting = self.reservation_for("build")

        assert waiting is not None, "the job reserves the place `build`"
        assert waiting.prio == -1, f"a hand job waits at priority -1, not {waiting.prio}"
        assert waiting.user == f"hand-prod-{self.sha[:7]}", (
            f"the job's labgrid name says what it is, not {waiting.user!r}"
        )
        assert started.stdout == f"started hand-prod-{self.sha[:7]} {self.sha}\n", (
            f"bench test names the job it started and its commit: {started.stdout!r}"
        )

    @pytest.mark.parametrize(
        ("outcome", "start", "result", "posted", "traceback"),
        [
            pytest.param(
                {"target_suite": "fail"},
                lambda case: case.start(),
                "failed",
                False,
                False,
                id="target suite failed, by hand",
            ),
            pytest.param(
                {"target_suite": "fault"},
                lambda case: case.launch_ci(case.sha),
                "error",
                True,
                True,
                id="fault while testing, CI",
            ),
            pytest.param(
                {"target_suite": "overrun"},
                lambda case: case.launch_ci(case.sha),
                "error",
                True,
                True,
                id="overran, CI",
            ),
        ],
    )
    def test_a_job_ends_saying_how_and_leaves_nothing_held_reserved_or_written_beside_it(
        self, outcome, start, result, posted, traceback
    ):
        """(ii) a detached job's ending: its exit, its stderr in the log, and its release."""
        github = self.github_in_the_jobs()
        self.layer.make(**outcome)

        start(self)
        alive = self.bench.jobs_after_waiting()
        assert self.steps("target_suite"), "the job reached its target suite"

        assert alive == [], f"the job ends: {alive}"
        (record,) = self.bench.records("prod")
        text = record.read_text()
        assert re.search(rf" run {result}$", text, re.M), f"the record ends run {result}: {text}"
        completed = github.completed_in_jobs()
        expected = self.bench_fault(record) if posted else []
        assert completed == expected, f"the check is completed as {expected}: {completed}"
        tail = text.split(" run ")[-1]
        assert ("Traceback" in tail) == traceback, f"a traceback ends the log iff a fault: {tail!r}"
        assert ("BenchFailure" in tail) == traceback, f"the fault's type iff a fault: {tail!r}"
        assert self.coordinator.reservations() == [], "the job cancels its reservations"
        assert self.coordinator.holder("build") is None, "the job releases the builder"
        assert self.coordinator.holder("prod") is None, "the job releases its board"
        left = self.bench.hold_records()
        assert left == [], f"the job leaves no hold record: {left}"
        assert self.bench.systemctl_calls() == [], "the timer is never touched"
        records = self.bench.board("prod") / "records"
        runs = [each.parent.name for each in self.bench.records("prod")]
        assert sorted(each.name for each in records.iterdir()) == runs, (
            f"records/ holds only the run folders {runs}: {sorted(records.iterdir())}"
        )
        assert (self.bench.board("prod") / "env.yaml").exists(), "no ending touches the gate"

    def test_a_ci_job_sent_sigterm_while_holding_ends_as_a_bench_fault_and_releases(self):
        """(ii) a signal to a detached job holding its board."""
        github = self.github_in_the_jobs()
        self.keep_image()
        self.layer.make(target_suite="hang")
        self.launch_ci(self.sha)
        job = self.job_in_its_target_suite()

        os.kill(job, signal.SIGTERM)
        alive = self.bench.jobs_after_waiting(seconds=30)

        assert alive == [], f"the job ends: {alive}"
        (record,) = self.bench.records("prod")
        assert re.search(r" run error$", record.read_text(), re.M), (
            "the record's result is run error"
        )
        completed = github.completed_in_jobs()
        assert completed == self.bench_fault(record), f"check 7 is a bench fault: {completed}"
        assert self.coordinator.holder("prod") is None, "the board is released"
        assert self.coordinator.reservations() == [], "no reservation is left"

    def test_a_waiting_job_sent_sigterm_ends_as_a_cancel(self):
        """(ii) a signal to a detached job waiting in its board's line."""
        self.keep_image()
        self.coordinator.hold("prod")
        self.start()
        assert self.reservation_for("prod") is not None, "the job waits for prod"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"

        os.kill(pids[0], signal.SIGTERM)
        alive = self.bench.jobs_after_waiting(seconds=30)

        assert alive == [], f"the job ends: {alive}"
        assert self.bench.systemctl_calls() == [], "the timer is left alone"
        assert self.coordinator.reservations() == [], "no reservation is left"
        (record,) = self.bench.records("prod")
        assert not re.search(r" run (passed|failed|error)$", record.read_text(), re.M), (
            "its record has no result line"
        )

    def test_cancelling_a_waiting_jobs_reservation_ends_the_job_before_it_builds(self):
        """(iii) the owner's cancel on labgrid and the waiting job meet."""
        self.coordinator.hold("build")
        self.start()
        waiting = self.reservation_for("build")
        assert waiting is not None, "the job waits for build"

        self.coordinator.cancel(waiting.token)
        alive = self.bench.jobs_after_waiting()
        self.coordinator.release("build")

        assert alive == [], f"the waiting job sees its reservation cancelled and exits: {alive}"
        assert self.steps("build") == [], "the cancelled job never ran build"

    def test_a_job_waiting_behind_a_faulting_job_runs_normally(self):
        """(iii) two jobs meet on the board's line and its hold record."""
        second = self.layer.commit("second")
        for tree in (self.builder, self.checkout):
            git(tree, "fetch", "-q", "origin")
        for sha in (self.sha, second):
            self.keep_image(sha)
        self.coordinator.hold("prod")
        self.github_in_the_jobs(pause=2, fails="GitHub is down")
        self.launch_ci(self.sha)
        assert self.reservation_for("prod") is not None, "the first job waits for prod"
        self.launch_ci(second)
        both = self.coordinator.reservations_once(lambda found: len(found) == 2)
        assert len(both) == 2, f"both jobs wait for prod: {both}"

        self.coordinator.release("prod")
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"both jobs end: {alive}"
        first = self.record_of(self.sha)
        assert re.search(r" run error$", first, re.M), f"the first job faulted: {first}"
        ran = [each.step for each in self.layer.steps() if each.head == second]
        assert ran == BOARD_STEPS, f"the second job runs its board steps: {ran}"
        record = self.record_of(second)
        assert "stage target_suite passed" in record, f"the second job's suite ran: {record}"
        assert self.coordinator.holder("prod") is None, "prod is released"
        assert self.coordinator.reservations() == [], "no reservation is left"

    def test_bench_test_starts_its_job_without_a_run_unit(self):
        """(i) `bench test` on a host whose settings have no `[run]` table."""
        settings_file().write_text(settings_file().read_text().replace(run_unit_settings(), ""))
        assert "[run]" not in settings_file().read_text(), "the settings have no [run] table"
        self.keep_image()
        self.coordinator.hold("prod")

        started = self.start()
        waiting = self.reservation_for("prod")

        assert started.returncode == 0, f"bench test exits 0 with no [run] unit: {started}"
        assert waiting is not None, "the job waits in its board's line"


class TestAnEmptyHost:
    """README "Commands" and "The job": a host that holds only its configuration.

    The ssh URL of the project is read from git's own `url.insteadOf`, so the clone comes from the
    layer mock's local origin.
    """

    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch, layer_project):
        self.coordinator, self.bench_env = coordinator, bench_clone.bench_env
        coordinator.create_place("build")
        coordinator.create_place("prod", machine=MACHINE)
        self.layer = LayerMock(tmp_path / "layer", layer_project)
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, layer_project)
        self.bench.open_board("prod")
        self.bench.serve_origin_as_github(self.layer)
        add_settings(f'[github]\nrepo = "{GITHUB_REPO}"\n')
        add_settings(run_unit_settings())
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def test_a_full_job_runs_in_trees_of_the_clone_it_makes_at_its_commit_to_a_passed_record(self):
        """(i) `bench test --set <set> <ref> -- <args>` from an empty host, run to its end."""
        sha = self.layer.sha
        builder, checkout = self.bench.root / "builder", self.bench.board("prod") / "checkout"
        self.bench_env.write_text('# the timer\'s environment\nBENCH_FROM_FILE="from it"\n')

        started = self.bench.run("test", "--board", "prod", "--set", "replay", sha, "--", "-x")
        alive = self.bench.jobs_after_waiting()

        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert alive == [], f"the job ends: {alive}"
        expected = {self.bench.clone.resolve(), builder.resolve(), checkout.resolve()}
        assert self.bench.worktrees() == expected, (
            f"the trees the job ran in are worktrees of the one clone: {self.bench.worktrees()}"
        )
        ran = [(each.step, each.cwd) for each in self.layer.steps()]
        assert ran == [(step, str(builder)) for step in BUILDER_STEPS] + [
            (step, str(checkout)) for step in BOARD_STEPS
        ], f"the builder's steps run in builder/, then the board's in its checkout: {ran}"
        heads = {each.head for each in self.layer.steps()}
        assert heads == {sha}, f"every step runs at the job's commit {sha}: {heads}"
        bundle = self.bench.image(sha) / f"update-bundle-{MACHINE}.raucb"
        assert list(bundle.parent.iterdir()) == [bundle], (
            "the image folder holds the bundle the layer's hook left in its tree, and nothing else"
        )
        (suite,) = [each for each in self.layer.steps() if each.step == "target_suite"]
        assert suite.args[suite.args.index("--bench-image") + 1] == str(bundle), (
            f"the target suite is given the kept bundle as --bench-image: {suite.args}"
        )
        assert suite.image == str(bundle), f"its bench_image fixture is the kept bundle: {suite}"
        assert suite.env.get("BENCH_SET") == "replay", f"--set reaches the suite: {suite.env}"
        assert suite.args[-1] == "-x", f"arguments after -- reach the suite last: {suite.args}"
        assert suite.env.get("BENCH_FROM_FILE") == "from it", (
            f"bench.env's value reaches the target suite: {suite.env}"
        )
        (record,) = self.bench.records("prod")
        text = record.read_text()
        run_started = next(line for line in text.splitlines() if "run started" in line)
        assert run_started.endswith(f" name=hand-prod-{sha[:7]}"), (
            f"the run started line ends with the job's labgrid name: {run_started!r}"
        )
        assert text.rstrip().endswith("run passed"), (
            f"the job's record in boards/prod/records/ ends with its result: {record}"
        )
        assert self.coordinator.reservations() == [], "the job cancels its reservations"
        assert self.coordinator.holder("build") is None, "the job releases the builder"
        assert self.coordinator.holder("prod") is None, "the job releases its board"
        left = self.bench.hold_records()
        assert left == [], f"the job leaves no hold record: {left}"
