"""One job, started by `bench test --board`, against a real labgrid coordinator and a toy layer.

A job waits in labgrid's line for the builder unless its image is kept, builds in `builder/`,
then waits for its board and tests in the board's checkout. These tests read labgrid's own
reservations and holders; labgrid's scheduling is labgrid's to test, not ours.
"""

import contextlib
import json
import os
import re
import signal
import subprocess
import threading
import time
from collections.abc import Iterator
from datetime import datetime
from pathlib import Path
from types import SimpleNamespace

import pytest
from bench_host import MACHINE, BenchHost, Coordinator, GitHub, Reservation, Step, ToyLayer, ToyWorld, eventually, until
from helpers import add_settings, git, head_sha, run_unit_settings, settings_file

from wisebench.lab import bench_run, bench_test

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
REACHED = [(outcome, last_step) for outcome, last_step, _ in ENDINGS]


class TestAJob:
    """One job against a real coordinator and a toy layer, with a builder and one board, `prod`."""

    @pytest.fixture(autouse=True)
    def _bench(
        self,
        bench_clone: SimpleNamespace,
        coordinator: Coordinator,
        tmp_path: Path,
        monkeypatch: pytest.MonkeyPatch,
        toy_world: ToyWorld,
    ) -> Iterator[None]:
        """Make the places, the toy layer and the bench host with a builder and a board.

        The bench's jobs are killed at teardown.

        Args:
            bench_clone: The fake state folder.
            coordinator: The real coordinator the places are made on.
            tmp_path: The test's own temporary directory.
            monkeypatch: Restores the environment at teardown.
            toy_world: The session's world.

        Yields:
            None: While the bench is set up.
        """
        self.coordinator = coordinator
        coordinator.create_place("build")
        coordinator.create_place("prod", machine=MACHINE)
        self.tmp, self.bench_env, self.monkeypatch = tmp_path, bench_clone.bench_env, monkeypatch
        self.layer = ToyLayer(tmp_path / "layer", toy_world)
        self.sha = self.layer.sha
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, toy_world)
        self.bench.add_builder(self.layer)
        self.bench.add_board("prod", self.layer)
        self.builder = str(bench_clone.root / "builder")
        self.checkout = str(self.bench.board("prod") / "checkout")
        add_settings(run_unit_settings())
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def start(self, *options: str, ref: str | None = None) -> subprocess.CompletedProcess[str]:
        """Run `bench test --board prod <options> <ref>`; `ref` defaults to the layer's commit.

        Args:
            *options: Options of `bench test`.
            ref: The ref to test; the layer's commit when None.

        Returns:
            The finished `bench test`.
        """
        return self.bench.run("test", "--board", "prod", *options, ref or self.sha)

    def launch(self, sha: str) -> str:
        """Start a hand job on `prod` at `sha`, as `bench test` does once it has the commit.

        Args:
            sha: The commit.

        Returns:
            The job's labgrid name.
        """
        return bench_run.launch(self.bench.root, "prod", MACHINE, sha, sha, "test")

    def launch_after_the_queue_fetch(self, sha: str) -> str:
        """Start a hand job at `sha`, a commit pushed since the clone.

        The fetch `bench test` makes when it queues a job is made first.

        Args:
            sha: The commit.

        Returns:
            The job's labgrid name.
        """
        bench_test.fetch_origin(self.bench.clone)
        return self.launch(sha)

    def launch_ci(self, sha: str) -> str:
        """Start a CI job on `prod` at `sha`, as the tick does, completing check 7.

        Args:
            sha: The commit.

        Returns:
            The job's labgrid name.
        """
        return bench_run.launch(self.bench.root, "prod", MACHINE, sha, sha, "run", check_id=7)

    def github_answers_after_a_pause(self, fails: str) -> None:
        """Fake GitHub in the jobs: each `complete` waits 2 s, then raises `fails`.

        The wait is long enough for a waiter to take a board released early.

        Args:
            fails: What each `complete` raises.
        """
        add_settings('[github]\nrepo = "acme/layer"\napp_id = 7\nprivate_key = "/unread.pem"\ncheck = "bench"\n')
        GitHub(self.monkeypatch).serve_jobs(self.tmp, pause=2, fails=fails)

    def disabled_reason(self) -> str:
        """The reason line of the board's `DISABLED`.

        Returns:
            The line.
        """
        return self.bench.disabled("prod").read_text().splitlines()[1]

    def keep_image(self) -> None:
        """Make the kept image folder of the layer's commit for the board's machine."""
        self.bench.image(self.sha).mkdir(parents=True)

    def reservation_for(self, place: str) -> Reservation | None:
        """Wait for a reservation whose filter names `place`; it, or None.

        Args:
            place: The place's name.

        Returns:
            The reservation, or None.
        """
        found = self.coordinator.reservations_once(
            lambda found: any(each.filters.get("name") == place for each in found)
        )
        return next((each for each in found if each.filters.get("name") == place), None)

    def reservation_for_now(self, place: str) -> Reservation | None:
        """The reservation whose filter names `place` at this moment, or None.

        Args:
            place: The place's name.

        Returns:
            The reservation, or None.
        """
        found = self.coordinator.reservations()
        return next((each for each in found if each.filters.get("name") == place), None)

    def record_of(self, sha: str) -> str:
        """The text of the one record whose started line names `sha` as its ref.

        Args:
            sha: The commit.

        Returns:
            The record's text.
        """
        texts = [each.read_text() for each in self.bench.records("prod")]
        (text,) = [each for each in texts if f"ref={sha}" in each]
        return text

    def steps(self, name: str) -> list[Step]:
        """The toy layer's logged steps called `name`.

        Args:
            name: The step's name.

        Returns:
            The steps.
        """
        return [each for each in self.layer.steps() if each.step == name]

    def test_bench_test_returns_while_its_job_waits_for_the_builder_at_hand_priority(self) -> None:
        """With the builder held, `bench test` returns having started a job that waits at priority -1."""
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

    def test_a_job_whose_image_is_kept_waits_for_its_board_at_hand_priority(self) -> None:
        """A job whose image is kept skips the builder and waits for its board at priority -1."""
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

    def test_a_job_releases_the_builder_before_it_waits_for_its_board(self) -> None:
        """A job that has built frees the builder while it waits for a held board."""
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
    def test_a_job_that_needs_no_build_never_waits_for_the_builder(
        self, needs_no_build: str, options: tuple[str, ...]
    ) -> None:
        """A job needing no build ends though the builder is held.

        It has its image kept, or `--skip-build`; only the board's steps run.

        Args:
            needs_no_build: Why the job needs no build.
            options: Options of `bench test`.
        """
        if not options:
            self.keep_image()
        self.coordinator.hold("build")

        self.start(*options)
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"the job ends though the builder is held ({needs_no_build}): {alive}"
        assert [each.step for each in self.layer.steps()] == BOARD_STEPS, (
            f"only the board's steps run ({needs_no_build}): {self.layer.steps()}"
        )

    def suite_versions(self) -> list[str]:
        """The `wisebench` version each job's target suite imported, oldest job first.

        Returns:
            The versions.
        """
        return [
            json.loads((log.parent / "target_suite" / "run.json").read_text())["version"]
            for log in self.bench.records("prod")
        ]

    def test_each_job_runs_its_suites_in_the_environment_its_commit_pins(self) -> None:
        """Each job's suites import the `wisebench` tag its commit pins.

        The second job syncs the first job's environment rather than making a new one.
        """
        self.start()
        self.bench.jobs_after_waiting()
        assert self.suite_versions() == ["9.9.9"], "the first job imports the tag it pins"
        kept = self.bench.board("prod") / "checkout" / ".venv" / "kept"
        kept.write_text("")
        bumped = self.layer.bump_pin("move the pin")

        self.launch_after_the_queue_fetch(bumped)
        self.bench.jobs_after_waiting()

        assert self.suite_versions() == ["9.9.9", "9.9.10"], "the bump is the version imported"
        assert kept.exists(), "the second job syncs the first job's environment, not a new one"
        for suite in ("host_suite", "target_suite"):
            for step in self.steps(suite):
                applied = step.env.get("TOY_MISE")
                assert applied == "applied", f"{suite} at {step.head[:7]} saw TOY_MISE={applied!r}, not the mise.toml's"

    def test_each_step_runs_in_its_own_tree_in_order(self) -> None:
        """The builder's steps run in `builder/`, then the board's in its checkout."""
        self.start()
        self.bench.jobs_after_waiting()

        ran = [(each.step, each.cwd) for each in self.layer.steps()]
        assert ran == [(step, self.builder) for step in BUILDER_STEPS] + [
            (step, self.checkout) for step in BOARD_STEPS
        ], f"the builder's steps run in builder/, then the board's in its checkout: {ran}"

    def test_every_step_runs_at_the_jobs_commit(self) -> None:
        """Every step runs at the job's commit, not the commit the trees were left on."""
        later = self.layer.commit("later")
        for tree in (self.builder, self.checkout):
            git(Path(tree), "fetch", "-q", "origin")
            git(Path(tree), "checkout", "-q", later)

        self.start()
        self.bench.jobs_after_waiting()

        heads = {each.head for each in self.layer.steps()}
        assert heads == {self.sha}, f"every step runs at {self.sha}, not the trees' {later}"

    def test_the_bundle_is_kept_in_the_image_folder_of_the_commit_and_machine(self) -> None:
        """What the bundle hook writes to `BENCH_IMAGE_DIR` is kept under the commit and machine."""
        self.start()
        self.bench.jobs_after_waiting()

        bundle = self.bench.image(self.sha) / "candidate.raucb"
        assert bundle.exists(), f"what the bundle hook wrote to BENCH_IMAGE_DIR is kept: {bundle}"

    def test_the_build_and_bundle_hooks_run_holding_the_builder_at_hand_priority(self) -> None:
        """The build and bundle hooks are told the bench holds `build`, at the hand job's priority and machine."""
        self.start()
        self.bench.jobs_after_waiting()
        hooks = self.steps("build") + self.steps("bundle")
        assert len(hooks) == 2, f"the build and bundle hooks ran once each: {hooks}"

        for hook in hooks:
            assert hook.env.get("BENCH_HOLDS_BUILD") == "1", (
                f"{hook.step} is told the bench holds `build`, so the layer reserves nothing: {hook.env}"
            )
            assert float(hook.env.get("BENCH_PRIORITY", "nan")) == -1, (
                f"{hook.step} gets the hand job's priority -1: {hook.env}"
            )
            assert hook.env.get("BENCH_MACHINE") == MACHINE, (
                f"{hook.step} gets the board's machine {MACHINE}: {hook.env}"
            )

    def test_the_target_suite_gets_the_boards_env_image_machine_and_priority(self) -> None:
        """The target suite gets the board's `env.yaml`, image folder, machine and priority, and no hold of `build`."""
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

    def test_set_and_pytest_arguments_reach_the_target_suite(self) -> None:
        """`--set` and the arguments after `--` reach the target suite."""
        self.bench.run("test", "--board", "prod", "--set", "replay", self.sha, "--", "-x")
        self.bench.jobs_after_waiting()

        (suite,) = self.steps("target_suite")
        assert suite.env.get("BENCH_SET") == "replay", f"--set reaches the suite: {suite.env}"
        assert suite.args[-1] == "-x", f"arguments after -- reach the suite last: {suite.args}"

    def test_a_commit_only_in_the_directory_dash_c_names_is_built_and_tested(self) -> None:
        """A commit that only the `-C` working copy holds is built and tested."""
        work = self.tmp / "work"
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

    def test_the_jobs_record_is_kept_in_its_boards_records_under_its_name(self) -> None:
        """The job's record is in its board's `records/`, its started line ending with its labgrid name."""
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

    @pytest.mark.parametrize(("outcome", "last_step"), REACHED, ids=ENDING_IDS)
    def test_a_job_ends_holding_nothing_and_reserving_nothing(self, outcome: dict[str, str], last_step: str) -> None:
        """However a job ends, no reservation, hold or hold record is left.

        Args:
            outcome: The toy layer's control file: each step's outcome.
            last_step: The step the job reaches last.
        """
        self.layer.make(**outcome)

        self.start()
        alive = self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        assert alive == [], f"the job ends: {alive}"
        assert self.coordinator.reservations() == [], "the job cancels its reservations"
        assert self.coordinator.holder("build") is None, "the job releases the builder"
        assert self.coordinator.holder("prod") is None, "the job releases its board"
        left = self.bench.hold_records()
        assert left == [], f"the job leaves no hold record: {left}"

    def test_a_job_holding_its_board_keeps_its_pid_in_the_boards_hold_record(self) -> None:
        """While a job holds its board, the board's hold record is the job's pid."""
        self.keep_image()
        self.layer.make(target_suite="hang")
        self.start()
        for attempt in eventually():
            with attempt:
                assert self.steps("target_suite"), "the job's hook runs holding prod"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"

        record = self.bench.hold_record("prod")

        assert record == f"{pids[0]}\n", f"prod's record is the job's pid {pids[0]}: {record!r}"

    @pytest.mark.parametrize(("outcome", "last_step", "fault"), ENDINGS, ids=ENDING_IDS)
    def test_only_a_bench_fault_writes_the_boards_disabled(
        self, outcome: dict[str, str], last_step: str, fault: bool
    ) -> None:
        """`DISABLED` is written for a fault and for no other ending, and the gate `env.yaml` is left alone.

        Args:
            outcome: The toy layer's control file: each step's outcome.
            last_step: The step the job reaches last.
            fault: Whether the ending is a bench fault.
        """
        self.layer.make(**outcome)

        self.start()
        self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        written = self.bench.disabled("prod").exists()
        assert written == fault, f"boards/prod/records/DISABLED written: {written}"
        assert (self.bench.board("prod") / "env.yaml").exists(), "no ending touches the gate"

    @pytest.mark.parametrize(("outcome", "last_step", "fault"), ENDINGS, ids=ENDING_IDS)
    def test_only_a_bench_fault_stops_the_ci_timer(self, outcome: dict[str, str], last_step: str, fault: bool) -> None:
        """The CI timer is stopped once for a fault and not at all for any other ending.

        Args:
            outcome: The toy layer's control file: each step's outcome.
            last_step: The step the job reaches last.
            fault: Whether the ending is a bench fault.
        """
        self.layer.make(**outcome)

        self.start()
        self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        stops = self.bench.systemctl_calls().count("--user stop bench-run.timer")
        assert stops == (1 if fault else 0), f"bench-run.timer stopped {stops} times"

    @pytest.mark.parametrize(("place", "never_ran"), [("build", "build"), ("prod", "target_suite")])
    def test_cancelling_a_waiting_jobs_reservation_ends_the_job(self, place: str, never_ran: str) -> None:
        """A job whose reservation is cancelled while it waits ends without running its next step.

        Args:
            place: The place the job waits for.
            never_ran: The step that must not run.
        """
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
    def test_bench_test_refuses_a_closed_board_and_starts_nothing(self, closed: str) -> None:
        """A board with no `env.yaml` or with a `DISABLED` file is refused with exit 2; no job or reservation is made.

        Args:
            closed: How the board is closed.
        """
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

    def test_bench_test_refuses_a_ref_that_is_not_a_commit_and_starts_nothing(self) -> None:
        """A ref that is no commit is refused with exit 2, naming the ref; no job is started."""
        self.coordinator.hold("build")

        refused = self.start(ref="no-such-ref")

        assert refused.returncode == 2, f"bench test refuses with exit 2: {refused}"
        assert refused.stderr.strip() == "BENCH ERROR: no-such-ref does not resolve to a commit", (
            f"the refusal names the ref: {refused.stderr}"
        )
        assert self.bench.jobs() == [], "no job is started"

    @pytest.mark.parametrize(
        ("fault", "reason"),
        [
            ("in its target suite", "target_suite pytest exited 3"),
            ("posting its verdict", "GitHub is down"),
        ],
    )
    def test_a_job_waiting_on_a_board_that_faults_does_not_run(self, fault: str, reason: str) -> None:
        """A second job waiting for a board that the first job faulted runs nothing and leaves no result line.

        The fault is the first job's target suite or its verdict post; `DISABLED` gives the first job's reason.

        Args:
            fault: Where the first job faults.
            reason: The reason `DISABLED` gives.
        """
        second = self.layer.commit("second")
        for tree in (self.builder, self.checkout):
            git(Path(tree), "fetch", "-q", "origin")
        for sha in (self.sha, second):
            self.bench.image(sha).mkdir(parents=True)
        self.coordinator.hold("prod")
        if fault == "in its target suite":
            self.layer.make(target_suite="fault")
            start = self.launch
        else:
            self.github_answers_after_a_pause("GitHub is down")
            start = self.launch_ci
        start(self.sha)
        assert self.reservation_for("prod") is not None, "the first job waits for prod"
        start(second)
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
        assert self.disabled_reason() == reason, f"DISABLED gives the first job's fault {reason!r}"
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
        self, options: tuple[str, ...], candidate: str | None, skip_build: str | None
    ) -> None:
        """A suite run with `--skip-build` gets no `--bench-candidate`; one whose image is kept gets the commit.

        Args:
            options: Options of `bench test`.
            candidate: Whether a candidate is expected.
            skip_build: The `BENCH_SKIP_BUILD` expected.
        """
        if not options:
            self.keep_image()

        self.start(*options)
        self.bench.jobs_after_waiting()

        (suite,) = self.steps("target_suite")
        args = suite.args
        given = args[args.index("--bench-candidate") + 1] if "--bench-candidate" in args else None
        expected = self.sha if candidate else None
        assert given == expected, f"the target suite's --bench-candidate is {given}: {args}"
        assert suite.env.get("BENCH_SKIP_BUILD") == skip_build, f"BENCH_SKIP_BUILD is {skip_build}: {suite.env}"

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
    def test_a_build_that_does_not_pass_keeps_no_image(self, outcome: dict[str, str]) -> None:
        """A build that fails, faults or is killed leaves no image folder.

        Args:
            outcome: The toy layer's control file: the failing step.
        """
        self.layer.make(**outcome)
        (last_step,) = outcome

        self.start()
        self.bench.jobs_after_waiting()
        assert self.steps(last_step), f"the job reached {last_step}"

        image = self.bench.image(self.sha)
        assert not image.exists(), f"no image is kept for a build that did not pass: {image}"

    def test_a_commit_pushed_to_origin_after_the_clone_is_fetched_when_the_job_is_queued(self) -> None:
        """`bench test` fetches origin when it queues, so a commit pushed after the clone is built and tested."""
        later = self.layer.commit("later")

        started = self.start(ref=later)
        self.bench.jobs_after_waiting()

        assert started.returncode == 0, f"bench test starts a job of {later}: {started}"
        ran = [(each.step, each.head) for each in self.layer.steps()]
        assert ran == [(step, later) for step in BUILDER_STEPS + BOARD_STEPS], (
            f"{later} was fetched into the clone at queue time and every step ran at it: {ran}"
        )

    def test_a_phase_never_fetches_so_a_commit_the_clone_lacks_ends_as_a_bench_fault(self) -> None:
        """A job launched at a commit nobody fetched ends as a bench fault: no step runs and the builder is released."""
        later = self.layer.commit("later")

        self.launch(later)
        self.bench.jobs_after_waiting()

        assert self.bench.disabled("prod").exists(), "the board is DISABLED"
        assert self.layer.steps() == [], f"no step runs at a commit nobody fetched: {self.layer.steps()}"
        stops = self.bench.systemctl_calls().count("--user stop bench-run.timer")
        assert stops == 1, f"bench-run.timer is stopped once: {stops}"
        assert self.coordinator.holder("build") is None, "the builder is released"

    def test_disabled_holds_the_time_and_the_faults_first_line(self) -> None:
        """`DISABLED` is a time line with its zone and a reason line."""
        self.layer.make(target_suite="fault")

        self.start()
        self.bench.jobs_after_waiting()

        lines = self.bench.disabled("prod").read_text().splitlines()
        assert len(lines) == 2, f"DISABLED is a time line and a reason line: {lines}"
        assert datetime.fromisoformat(lines[0]).utcoffset() is not None, (
            f"its first line is when, with its zone: {lines[0]!r}"
        )
        assert lines[1] == "target_suite pytest exited 3", f"the reason: {lines[1]!r}"

    def test_a_fault_whose_timer_will_not_stop_still_disables_and_releases(self) -> None:
        """A fault still disables the board and releases it when `systemctl` fails."""
        self.bench.make_systemctl_fail()
        self.layer.make(target_suite="fault")

        self.start()
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"the job ends: {alive}"
        assert self.bench.disabled("prod").exists(), "the board is disabled"
        assert self.coordinator.holder("prod") is None, "the board is released"
        assert self.coordinator.reservations() == [], "no reservation is left"

    def test_a_job_sent_sigterm_ends_as_a_bench_fault(self) -> None:
        """SIGTERM to a job in its target suite ends it as a fault, reason `terminated`, with the board released."""
        self.keep_image()
        self.layer.make(target_suite="hang")
        self.start()
        for attempt in eventually():
            with attempt:
                assert self.steps("target_suite"), "the job is in its target suite"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"
        os.kill(pids[0], signal.SIGTERM)

        alive = self.bench.jobs_after_waiting(seconds=30)

        assert alive == [], f"the job ends: {alive}"
        assert self.disabled_reason() == "terminated", f"the reason: {self.disabled_reason()!r}"
        stops = self.bench.systemctl_calls().count("--user stop bench-run.timer")
        assert stops == 1, f"bench-run.timer is stopped once: {stops}"
        assert self.coordinator.holder("prod") is None, "the board is released"
        assert self.coordinator.reservations() == [], "no reservation is left"

    def test_bench_env_reaches_the_steps_with_its_quotes_removed(self) -> None:
        """A quoted value in `bench.env` reaches the steps' environment unquoted."""
        self.bench_env.write_text('# the timer\'s environment\nBENCH_FROM_FILE="from it"\n')

        self.start()
        self.bench.jobs_after_waiting()

        (suite,) = self.steps("target_suite")
        assert suite.env.get("BENCH_FROM_FILE") == "from it", f"bench.env's value: {suite.env}"

    def test_a_job_without_bench_env_ends_as_a_bench_fault(self) -> None:
        """A job whose `bench.env` is gone ends as a fault naming it; no step runs."""
        self.bench_env.unlink()

        self.start()
        self.bench.jobs_after_waiting()

        assert self.disabled_reason().startswith("cannot read "), (
            f"DISABLED names the unreadable bench.env: {self.disabled_reason()!r}"
        )
        assert self.layer.steps() == [], "no step runs"

    @pytest.mark.parametrize("broken", ["no [run] unit", "labgrid cannot be reached", "the place has no machine tag"])
    def test_bench_test_refuses_with_exit_2_when_it_cannot_start_a_job(self, broken: str) -> None:
        """`bench test` exits 2 with one `BENCH ERROR` line, starting nothing, when it cannot start a job.

        Args:
            broken: What is wrong.
        """
        if broken == "no [run] unit":
            settings_file().write_text(settings_file().read_text().replace(run_unit_settings(), ""))
        elif broken == "labgrid cannot be reached":
            self.monkeypatch.setenv("LG_COORDINATOR", "127.0.0.1:1")
        else:
            self.coordinator.create_place("bare")
            self.bench.add_board("bare", self.layer)

        refused = self.bench.run("test", "--board", "bare" if broken.startswith("the place") else "prod", self.sha)

        assert refused.returncode == 2, f"bench test refuses with exit 2 ({broken}): {refused}"
        lines = refused.stderr.splitlines()
        refusals = [line for line in lines if line.startswith("BENCH ERROR: ")]
        assert len(refusals) == 1, f"the bench refuses, saying why: {refused.stderr}"
        assert self.bench.jobs() == [], f"no job is started ({broken})"

    def test_two_jobs_of_one_commit_and_machine_build_it_once(self) -> None:
        """Two jobs of one commit and machine build it once; the second finds the first's image and skips its build."""
        self.coordinator.hold("build")
        self.start()
        self.start()
        both = self.coordinator.reservations_once(lambda found: len(found) == 2)
        assert len(both) == 2, f"both jobs wait for the builder: {both}"

        self.coordinator.release("build")
        alive = self.bench.jobs_after_waiting()

        assert alive == [], f"both jobs end: {alive}"
        assert len(self.steps("build")) == 1, f"the build ran once: {self.steps('build')}"
        assert self.bench.image(self.sha).exists(), "the image is kept"
        assert not self.bench.disabled("prod").exists(), "no fault disabled prod"
        assert self.bench.systemctl_calls() == [], "the timer was never stopped"
        records = [each.read_text() for each in self.bench.records("prod")]
        skipped = [text for text in records if "stage build skipped" in text]
        assert len(skipped) == 1, "the second job found the first one's image and skipped its build"

    def test_a_job_killed_outright_keeps_the_builder_until_it_is_kicked(self) -> None:
        """A job killed outright still holds the builder under its name until a kick.

        The next job then passes and keeps a clean image, not the killed build's leftovers.
        """
        self.layer.make(host_suite="killed")
        self.start()
        self.bench.jobs_after_waiting()
        held = self.coordinator.holder("build")
        assert held is not None and held.endswith(f"/hand-prod-{self.sha[:7]}"), (
            f"the killed job's name still holds the builder: {held}"
        )

        self.coordinator.client("-p", "build", "release", "--kick")
        partial = self.bench.image(self.sha).with_name(f"{MACHINE}.partial")
        partial.mkdir(parents=True, exist_ok=True)
        (partial / "planted").write_text("left by the killed build\n")
        self.layer.make()
        self.start()
        alive = self.bench.jobs_after_waiting(seconds=150)

        assert alive == [], f"the second job ends: {alive}"
        newest = self.bench.records("prod")[-1].read_text()
        assert newest.rstrip().endswith("run passed"), f"the second job passes: {newest}"
        assert self.bench.image(self.sha).exists(), "its image is kept"
        assert not (self.bench.image(self.sha) / "planted").exists(), (
            "the kept image is the new build's, not the killed build's leftovers"
        )

    def test_a_waiting_job_sent_sigterm_ends_as_a_cancel(self) -> None:
        """SIGTERM to a job waiting for its board ends it with no result line and no fault."""
        self.keep_image()
        self.coordinator.hold("prod")
        self.start()
        assert self.reservation_for("prod") is not None, "the job waits for prod"
        pids = until(self.bench.job_pids, bool, 30)
        assert len(pids) == 1, f"one job is running: {pids}"

        os.kill(pids[0], signal.SIGTERM)
        alive = self.bench.jobs_after_waiting(seconds=30)

        assert alive == [], f"the job ends: {alive}"
        assert not self.bench.disabled("prod").exists(), "a job that held nothing faults nothing"
        assert self.bench.systemctl_calls() == [], "the timer is left alone"
        assert self.coordinator.reservations() == [], "no reservation is left"
        (record,) = self.bench.records("prod")
        assert not re.search(r" run (passed|failed|error)$", record.read_text(), re.M), "its record has no result line"

    def test_a_waiting_job_that_loses_the_coordinator_ends_as_a_cancel(self) -> None:
        """A job waiting for its board ends with no fault when the coordinator goes away."""
        self.keep_image()
        self.coordinator.hold("prod")
        self.start()
        assert self.reservation_for("prod") is not None, "the job waits for prod"

        self.coordinator.stop()
        alive = self.bench.jobs_after_waiting(seconds=60)

        assert alive == [], f"the job ends: {alive}"
        assert not self.bench.disabled("prod").exists(), "a job that held nothing faults nothing"
        assert self.bench.systemctl_calls() == [], "the timer is left alone"

    def test_a_job_that_overruns_its_build_stops_the_build_before_it_releases_the_builder(self) -> None:
        """A build that overruns has its child sent SIGTERM, and the next build starts after that child exits."""
        later = self.layer.commit("later")
        self.layer.make(build="overrun with a child")
        self.coordinator.hold("build")
        self.launch(self.sha)
        assert self.reservation_for("build") is not None, "the first job waits for the builder"
        self.launch_after_the_queue_fetch(later)
        both = self.coordinator.reservations_once(lambda found: len(found) == 2)
        assert len(both) == 2, f"both jobs wait for the builder: {both}"

        self.coordinator.release("build")
        alive = self.bench.jobs_after_waiting(seconds=120)

        assert alive == [], f"both jobs end: {alive}"
        events = dict(self.layer.child_events())
        assert "term" in events, f"the overrun build's child got SIGTERM: {events}"
        (second_build,) = [each for each in self.steps("build") if each.head == later]
        assert second_build.time > events.get("exit", float("inf")), (
            "the next build starts only after the overrun build's child has exited"
        )


