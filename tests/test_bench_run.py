"""One job, started by `bench test --board`, against a real labgrid coordinator and a toy layer.

A job waits in labgrid's line for the builder unless its image is kept, builds in `builder/`,
then waits for its board and tests in the board's checkout. These tests read labgrid's own
reservations and holders; labgrid's scheduling is labgrid's to test, not ours.
"""

import contextlib
import re

import pytest
from bench_host import MACHINE, BenchHost, ToyLayer
from helpers import add_settings, git, head_sha, run_unit_settings

BUILDER_STEPS = ["precondition", "build", "bundle", "host_suite"]
BOARD_STEPS = ["precondition", "target_suite"]
ENDINGS = [
    ({}, "target_suite", False),
    ({"build": "fail"}, "build", False),
    ({"target_suite": "fail"}, "target_suite", False),
    ({"host_suite": "fault"}, "host_suite", True),
    ({"target_suite": "fault"}, "target_suite", True),
    ({"target_suite": "overrun"}, "target_suite", True),
]
ENDING_IDS = [
    "passed",
    "build failed",
    "target suite failed",
    "fault building",
    "fault testing",
    "overran",
]


class TestAJob:
    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch):
        self.coordinator = coordinator
        coordinator.create_place("build")
        coordinator.create_place("prod", machine=MACHINE)
        self.layer = ToyLayer(tmp_path / "layer")
        self.sha = self.layer.sha
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch)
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

    def keep_image(self):
        """Make the kept image folder of the layer's commit for the board's machine."""
        self.bench.image(self.sha).mkdir(parents=True)

    def reservation_for(self, place):
        """Wait for a reservation whose filter names `place`; it, or None."""
        found = self.coordinator.reservations_once(
            lambda found: any(each.filters.get("name") == place for each in found)
        )
        return next((each for each in found if each.filters.get("name") == place), None)

    def reservation_for_now(self, place):
        """The reservation whose filter names `place` at this moment, or None."""
        found = self.coordinator.reservations()
        return next((each for each in found if each.filters.get("name") == place), None)

    def record_of(self, sha):
        """The text of the one record whose started line names `sha` as its ref."""
        texts = [each.read_text() for each in self.bench.records("prod")]
        (text,) = [each for each in texts if f"ref={sha}" in each]
        return text

    def steps(self, name):
        """The toy layer's logged steps called `name`."""
        return [each for each in self.layer.steps() if each.step == name]

    def test_bench_test_returns_while_its_job_waits_for_the_builder_at_hand_priority(self):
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

    def test_a_job_whose_image_is_kept_waits_for_its_board_at_hand_priority(self):
        self.keep_image()
        self.coordinator.hold("prod")

        started = self.start()
        assert started.returncode == 0, f"bench test exits 0 having started the job: {started}"
        waiting = self.reservation_for("prod")

        assert waiting is not None, "the job reserves its board's place `prod`"
        assert waiting.prio == -1, f"a hand job waits at priority -1, not {waiting.prio}"
        assert waiting.user == f"hand-prod-{self.sha[:7]}", (
            f"the job's labgrid name says what it is, not {waiting.user!r}"
        )

    def test_a_job_releases_the_builder_before_it_waits_for_its_board(self):
        self.coordinator.hold("prod")

        self.start()
        waiting = self.reservation_for("prod")

        assert waiting is not None, "the job reaches its board's line"
        assert self.coordinator.holder("build") is None, "the builder is free while it waits"
        assert self.reservation_for_now("build") is None, "the job no longer waits for the builder"

    @pytest.mark.parametrize(
        ("needs_no_build", "options"),
        [("its image is kept", ()), ("--skip-build", ("--skip-build",))],
    )
    def test_a_job_that_needs_no_build_never_waits_for_the_builder(self, needs_no_build, options):
        if not options:
            self.keep_image()
        self.coordinator.hold("build")

        self.start(*options)
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"the job ends though the builder is held ({needs_no_build}): {alive}"
        assert [each.step for each in self.layer.steps()] == BOARD_STEPS, (
            f"only the board's steps run ({needs_no_build}): {self.layer.steps()}"
        )

    def test_each_step_runs_in_its_own_tree_in_order(self):
        self.start()
        self.bench.jobs_after_waiting()

        ran = [(each.step, each.cwd) for each in self.layer.steps()]
        assert ran == [(step, self.builder) for step in BUILDER_STEPS] + [
            (step, self.checkout) for step in BOARD_STEPS
        ], f"the builder's steps run in builder/, then the board's in its checkout: {ran}"

    def test_every_step_runs_at_the_jobs_commit(self):
        self.start()
        self.bench.jobs_after_waiting()

        heads = {each.head for each in self.layer.steps()}
        assert heads == {self.sha}, f"every step runs at {self.sha}, not {heads}"

    def test_the_bundle_is_kept_in_the_image_folder_of_the_commit_and_machine(self):
        self.start()
        self.bench.jobs_after_waiting()

        bundle = self.bench.image(self.sha) / "candidate.raucb"
        assert bundle.exists(), f"what the bundle hook wrote to BENCH_IMAGE_DIR is kept: {bundle}"

    def test_the_build_and_bundle_hooks_run_holding_the_builder_at_hand_priority(self):
        self.start()
        self.bench.jobs_after_waiting()
        hooks = self.steps("build") + self.steps("bundle")
        assert len(hooks) == 2, f"the build and bundle hooks ran once each: {hooks}"

        for hook in hooks:
            assert hook.env.get("BENCH_HOLDS_BUILD") == "1", (
                f"{hook.step} is told the bench holds `build`, so the layer reserves nothing: "
                f"{hook.env}"
            )
            assert float(hook.env.get("BENCH_PRIORITY", "nan")) == -1, (
                f"{hook.step} gets the hand job's priority -1: {hook.env}"
            )
            assert hook.env.get("BENCH_MACHINE") == MACHINE, (
                f"{hook.step} gets the board's machine {MACHINE}: {hook.env}"
            )

    def test_the_target_suite_gets_the_boards_env_image_machine_and_priority(self):
        self.start()
        self.bench.jobs_after_waiting()

        (suite,) = self.steps("target_suite")
        lg_env = suite.args[suite.args.index("--lg-env") + 1]
        assert lg_env == str(self.bench.board("prod") / "env.yaml"), (
            f"the target suite takes the board's env from boards/prod/env.yaml, not {lg_env}"
        )
        assert suite.env.get("BENCH_IMAGE_DIR") == str(self.bench.image(self.sha)), (
            f"the target suite installs from images/<commit>/<machine>/: {suite.env}"
        )
        assert suite.env.get("BENCH_MACHINE") == MACHINE, (
            f"the target suite gets the board's machine {MACHINE}: {suite.env}"
        )
        assert float(suite.env.get("BENCH_PRIORITY", "nan")) == -1, (
            f"the target suite's own builds wait at the job's priority -1: {suite.env}"
        )
        assert suite.env.get("BENCH_HOLDS_BUILD") != "1", (
            f"the target suite's own builds wait in the builder's line: {suite.env}"
        )

    def test_set_and_pytest_arguments_reach_the_target_suite(self):
        self.bench.run("test", "--board", "prod", "--set", "replay", self.sha, "--", "-x")
        self.bench.jobs_after_waiting()

        (suite,) = self.steps("target_suite")
        assert suite.env.get("BENCH_SET") == "replay", f"--set reaches the suite: {suite.env}"
        assert suite.args[-1] == "-x", f"arguments after -- reach the suite last: {suite.args}"

    def test_a_commit_only_in_the_directory_dash_c_names_is_built_and_tested(self, tmp_path):
        work = tmp_path / "work"
        self.layer.clone_to(work)
        (work / "change.txt").write_text("unpushed\n")
        git(work, "add", "change.txt")
        git(work, "-c", "user.email=a@b.invalid", "-c", "user.name=a", "commit", "-q", "-m", "x")
        unpushed = head_sha(work)

        self.start("-C", str(work), ref=unpushed)
        self.bench.jobs_after_waiting()

        heads = {each.head for each in self.layer.steps()}
        assert heads == {unpushed}, f"every step runs at the commit only {work} holds: {heads}"
        assert len(self.steps("target_suite")) == 1, "the job reaches its target suite"

    def test_the_jobs_record_is_kept_in_its_boards_records_under_its_name(self):
        self.start()
        self.bench.jobs_after_waiting()

        (record,) = self.bench.records("prod")
        text = record.read_text()
        started = next(line for line in text.splitlines() if "run started" in line)
        assert started.endswith(f" name=hand-prod-{self.sha[:7]}"), (
            f"the run started line ends with the job's labgrid name: {started!r}"
        )
        assert text.rstrip().endswith("run passed"), (
            f"the job's record in boards/prod/records/ ends with its result: {record}"
        )

    @pytest.mark.parametrize(("outcome", "last_step", "fault"), ENDINGS, ids=ENDING_IDS)
    def test_a_job_ends_holding_nothing_and_reserving_nothing(self, outcome, last_step, fault):
        self.layer.make(**outcome)

        self.start()
        alive = self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        assert alive == [], f"the job ends: {alive}"
        assert self.coordinator.reservations() == [], "the job cancels its reservations"
        assert self.coordinator.holder("build") is None, "the job releases the builder"
        assert self.coordinator.holder("prod") is None, "the job releases its board"

    @pytest.mark.parametrize(("outcome", "last_step", "fault"), ENDINGS, ids=ENDING_IDS)
    def test_only_a_bench_fault_writes_the_boards_disabled(self, outcome, last_step, fault):
        self.layer.make(**outcome)

        self.start()
        self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        written = self.bench.disabled("prod").exists()
        assert written == fault, f"boards/prod/records/DISABLED written: {written}"

    @pytest.mark.parametrize(("outcome", "last_step", "fault"), ENDINGS, ids=ENDING_IDS)
    def test_only_a_bench_fault_stops_the_ci_timer(self, outcome, last_step, fault):
        self.layer.make(**outcome)

        self.start()
        self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        stops = self.bench.systemctl_calls().count("--user stop bench-run.timer")
        assert stops == (1 if fault else 0), f"bench-run.timer stopped {stops} times"

    @pytest.mark.parametrize(("place", "never_ran"), [("build", "build"), ("prod", "target_suite")])
    def test_cancelling_a_waiting_jobs_reservation_ends_the_job(self, place, never_ran):
        if place == "prod":
            self.keep_image()
        self.coordinator.hold(place)
        self.start()
        waiting = self.reservation_for(place)
        assert waiting is not None, f"the job waits for {place}"

        self.coordinator.cancel(waiting.token)
        alive = self.bench.jobs_after_waiting()
        self.coordinator.release(place)

        assert alive == [], f"the waiting job sees its reservation cancelled and exits: {alive}"
        assert self.steps(never_ran) == [], f"the cancelled job never ran {never_ran}"

    @pytest.mark.parametrize("closed", ["env.yaml is out", "the board is DISABLED"])
    def test_bench_test_refuses_a_closed_board_and_starts_nothing(self, closed):
        if closed == "env.yaml is out":
            (self.bench.board("prod") / "env.yaml").unlink()
        else:
            self.bench.disabled("prod").parent.mkdir(parents=True, exist_ok=True)
            self.bench.disabled("prod").write_text("a fault\n")
        self.coordinator.hold("build")
        self.coordinator.hold("prod")

        refused = self.start()

        assert refused.returncode == 2, f"bench test refuses with exit 2 ({closed}): {refused}"
        assert refused.stderr.startswith("BENCH ERROR: "), f"the bench refuses: {refused.stderr}"
        assert self.bench.jobs() == [], f"no job is started ({closed})"
        assert self.coordinator.reservations() == [], f"nothing waits in labgrid ({closed})"

    def test_bench_test_refuses_a_ref_that_is_not_a_commit_and_starts_nothing(self):
        self.coordinator.hold("build")

        refused = self.start(ref="no-such-ref")

        assert refused.returncode == 2, f"bench test refuses with exit 2: {refused}"
        assert refused.stderr.strip() == "BENCH ERROR: no-such-ref does not resolve to a commit", (
            f"the refusal names the ref: {refused.stderr}"
        )
        assert self.bench.jobs() == [], "no job is started"

    def test_a_job_waiting_on_a_board_that_faults_does_not_run(self):
        second = self.layer.commit("second")
        for tree in (self.builder, self.checkout):
            git(tree, "fetch", "-q", "origin")
        for sha in (self.sha, second):
            self.bench.image(sha).mkdir(parents=True)
        self.layer.make(target_suite="fault")
        self.coordinator.hold("prod")
        self.start()
        assert self.reservation_for("prod") is not None, "the first job waits for prod"
        self.start(ref=second)
        both = self.coordinator.reservations_once(lambda found: len(found) == 2)
        assert len(both) == 2, f"both jobs wait for prod: {both}"

        self.coordinator.release("prod")
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"both jobs end: {alive}"
        ran = [each.step for each in self.layer.steps() if each.head == second]
        assert ran == [], f"the second job runs nothing on the faulted board: {ran}"
        record = self.record_of(second)
        assert "stage checkout" not in record, "the second job never checks out on the board"
        assert not re.search(r" run (passed|failed|error)$", record, re.M), (
            f"the second job's record has no result line: {record}"
        )
        assert self.bench.disabled("prod").exists(), "the first job's fault disabled prod"
        stops = self.bench.systemctl_calls().count("--user stop bench-run.timer")
        assert stops == 1, f"bench-run.timer is stopped once, by the first job: {stops}"
        assert self.coordinator.holder("prod") is None, "prod is released"
        assert self.coordinator.reservations() == [], "no reservation is left"

    @pytest.mark.parametrize(
        ("options", "candidate", "skip_build"),
        [((), "the commit", None), (("--skip-build",), None, "true")],
        ids=["its image is kept", "--skip-build"],
    )
    def test_only_skip_build_runs_the_target_suite_without_a_candidate(
        self, options, candidate, skip_build
    ):
        if not options:
            self.keep_image()

        self.start(*options)
        self.bench.jobs_after_waiting()

        (suite,) = self.steps("target_suite")
        args = suite.args
        given = args[args.index("--bench-candidate") + 1] if "--bench-candidate" in args else None
        expected = self.sha if candidate else None
        assert given == expected, f"the target suite's --bench-candidate is {given}: {args}"
        assert suite.env.get("BENCH_SKIP_BUILD") == skip_build, (
            f"BENCH_SKIP_BUILD is {skip_build}: {suite.env}"
        )

    @pytest.mark.parametrize(
        "outcome",
        [
            {"build": "fail"},
            {"host_suite": "fail"},
            {"host_suite": "fault"},
            {"host_suite": "killed"},
        ],
        ids=["build failed", "host suite failed", "fault in the host suite", "killed building"],
    )
    def test_a_build_that_does_not_pass_keeps_no_image(self, outcome):
        self.layer.make(**outcome)
        (last_step,) = outcome

        self.start()
        self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        image = self.bench.image(self.sha)
        assert not image.exists(), f"no image is kept for a build that did not pass: {image}"