class TestJobNames:
    """A job's labgrid name carries its kind and the start of its sha."""

    @pytest.mark.parametrize(("kind", "board"), [("test", "prod"), ("run", "zero"), ("run", "my-board")])
    def test_a_jobs_name_gives_back_its_kind_and_sha7(self, kind: str, board: str) -> None:
        """A job's labgrid name parses back to its kind and the first 7 characters of its sha.

        Args:
            kind: `test` or `run`.
            board: The board's name.
        """
        sha = "5585caf" + "0" * 33

        parsed = bench_run.parse_name(bench_run.job_name(kind, board, sha))

        assert parsed == (kind, "5585caf"), f"the name of a {kind} job on {board} reads {parsed}"

    @pytest.mark.parametrize("name", ["alice", "hand-zero", "ci-zero", "nightly-zero-5585caf"])
    def test_a_name_no_job_gave_reads_as_by_hand_with_no_sha(self, name: str) -> None:
        """A name that is not a job's reads as a hand job with no sha.

        Args:
            name: A labgrid user name.
        """
        parsed = bench_run.parse_name(name)

        assert parsed == ("test", ""), f"{name!r} reads {parsed}"


class TestTheHoldLimit:
    """A job's hold of a place is bounded by `HOLD_LIMIT`; its wait in the line is not."""

    @pytest.fixture(autouse=True)
    def _job(
        self, bench_clone: SimpleNamespace, coordinator: Coordinator, monkeypatch: pytest.MonkeyPatch
    ) -> Iterator[None]:
        """Make the builder place and a `Job`, with a one-second hold limit and a handler counting alarms.

        Args:
            bench_clone: The fake state folder.
            coordinator: The real coordinator the place is made on.
            monkeypatch: Restores the environment and the limit at teardown.

        Yields:
            None: While the handler is set; it is restored at teardown.
        """
        self.coordinator = coordinator
        coordinator.create_place("build")
        board = bench_clone.root / "boards" / "prod"
        (board / "records").mkdir(parents=True)
        (board / "env.yaml").write_text("targets: {}\n")
        add_settings(run_unit_settings())
        monkeypatch.setattr(bench_run, "HOLD_LIMIT", 1)
        sha = "a" * 40
        self.job = bench_run.Job(str(bench_clone.root), "prod", MACHINE, sha, sha, "test", None, None, False, None, [])
        monkeypatch.setenv("LG_USERNAME", self.job.name)
        self.alarms: list[int] = []
        previous = signal.signal(signal.SIGALRM, lambda *_: self.alarms.append(1))
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(signal.signal, signal.SIGALRM, previous)
            cleanup.callback(signal.alarm, 0)
            yield

    def test_holding_a_place_longer_than_the_limit_raises_the_alarm(self) -> None:
        """Holding the builder past the limit raises the alarm once."""
        with self.job._holding("builder"):
            time.sleep(2)

        assert self.alarms == [1], f"the alarm went off once: {self.alarms}"

    def test_waiting_in_the_line_does_not_count_against_the_limit(self) -> None:
        """Time spent waiting for the builder raises no alarm."""
        self.coordinator.hold("build")
        releasing = threading.Timer(2.5, self.coordinator.release, args=("build",))
        releasing.start()

        with self.job._holding("builder"):
            pass
        releasing.join()

        assert self.alarms == [], f"no alarm for the time spent waiting: {self.alarms}"

    def test_the_alarm_is_cleared_when_the_place_is_released(self) -> None:
        """Leaving the hold clears the alarm."""
        with self.job._holding("builder"):
            pass

        left = signal.alarm(0)

        assert left == 0, f"no alarm is left set after the hold, {left} s were"
