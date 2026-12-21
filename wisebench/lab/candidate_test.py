"""`Candidate.run` and the helpers a job shares.

Covered here: the steps of a run, its record, its post and its failures; the builder phase; the
start probe; `_run_suite` and `_run_step`; the git helpers `resolve`, `preview` and `fetch_from`;
the tree functions `make_worktree` and `checkout_commit`; and `keep_bundles`.
"""

import contextlib
import functools
import os
import re
import shlex
import shutil
import signal
import subprocess
import sys
import sysconfig
import tempfile
from dataclasses import dataclass, field
from pathlib import Path
from typing import NamedTuple

import pytest
from helpers import (
    MACHINE,
    a_job,
    git,
    has_commit,
    head_sha,
    hold,
    leave_bundle,
    repo_with_one_commit,
    source_repo,
    worktrees,
    write_bench_toml,
    write_lg_env,
    write_suite,
)
from tenacity import Retrying, stop_after_delay, wait_fixed

from wisebench.lab import candidate
from wisebench.lab.labgrid_adapter import Cancelled

SHA = "deadbeef"
SYNC = ["mise", "exec", "--", "uv", "sync", "--locked"]
STEPS = ("precondition", "build", "bundle", "host_suite", "board precondition", "target_suite")
TIMESTAMP = r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00"


class Record:
    """The one run folder a job writes under `records`, read back."""

    def __init__(self, records):
        """Read the run folder under `records` once a job has written it."""
        self.records = records

    @property
    def folder(self):
        """The run's own folder, the one holding `bench.log`."""
        return next(self.records.rglob("bench.log")).parent

    def lines(self):
        """Every line of the run's `bench.log`."""
        return (self.folder / "bench.log").read_text().splitlines()

    def markers(self):
        """The run's `bench:` lines, their timestamps stripped."""
        return [
            re.sub(r"^bench: \S+ ", "", line) for line in self.lines() if line.startswith("bench: ")
        ]


class Call(NamedTuple):
    """One recorded subprocess: its command, a hook's shell string or an argument list, and env."""

    command: str | list
    env: dict | None

    @property
    def is_git(self):
        """Whether it is a git command."""
        return isinstance(self.command, list) and self.command[:1] == ["git"]

    @property
    def is_sync(self):
        """Whether it is the candidate environment's `uv sync`."""
        return isinstance(self.command, list) and self.command[:4] == ["mise", "exec", "--", "uv"]

    @property
    def is_probe(self):
        """Whether it is the start probe: the candidate's `pytest --help`."""
        return (
            isinstance(self.command, list)
            and self.command[:3] == ["mise", "exec", "--"]
            and self.command[-1] == "--help"
        )

    @property
    def name(self):
        """A hook's command, or the path of the suite pytest runs."""
        return self.command if isinstance(self.command, str) else self.command[6]

    def given(self, flag):
        """The value the command gives `flag`; None when it is not given."""
        if flag not in self.command:
            return None
        return self.command[self.command.index(flag) + 1]


def suite_command(tree, suite):
    """The first words of a suite's command: pytest in the tree's own environment, under mise."""
    return ["mise", "exec", "--", str(tree / ".venv" / "bin" / "python"), "-m", "pytest", suite]


def probe_command(tree):
    """The start probe's command for `tree`: its own pytest's `--help`, with the plugins loaded."""
    return [
        "mise",
        "exec",
        "--",
        str(tree / ".venv" / "bin" / "python"),
        "-m",
        "pytest",
        "--rootdir",
        str(tree),
        "-o",
        "addopts=",
        "--help",
    ]


@dataclass
class Posted:
    """One call to the recorder's `post`.

    Attributes:
        outcome (BaseException | None): What it was told.
        run_dir (pathlib.Path): The folder it was given.
        markers (list[str]): The record's `bench:` lines when it was called.
    """

    outcome: BaseException | None
    run_dir: Path
    markers: list = field(default_factory=list)


class PostRecorder:
    """The `post` and `holding` a run is given, both appending to one `events` list.

    Attributes:
        events (list[str]): `released` when a held phase ends, `posted` at each post, in order.
        phases (list[str]): `hold <phase>` as a phase is held and `release <phase>` as it ends,
            in order.
        posted (list[Posted]): Each post, in order.
        failures (list[OSError]): What the posts raised, in order; empty unless `raises` is set.
        raises (bool): Whether every post raises `OSError("post failed <n>")`.
    """

    def __init__(self, record):
        """Record the posts of the run whose record is `record`; posts succeed."""
        self.record = record
        self.events, self.phases, self.posted, self.failures, self.raises = [], [], [], [], False

    def post(self, outcome, run_dir):
        """Record the call, then raise if `raises` is set."""
        self.events.append("posted")
        self.posted.append(Posted(outcome, run_dir, self.record.markers()))
        if self.raises:
            self.failures.append(OSError(f"post failed {len(self.posted)}"))
            raise self.failures[-1]

    @contextlib.contextmanager
    def holding(self, phase):
        """Hold nothing; note the hold, and the release when the phase's body ends."""
        self.phases.append(f"hold {phase}")
        try:
            yield
        finally:
            self.events.append("released")
            self.phases.append(f"release {phase}")


@contextlib.contextmanager
def cancelled(phase):
    """A `holding` whose wait is cancelled."""
    raise Cancelled(f"{phase} cancelled while waiting")
    yield


class StubbedRunCase:
    """Jobs of commit `SHA` in `tmp_path`, the working directory, whose subprocesses pass unrun.

    Every `subprocess.run` and `_run_step` call is recorded in `calls`, in order, as a `Call`.
    """

    @pytest.fixture(autouse=True)
    def _stubbed(self, monkeypatch, tmp_path):
        monkeypatch.chdir(tmp_path)
        self.monkeypatch, self.tmp_path = monkeypatch, tmp_path
        self.record = Record(tmp_path / "records")
        self.calls = []
        monkeypatch.setattr(candidate.subprocess, "run", self._run)
        monkeypatch.setattr(candidate, "_run_step", self._step)

    def _run(self, command, **kwargs):
        recorded = command if isinstance(command, str) else list(command)
        self.calls.append(Call(recorded, kwargs.get("env")))
        if isinstance(command, list) and command[:2] == ["git", "rev-parse"]:
            return subprocess.CompletedProcess(command, 0, stdout=f"{SHA}\n")
        if isinstance(command, list) and command[:2] == ["git", "status"]:
            return subprocess.CompletedProcess(command, 0, stdout="")
        return subprocess.CompletedProcess(command, 0)

    def _step(self, command, **kwargs):
        self.calls.append(
            Call(command if isinstance(command, str) else list(command), kwargs.get("env"))
        )
        return 0

    def stubbed_job(self, hooks=None, **options):
        """A job whose `bench.toml` runs `hooks`, each `true` by default.

        Args:
            hooks (dict[str, str] | None): The commands of `bench.toml`'s hooks.
            **options: As `a_job` takes them.
        """
        write_bench_toml(self.tmp_path, **(hooks or {}))
        return a_job(self.tmp_path, sha=SHA, **options)

    def run(self, job, args=(), holding=hold):
        """Run `job` with the board's env file, `<tmp_path>/env.yaml`, and the pytest `args`."""
        job.run(str(self.tmp_path / "env.yaml"), list(args), holding=holding)

    def steps(self):
        """The recorded hooks and suites, without the git calls and the environment's."""
        return [call for call in self.calls if not (call.is_git or call.is_sync or call.is_probe)]

    def named_steps(self):
        """Each recorded hook and suite by its name in `STEPS`."""
        return dict(zip(STEPS, self.steps(), strict=True))

    def git_calls(self, subcommand):
        """The places in `calls` of each `git <subcommand>`."""
        return [i for i, call in enumerate(self.calls) if call.command[:2] == ["git", subcommand]]


class TestAStubbedRun(StubbedRunCase):
    """README "The job": a run checks out each phase, then runs its hooks and its suite."""

    @pytest.fixture(autouse=True)
    def _job(self, _stubbed):
        self.monkeypatch.delenv("PYTHONUNBUFFERED", raising=False)

    def run_with_arguments(self, **options):
        """Run a job with the pytest arguments `-k x`, its own environment method running."""
        self.run(self.stubbed_job(runs_environment_method=True, **options), args=["-k", "x"])

    def test_each_phase_checks_out_its_commit_then_runs_its_steps_in_order(self):
        self.run_with_arguments()

        steps = self.named_steps()
        checkouts = self.git_calls("checkout")
        resolved = self.git_calls("rev-parse")
        assert resolved == [], f"the pinned commit is not resolved again: {resolved}"
        checked = self.git_calls("status")
        assert checked != [], f"each tree is checked for changes: {checked}"
        assert len(checkouts) == 2, f"one checkout per phase, not {len(checkouts)}"
        precondition = self.calls.index(steps["precondition"])
        assert checkouts[0] < precondition, (
            f"the builder's checkout, {checkouts[0]}, precedes the precondition, {precondition}"
        )
        host = self.calls.index(steps["host_suite"])
        assert host < checkouts[1], (
            f"the board's checkout, call {checkouts[1]}, comes after the host suite, {host}"
        )
        board = self.calls.index(steps["board precondition"])
        assert checkouts[1] < board, (
            f"the board's checkout, call {checkouts[1]}, comes before its precondition, {board}"
        )

    def test_each_hook_runs_its_configured_command(self):
        self.run_with_arguments()

        steps = self.named_steps()
        for name in ("precondition", "build", "bundle", "board precondition"):
            ran = steps[name].command
            assert ran == "true", f"{name} runs the configured `true`, not {ran!r}"

    def test_only_the_target_suite_gets_the_board_the_candidate_and_the_arguments(self):
        self.run_with_arguments()

        host, target = self.named_steps()["host_suite"], self.named_steps()["target_suite"]
        expected = suite_command(self.tmp_path, "host_suite")
        assert host.command[:7] == expected, f"the host suite runs {expected}: {host.command}"
        assert host.given("--lg-env") is None, f"the host suite has no board: {host.command}"
        assert "-k" not in host.command, f"the arguments are the target's: {host.command}"
        expected = suite_command(self.tmp_path, "target_suite")
        assert target.command[:7] == expected, f"the target suite runs {expected}: {target.command}"
        lg_env = str(self.tmp_path / "env.yaml")
        assert target.given("--lg-env") == lg_env, f"it gets the board's {lg_env}: {target.command}"
        candidate_given = target.given("--bench-candidate")
        assert candidate_given == SHA, f"it gets the candidate {SHA}, not {candidate_given}"
        assert target.command[-2:] == ["-k", "x"], f"the arguments come last: {target.command}"

    def test_both_suites_tee_their_output_unbuffered(self):
        self.run_with_arguments()

        for name in ("host_suite", "target_suite"):
            suite = self.named_steps()[name]
            assert "--capture=tee-sys" in suite.command, f"{name} tees: {suite.command}"
            unbuffered = suite.env["PYTHONUNBUFFERED"]
            assert unbuffered == "1", f"{name} runs with PYTHONUNBUFFERED=1, not {unbuffered!r}"
        target = self.named_steps()["target_suite"].command
        tee, arguments = target.index("--capture=tee-sys"), target.index("-k")
        assert tee < arguments, f"the given arguments, at {arguments}, follow the tee, {tee}"

    def test_the_target_suite_gets_the_commit_and_no_step_is_told_the_build_was_skipped(self):
        self.run_with_arguments()

        steps = self.named_steps()
        env = steps["precondition"].env
        assert "BENCH_SKIP_BUILD" not in env, f"nothing was skipped: {env}"
        sha = steps["target_suite"].env["BENCH_SHA"]
        assert sha == SHA, f"the target suite gets BENCH_SHA={SHA}, not {sha}"

    def test_each_suite_gets_its_own_record_dir_inside_the_run_folder(self):
        self.run_with_arguments()

        steps, run_dir = self.named_steps(), self.record.folder.resolve()
        hook = steps["precondition"].env.get("BENCH_RECORD_DIR")
        assert hook is None, f"a hook gets no BENCH_RECORD_DIR, not {hook}"
        for name in ("host_suite", "target_suite"):
            given = steps[name].env["BENCH_RECORD_DIR"]
            assert given == str(run_dir / name), f"{name} records in {run_dir / name}, not {given}"

    def test_skip_build_skips_build_bundle_and_the_host_suite_and_gives_no_candidate(self):
        self.run_with_arguments(skip_build=True)

        ran = [step.name for step in self.steps()]
        assert ran == ["true", "target_suite"], f"only the board's steps run: {ran}"
        target = self.steps()[-1]
        assert target.given("--bench-candidate") is None, f"no candidate: {target.command}"
        assert target.given("--lg-env") == str(self.tmp_path / "env.yaml"), (
            f"the target suite still gets the board: {target.command}"
        )
        assert target.command[-2:] == ["-k", "x"], f"the arguments come last: {target.command}"
        markers = self.record.markers()
        for stage in ("build", "bundle", "host_suite"):
            assert f"stage {stage} skipped" in markers, f"{stage} is recorded skipped: {markers}"
        assert "stage build started" not in markers, f"build never starts: {markers}"
        for step in self.steps():
            skipped = step.env["BENCH_SKIP_BUILD"]
            assert skipped == "true", f"{step.name} gets BENCH_SKIP_BUILD=true, not {skipped!r}"

    def test_a_phase_never_fetches(self):
        fake = FakeGit(self.monkeypatch, lambda command: ("", "", 0))

        self.run(self.stubbed_job())

        fetches = [command for command in fake.commands if command[:2] == ["git", "fetch"]]
        assert fetches == [], f"no phase runs git fetch: {fetches}"


class TestTheEnvironmentSteps(StubbedRunCase):
    """README "The job" and ADR 0007: each phase syncs, then probes, its candidate's environment."""

    def run_job(self):
        """Run a job whose own environment method runs."""
        self.run(self.stubbed_job(runs_environment_method=True))

    def test_each_phase_syncs_then_probes_before_its_precondition(self):
        self.run_job()

        syncs = [call for call in self.calls if call.is_sync]
        probes = [call for call in self.calls if call.is_probe]
        assert [call.command for call in syncs] == [SYNC, SYNC], f"each phase syncs once: {syncs}"
        expected = probe_command(self.tmp_path)
        assert [call.command for call in probes] == [expected] * 2, (
            f"each phase probes once with {expected}: {probes}"
        )
        steps = self.named_steps()
        hooks = (steps["precondition"], steps["board precondition"])
        for phase, (checkout, sync, probe, hook) in enumerate(
            zip(self.git_calls("checkout"), syncs, probes, hooks, strict=True)
        ):
            sync_at, probe_at = self.calls.index(sync), self.calls.index(probe)
            hook_at = self.calls.index(hook)
            assert checkout < sync_at, (
                f"phase {phase}: the sync, {sync_at}, follows checkout {checkout}"
            )
            assert sync_at < probe_at, (
                f"phase {phase}: the probe, {probe_at}, follows the sync {sync_at}"
            )
            assert probe_at < hook_at, (
                f"phase {phase}: the precondition, {hook_at}, follows the probe {probe_at}"
            )

    def test_the_probe_and_the_suites_run_without_the_host_pythonpath(self):
        self.monkeypatch.setenv("PYTHONPATH", "/the/hosts/package/copy")

        self.run_job()

        steps = self.named_steps()
        kept = steps["precondition"].env["PYTHONPATH"]
        assert kept == "/the/hosts/package/copy", f"a hook keeps the host's PYTHONPATH, not {kept}"
        probes = [call for call in self.calls if call.is_probe]
        assert len(probes) == 2, f"a probe per phase, not {len(probes)}"
        for probe in probes:
            assert "PYTHONPATH" not in probe.env, f"the probe runs without it: {probe.env}"
        for name in ("host_suite", "target_suite"):
            assert "PYTHONPATH" not in steps[name].env, f"{name} runs without it: {steps[name].env}"


BUILT = "the bundle the build leaves"
BUILDER = ["the precondition", "the build", "the bundle", "host_suite"]
BOARD = ["the precondition", "target_suite"]


class TestTheBuilderPhase(StubbedRunCase):
    """README "The job" and the hook environment of "What a layer provides".

    The builder is held only while no image is kept, the build is kept once, and each phase's steps
    get their own environment. `PostRecorder.holding` records each hold.
    """

    @pytest.fixture(autouse=True)
    def _builder(self, _stubbed):
        hooks = {"precondition": "the precondition", "build": "the build", "bundle": "the bundle"}
        self.job = self.stubbed_job(hooks, set_name="replay")
        self.recorder = PostRecorder(self.record)
        self.image = self.job.image_dir
        self.partial = self.image.with_name(f"{self.image.name}.partial")
        self.bundle = leave_bundle(self.tmp_path).name

    def run_job(self, holding=None):
        """Run the job, the recorder's holds by default."""
        self.run(self.job, holding=holding or self.recorder.holding)

    def named(self, names):
        """`names`, with `BUILT` as the name of the bundle the build leaves."""
        return [self.bundle if name == BUILT else name for name in names]

    def ran(self):
        """Each hook's command and each suite's path, in the order they ran."""
        return [step.name for step in self.steps()]

    def files_in(self, folder):
        """The names in `folder`, sorted; None when it does not exist."""
        return sorted(each.name for each in folder.iterdir()) if folder.exists() else None

    @pytest.mark.parametrize(
        ("before", "holds_the_builder", "steps", "kept"),
        [
            pytest.param({"image": [BUILT]}, False, BOARD, [BUILT], id="kept with a bundle"),
            pytest.param({"image": ["other"]}, False, BOARD, ["other"], id="holds any file"),
            pytest.param({"image": []}, True, BUILDER + BOARD, [BUILT], id="empty"),
            pytest.param(
                {"partial": ["planted"]}, True, BUILDER + BOARD, [BUILT], id="a stale .partial"
            ),
        ],
    )
    def test_the_build_runs_holding_the_builder_only_when_no_image_is_kept(
        self, before, holds_the_builder, steps, kept
    ):
        for folder, names in before.items():
            path = {"image": self.image, "partial": self.partial}[folder]
            path.mkdir(parents=True)
            for name in self.named(names):
                (path / name).write_text(f"{folder} before the job\n")

        self.run_job()

        held = "hold builder" in self.recorder.phases
        assert held is holds_the_builder, f"the builder is held: {held}; {self.recorder.phases}"
        assert self.ran() == steps, f"the steps that ran are {steps}: {self.ran()}"
        kept = self.named(kept)
        image = self.files_in(self.image)
        assert image == kept, f"the image folder holds {kept}, not {image}"
        assert not self.partial.exists(), f"no partial image is left: {self.files_in(self.partial)}"

    def test_a_waiter_that_finds_the_image_kept_once_it_holds_the_builder_skips_its_build(self):
        @contextlib.contextmanager
        def another_job_keeps_the_image_while_this_one_waits(phase):
            if phase == "builder":
                self.image.mkdir(parents=True)
                (self.image / self.bundle).touch()
            with self.recorder.holding(phase):
                yield

        self.run_job(another_job_keeps_the_image_while_this_one_waits)

        assert "hold builder" in self.recorder.phases, f"it waited: {self.recorder.phases}"
        assert self.ran() == BOARD, f"only the board's steps run, {BOARD}: {self.ran()}"
        markers = self.record.markers()
        assert "stage build skipped" in markers, f"the record says it skipped: {markers}"

    def test_the_builder_is_released_before_the_board_is_held(self):
        self.run_job()

        assert self.recorder.phases == [
            "hold builder",
            "release builder",
            "hold board",
            "release board",
        ], f"one place at a time, the builder first: {self.recorder.phases}"

    @pytest.mark.parametrize(
        ("names", "environment", "options"),
        [
            pytest.param(
                ("precondition", "build", "bundle", "host_suite"),
                {"BENCH_HOLDS_BUILD": "1", "BENCH_MACHINE": MACHINE},
                {},
                id="builder steps",
            ),
            pytest.param(
                ("target_suite",),
                {"BENCH_HOLDS_BUILD": None, "BENCH_MACHINE": MACHINE, "BENCH_SET": "replay"},
                {
                    "--lg-env": lambda case: case.tmp_path / "env.yaml",
                    "--bench-image": lambda case: case.image / case.bundle,
                },
                id="the target suite",
            ),
        ],
    )
    def test_each_phases_steps_get_that_phases_environment(self, names, environment, options):
        self.run_job()

        steps = self.named_steps()
        for name in names:
            step = steps[name]
            for variable, value in environment.items():
                given = step.env.get(variable)
                assert given == value, f"{name} gets {variable}={value}, not {given!r}"
            priority = step.env.get("BENCH_PRIORITY")
            assert float(priority) == -1, f"{name} gets the job's priority -1, not {priority!r}"
            for flag, path_of in options.items():
                path, given = str(path_of(self)), step.given(flag)
                assert given == path, f"{name} gets {flag} {path}, not {given}"


class CheckoutCase:
    """A layer checkout in `tmp_path`, the working directory, its hooks and suites passing for real.

    A test rewrites the `bench.toml` or a suite for what it needs. The suites run on this
    interpreter, whose pytest-randomly a layer's own environment would not have, so it is off.
    """

    @pytest.fixture(autouse=True)
    def _checkout(self, monkeypatch, tmp_path, capsys):
        monkeypatch.setattr(
            candidate.subprocess, "run", functools.partial(subprocess.run, timeout=30)
        )
        monkeypatch.chdir(tmp_path)
        repo_with_one_commit(tmp_path)
        write_bench_toml(tmp_path)
        write_suite(tmp_path, "host_suite", passing=True)
        write_suite(tmp_path, "target_suite", passing=True)
        self.lg_env = write_lg_env(tmp_path)
        self.monkeypatch, self.tmp_path, self.capsys = monkeypatch, tmp_path, capsys
        self.record = Record(tmp_path / "records")
        self.recorder = PostRecorder(self.record)

    def run(self, job=None, holding=hold, **given):
        """Run `job`, the checkout's own by default, with the board's env file."""
        (job or a_job(self.tmp_path)).run(self.lg_env, [], holding=holding, **given)

    def name(self, sha=None):
        """The job's labgrid name for `sha`, the checkout's HEAD by default."""
        return f"hand-zero-{(sha or head_sha(self.tmp_path))[:7]}"


class TestTheRecord(CheckoutCase):
    """README "The record": every hook's and suite's output, and the runner's markers, in order."""

    def test_hook_output_and_every_marker_land_in_bench_log_in_order(self):
        write_bench_toml(self.tmp_path, precondition="echo precondition-output")

        self.run()

        terminal = self.capsys.readouterr()
        assert terminal.out == "", f"nothing prints to stdout: {terminal.out!r}"
        assert terminal.err == "", f"nothing prints to stderr: {terminal.err!r}"
        lines = self.record.lines()
        assert "precondition-output" in lines, f"the hook's output is in bench.log: {lines}"
        first = next(line for line in lines if line.startswith("bench: "))
        assert re.match(rf"bench: {TIMESTAMP} ", first), f"a marker starts with its time: {first}"
        markers = self.record.markers()
        checkout = next(line for line in markers if line.startswith("stage checkout p"))
        assert re.fullmatch(r"stage checkout passed sha=[0-9a-f]{40}", checkout), (
            f"checkout passes naming the commit: {checkout}"
        )
        assert markers == [
            f"run started kind=test ref=HEAD name={self.name()}",
            "stage checkout started",
            checkout,
            "stage precondition started",
            "stage precondition passed",
            "stage build started",
            "stage build passed",
            "stage bundle started",
            "stage bundle passed",
            "stage host_suite started",
            "test queued host_suite/test_one.py::test_one",
            "test started host_suite/test_one.py::test_one",
            "stage host_suite passed",
            "stage checkout started",
            checkout,
            "stage precondition started",
            "stage precondition passed",
            "stage target_suite started",
            "test queued target_suite/test_one.py::test_one",
            "test started target_suite/test_one.py::test_one",
            "stage target_suite passed",
            "run passed",
        ], f"every marker, in order: {markers}"

    def test_the_run_started_line_carries_the_pr_number_when_one_is_given(self):
        self.run(a_job(self.tmp_path, kind="run", pr=7))

        first = self.record.markers()[0]
        expected = f"run started kind=run ref=HEAD pr=7 name={self.name()}"
        assert first == expected, f"the first marker is {expected!r}, not {first!r}"

    def test_a_pinned_sha_is_built_though_the_ref_now_names_another_commit(self):
        pinned = head_sha(self.tmp_path)
        (self.tmp_path / "tracked.txt").write_text("two\n")
        git(self.tmp_path, "commit", "-q", "-am", "second")
        write_bench_toml(self.tmp_path, precondition="printf %s $BENCH_SHA > bench_sha.txt")

        self.run(a_job(self.tmp_path, sha=pinned))

        told = (self.tmp_path / "bench_sha.txt").read_text()
        assert told == pinned, f"the hooks are told BENCH_SHA={pinned}, not {told}"
        tracked = (self.tmp_path / "tracked.txt").read_text()
        assert tracked == "one\n", f"the tree is at the pinned commit's content, not {tracked!r}"
        markers = self.record.markers()
        expected = f"run started kind=test ref=HEAD name={self.name(pinned)}"
        assert markers[0] == expected, f"the ref as typed, the pinned name: {markers[0]!r}"
        assert f"stage checkout passed sha={pinned}" in markers, (
            f"{pinned} is checked out: {markers}"
        )
        assert markers[-1] == "run passed", f"the run passes, not {markers[-1]!r}"

    def test_begin_gets_the_log_after_run_started_and_before_the_first_hook(self):
        write_bench_toml(self.tmp_path, precondition="touch precondition-ran")
        seen = []

        def begin(log):
            opened = Path(f"/proc/self/fd/{log.fileno()}").resolve()
            ran = (self.tmp_path / "precondition-ran").exists()
            seen.append((opened, self.record.markers(), ran))

        self.run(begin=begin)

        assert len(seen) == 1, f"begin is called once: {seen}"
        opened, markers, hooked = seen[0]
        log = (self.record.folder / "bench.log").resolve()
        assert opened == log, f"begin gets the run's {log}, not {opened}"
        expected = [f"run started kind=test ref=HEAD name={self.name()}"]
        assert markers == expected, f"only {expected} is written before it, not {markers}"
        assert hooked is False, f"no hook has run before it, not hooked={hooked}"

    def test_stage_names_are_fixed_regardless_of_the_configured_suite_paths(self):
        write_bench_toml(self.tmp_path, host_suite="suites/host", target_suite="suites/target")
        write_suite(self.tmp_path, "suites/host", passing=True)
        write_suite(self.tmp_path, "suites/target", passing=True)

        self.run()

        stages = [line for line in self.record.markers() if line.startswith("stage ")]
        for name in ("host_suite", "target_suite"):
            assert f"stage {name} started" in stages, f"the stage is named {name}: {stages}"
        configured = [line for line in stages if "suites/" in line]
        assert configured == [], f"no stage is named by its path: {configured}"

    def test_a_keyboardinterrupt_during_a_hook_is_an_error_and_reraises(self):
        real_step = candidate._run_step

        def interrupted(command, **kwargs):
            if command == "true":
                raise KeyboardInterrupt
            return real_step(command, **kwargs)

        self.monkeypatch.setattr(candidate, "_run_step", interrupted)

        with pytest.raises(KeyboardInterrupt):
            self.run()

        markers = self.record.markers()
        error = "stage precondition error reason=KeyboardInterrupt"
        assert error in markers, f"the precondition is recorded {error!r}: {markers}"
        last = self.record.lines()[-1]
        assert last.endswith("run error"), f"the log ends run error, not {last!r}"

    def test_suite_records_land_in_the_run_folder_and_nowhere_else(self):
        self.run()

        run_dir = self.record.folder
        for stage in ("host_suite", "target_suite"):
            for name in ("report.jsonl", "run.json"):
                path = run_dir / stage / name
                assert path.is_file(), f"{stage} writes {path}"
        folders = [p.name for p in self.record.records.iterdir()]
        assert folders == [run_dir.name], f"one run folder, {run_dir.name}: {folders}"
        held = sorted(p.name for p in run_dir.iterdir())
        expected = ["bench.log", "host_suite", "target_suite"]
        assert held == expected, f"the run folder holds {expected}, not {held}"

    def test_a_suite_writes_queued_setup_and_started_markers_around_its_live_output(self):
        target = self.tmp_path / "target_suite"
        (target / "test_one.py").unlink()
        (target / "conftest.py").write_text(
            "import pytest\n"
            "@pytest.fixture(scope='session')\n"
            "def installs_candidate(bench_candidate):\n"
            "    return bench_candidate\n"
            "@pytest.fixture(scope='session')\n"
            "def plain_fixture():\n"
            "    return 1\n"
        )
        (target / "test_marked.py").write_text(
            "def test_prints(installs_candidate, plain_fixture):\n"
            "    print('distinctive-output-line')\n"
            "def test_second():\n"
            "    pass\n"
        )

        self.run()

        lines = self.record.lines()
        begin = next(
            i for i, line in enumerate(lines) if line.endswith("stage target_suite started")
        )
        end = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite passed"))
        section = lines[begin:end]
        marks = [
            re.sub(rf"^bench: {TIMESTAMP} ", "", line)
            for line in section
            if line.startswith("bench: ")
        ]
        queued = [
            mark.removeprefix("test queued ") for mark in marks if mark.startswith("test queued ")
        ]
        expected = [
            "target_suite/test_marked.py::test_prints",
            "target_suite/test_marked.py::test_second",
        ]
        assert queued == expected, f"each test is queued by its node id, {expected}: {queued}"
        setups = [mark for mark in marks if mark.startswith("setup ")]
        expected = ["setup installs_candidate started"]
        assert setups == expected, f"only the fixture taking bench_candidate is marked: {setups}"
        started = [mark for mark in marks if mark.startswith("test started ")]
        assert started[0] == f"test started {queued[0]}", f"the first test starts first: {started}"
        queued_at = next(i for i, line in enumerate(section) if " test queued " in line)
        setup_at = next(i for i, line in enumerate(section) if " setup " in line)
        started_at = next(
            i for i, line in enumerate(section) if line.endswith(f"test started {queued[0]}")
        )
        output_at = section.index("distinctive-output-line")
        assert queued_at < setup_at, f"the queue, line {queued_at}, comes before setup, {setup_at}"
        assert setup_at < started_at, f"setup, line {setup_at}, comes before the test, {started_at}"
        assert started_at < output_at, (
            f"the test's output, {output_at}, follows its start, {started_at}"
        )


class TestThePost(CheckoutCase):
    """README "The job": the verdict and a CI job's bench fault are posted in a posted stage.

    The post comes after the place is released; a hand job's fault and a cancel post nothing.
    """

    def run_a_fault(self, holding, post, **options):
        """Run a job whose precondition faults; the `BenchFailure` it raised."""
        write_bench_toml(self.tmp_path, precondition="exit 9")
        with pytest.raises(candidate.BenchFailure, match="precondition exited 9") as raised:
            self.run(a_job(self.tmp_path, **options), holding=holding, post=post)
        return raised.value

    def test_a_passing_run_posts_none_in_a_posted_stage_before_run_passed(self):
        self.run(post=self.recorder.post)

        assert len(self.recorder.posted) == 1, f"one post: {self.recorder.posted}"
        posted = self.recorder.posted[0]
        assert posted.outcome is None, f"a pass is posted as None, not {posted.outcome!r}"
        last = posted.markers[-1]
        assert last == "stage posted started", f"it is posted inside the posted stage: {last!r}"
        assert posted.run_dir == self.record.folder, f"post gets the run's folder: {posted.run_dir}"
        tail = self.record.markers()[-4:]
        assert tail == [
            "stage target_suite passed",
            "stage posted started",
            "stage posted passed",
            "run passed",
        ], f"the posted stage passes before run passed: {tail}"

    def test_a_target_suite_failure_is_posted_then_reraised_after_run_failed(self):
        write_suite(self.tmp_path, "target_suite", passing=False)

        with pytest.raises(candidate.CandidateFailure, match="target_suite failed") as raised:
            self.run(post=self.recorder.post)

        assert len(self.recorder.posted) == 1, f"one post: {self.recorder.posted}"
        posted = self.recorder.posted[0]
        assert posted.outcome is raised.value, f"post gets the failure raised: {posted.outcome!r}"
        last = posted.markers[-1]
        assert last == "stage posted started", f"it is posted inside the posted stage: {last!r}"
        tail = self.record.markers()[-3:]
        expected = ["stage posted started", "stage posted passed", "run failed"]
        assert tail == expected, f"the record ends {expected}: {tail}"

    def test_a_hand_jobs_bench_fault_posts_nothing(self):
        self.run_a_fault(hold, None)

        markers = self.record.markers()
        posted = [line for line in markers if line.startswith("stage posted")]
        assert posted == [], f"a run with no post callable writes no posted stage: {posted}"
        assert markers[-1] == "run error", f"the record ends with run error: {markers[-1]!r}"

    def test_a_ci_jobs_bench_fault_is_posted_with_the_fault_and_the_run_folder(self):
        fault = self.run_a_fault(self.recorder.holding, self.recorder.post)

        assert len(self.recorder.posted) == 1, f"the fault is posted once: {self.recorder.posted}"
        posted = self.recorder.posted[0]
        assert posted.outcome is fault, f"post is given the fault: {posted.outcome!r}"
        assert posted.run_dir == self.record.folder, f"post gets the run's folder: {posted.run_dir}"
        tail = self.record.markers()[-3:]
        expected = ["stage posted started", "stage posted passed", "run error"]
        assert tail == expected, f"the fault is posted in a posted stage, {expected}: {tail}"

    def test_a_fault_is_posted_after_the_place_is_released(self):
        self.run_a_fault(self.recorder.holding, self.recorder.post, skip_build=True)

        events = self.recorder.events
        assert events == ["released", "posted"], f"released, then posted: {events}"

    def test_a_verdict_post_that_raises_is_followed_by_the_fault_post(self):
        self.recorder.raises = True

        with pytest.raises(OSError, match="post failed 1") as raised:
            self.run(holding=self.recorder.holding, post=self.recorder.post)

        outcomes = [each.outcome for each in self.recorder.posted]
        first = self.recorder.failures[0]
        assert outcomes == [None, first], f"the verdict, then the fault it raised: {outcomes}"
        assert raised.value is first, f"the verdict post's fault propagates: {raised.value!r}"
        tail = [line.split(" reason=")[0] for line in self.record.markers()[-5:]]
        assert tail == [
            "stage posted started",
            "stage posted error",
            "stage posted started",
            "stage posted error",
            "run error",
        ], f"each post gets its own posted stage, then run error: {tail}"

    def test_a_cancel_posts_nothing_and_writes_no_result_line(self):
        with pytest.raises(Cancelled):
            self.run(holding=cancelled, post=self.recorder.post)

        assert self.recorder.posted == [], f"a cancel posts nothing: {self.recorder.posted}"
        results = [line for line in self.record.markers() if re.fullmatch(r"run \w+", line)]
        assert results == [], f"a cancel writes no result line: {results}"


def a_faulting_host_suite(tree):
    """Write a host suite whose pytest exits 3, as pytest faulting does."""
    (tree / "host_suite" / "test_one.py").write_text(
        "import pytest\n\n\ndef test_one():\n    pytest.exit('fault', returncode=3)\n"
    )


class TestAFailingRun(CheckoutCase):
    """README "The job": a failing hook or test is the candidate's failure, an error the bench's.

    The stage and the run are recorded as such, and an image is kept only once its host suite has
    passed. Each row breaks one step of the checkout.
    """

    @pytest.mark.parametrize(
        ("breaks", "raised", "stage", "reason", "result", "kept"),
        [
            pytest.param(
                lambda tree: write_bench_toml(tree, precondition="exit 9"),
                candidate.BenchFailure,
                "stage precondition error",
                "precondition exited 9",
                "run error",
                False,
                id="precondition fails",
            ),
            pytest.param(
                lambda tree: write_bench_toml(tree, build="exit 3"),
                candidate.CandidateFailure,
                "stage build failed",
                "build exited 3",
                "run failed",
                False,
                id="build fails",
            ),
            pytest.param(
                lambda tree: write_suite(tree, "host_suite", passing=False),
                candidate.CandidateFailure,
                "stage host_suite failed",
                "host_suite failed",
                "run failed",
                False,
                id="host suite fails",
            ),
            pytest.param(
                a_faulting_host_suite,
                candidate.BenchFailure,
                "stage host_suite error",
                "host_suite pytest exited 3",
                "run error",
                False,
                id="host suite faults",
            ),
            pytest.param(
                lambda tree: write_suite(tree, "target_suite", passing=False),
                candidate.CandidateFailure,
                "stage target_suite failed",
                "target_suite failed",
                "run failed",
                True,
                id="target suite fails",
            ),
        ],
    )
    def test_a_failure_is_raised_and_recorded_and_no_image_is_kept_before_the_host_suite_passes(
        self, breaks, raised, stage, reason, result, kept
    ):
        breaks(self.tmp_path)
        job = a_job(self.tmp_path)

        with pytest.raises(raised) as failure:
            self.run(job)

        markers = self.record.markers()
        assert str(failure.value) == reason, f"the failure is {reason!r}: {failure.value}"
        assert f"{stage} reason={reason}" in markers, f"the stage is recorded {stage}: {markers}"
        assert markers[-1] == result, f"the record ends {result}, not {markers[-1]!r}"
        image = job.image_dir.exists()
        assert image is kept, f"an image is kept: {image}, not {kept}"

    def test_a_dirty_tree_is_refused(self):
        (self.tmp_path / "tracked.txt").write_text("changed\n")

        with pytest.raises(RuntimeError) as refused:
            self.run()

        said = str(refused.value)
        assert said.startswith("tree is dirty: ["), f"the refusal says the tree is dirty: {said!r}"


def venv_with_plugin(tree, plugin_dir, *, importable):
    """Make `tree/.venv` see this interpreter's packages, plus a `pytest11` plugin.

    The plugin is the scratch entry point `brokenp`; its module imports, or raises `ImportError`.
    """
    subprocess.run(
        [sys.executable, "-m", "venv", "--without-pip", str(tree / ".venv")],
        check=True,
        capture_output=True,
    )
    dist = plugin_dir / "brokenp-1.0.dist-info"
    dist.mkdir(parents=True)
    (dist / "METADATA").write_text("Metadata-Version: 2.1\nName: brokenp\nVersion: 1.0\n")
    (dist / "entry_points.txt").write_text("[pytest11]\nbrokenp = brokenp\n")
    (plugin_dir / "brokenp.py").write_text(
        "" if importable else 'raise ImportError("the plugin would not import")\n'
    )
    site_packages = next((tree / ".venv").glob("lib/python*/site-packages"))
    host = sysconfig.get_paths()["purelib"]
    (site_packages / "scratch.pth").write_text(
        f'import site; site.addsitedir("{host}")\n{plugin_dir}\n'
    )


class TestTheStartProbe(CheckoutCase):
    """README "The job" and ADR 0007: the tree's own pytest must start, every plugin loaded.

    The sync is skipped; the probe runs the real pytest of a scratch `.venv`.
    """

    def run_probed(self, importable):
        """Run a job whose environment holds a plugin, importable or not, posting its result."""
        self.monkeypatch.setattr(candidate.Candidate, "_sync", lambda *args, **kwargs: None)
        venv_with_plugin(self.tmp_path, self.tmp_path / "plugin", importable=importable)
        self.run(a_job(self.tmp_path, runs_environment_method=True), post=self.recorder.post)

    def test_a_plugin_that_will_not_import_fails_the_probe_and_is_posted(self):
        with pytest.raises(candidate.CandidateFailure) as failure:
            self.run_probed(importable=False)

        outcomes = [each.outcome for each in self.recorder.posted]
        assert outcomes == [failure.value], f"the failure is posted once: {outcomes}"
        assert "pytest" in str(failure.value), f"the failure names pytest: {failure.value}"
        markers = self.record.markers()
        assert any(line.startswith("stage checkout failed") for line in markers), (
            f"checkout is recorded failed: {markers}"
        )
        assert "stage precondition started" not in markers, f"no precondition follows: {markers}"
        lines = self.record.lines()
        assert any("the plugin would not import" in line for line in lines), (
            f"the probe's stderr is in bench.log: {lines}"
        )

    def test_the_probe_passes_when_the_plugin_imports(self):
        self.run_probed(importable=True)

        outcomes = [each.outcome for each in self.recorder.posted]
        assert outcomes == [None], f"a healthy environment is posted as a pass: {outcomes}"
        markers = self.record.markers()
        failed = [line for line in markers if line.startswith("stage checkout failed")]
        assert failed == [], f"checkout does not fail: {failed}"
        assert "stage target_suite passed" in markers, f"the target suite passes: {markers}"
        usage = [line for line in self.record.lines() if line.startswith("usage:")]
        assert usage == [], f"the probe's stdout, pytest's --help, stays out of bench.log: {usage}"

    def test_a_missing_mise_is_a_bench_fault_not_a_candidate_failure(self):
        only_git = self.tmp_path / "only-git"
        only_git.mkdir()
        (only_git / "git").symlink_to(shutil.which("git"))
        self.monkeypatch.setenv("PATH", str(only_git))

        with pytest.raises(OSError) as raised:
            self.run(a_job(self.tmp_path, runs_environment_method=True), post=self.recorder.post)

        outcomes = [each.outcome for each in self.recorder.posted]
        assert outcomes == [raised.value], f"the fault is posted as itself: {outcomes}"
        markers = self.record.markers()
        assert any(line.startswith("stage checkout error") for line in markers), (
            f"checkout is recorded an error: {markers}"
        )
        last = self.record.lines()[-1]
        assert re.fullmatch(r"bench: \S+ run error", last), f"the log ends run error, not {last!r}"


class TestRunSuite:
    """README "The job": a suite is pytest in its tree, its ini's `addopts` cleared.

    A pytest that exits for any reason but a failing test is the bench's failure.
    """

    @pytest.fixture(autouse=True)
    def _suite(self, monkeypatch, tmp_path):
        monkeypatch.setattr(
            candidate.subprocess, "run", functools.partial(subprocess.run, timeout=30)
        )
        self.tmp_path = tmp_path
        self.log = tmp_path / "bench.log"
        write_suite(tmp_path, "suite", passing=True)

    def run_suite(self, *args):
        """Run the suite with the extra pytest `args`; what it wrote to the log."""
        job = a_job(self.tmp_path, sha=SHA)
        with open(self.log, "ab+") as log:
            job._run_suite(
                "suite_stage",
                self.tmp_path / "run",
                "suite",
                {**os.environ},
                list(args),
                log,
                python=sys.executable,
            )
        return self.log.read_text()

    def test_the_checkouts_ini_addopts_are_cleared(self):
        ini = '[tool.pytest.ini_options]\naddopts = "--no-such-option"\n'
        (self.tmp_path / "pyproject.toml").write_text(ini)

        output = self.run_suite()

        assert "1 passed" in output, f"the suite runs past its ini's bad addopts: {output}"

    @pytest.mark.parametrize(
        ("breaks", "args"),
        [
            pytest.param(lambda suite: None, ["--no-such-flag"], id="a usage error"),
            pytest.param(
                lambda suite: (suite / "test_one.py").write_text(
                    "import pytest\n\n"
                    "@pytest.fixture\n"
                    "def broken():\n"
                    "    raise RuntimeError('board unreachable')\n\n"
                    "def test_one(broken):\n"
                    "    pass\n"
                ),
                [],
                id="a fixture's setup error",
            ),
        ],
    )
    def test_a_pytest_that_faults_is_a_bench_failure(self, breaks, args):
        breaks(self.tmp_path / "suite")

        with pytest.raises(candidate.BenchFailure) as failure:
            self.run_suite(*args)

        said = str(failure.value)
        assert "pytest exited" in said, f"the bench failure names pytest's exit: {said!r}"


class Overran(Exception):
    """What ends a step's wait when its job overruns, as `SIGALRM`'s handler does in a job."""


def alive(pid):
    """Whether `pid` is a running process; a zombie awaiting its reaper is not."""
    try:
        with open(f"/proc/{pid}/stat") as stat:
            return stat.read().rsplit(")", 1)[1].split()[0] != "Z"
    except (FileNotFoundError, ProcessLookupError):
        return False


class TestAnOverrunningStep:
    """README "The job": a job that ends while a step runs stops the step first, before release.

    The step is a real `sh` that starts a child in its process group; the child traps `TERM`, notes
    it, and takes half a second to exit. The step's wait ends in `Overran` once the child has set
    its trap. The group is given ten seconds to empty, not five minutes, so a defect fails promptly.
    """

    @pytest.fixture(autouse=True)
    def _step(self, monkeypatch, tmp_path):
        self.events, self.ready = tmp_path / "child.log", tmp_path / "child.pid"
        self.child = (
            f"trap 'echo term >> {self.events}; sleep 0.5; echo exit >> {self.events}; exit 0' "
            f"TERM; echo $$ > {self.ready}.new; mv {self.ready}.new {self.ready}; "
            "while :; do sleep 0.1; done"
        )
        ready = self.ready

        class OverrunningPopen(subprocess.Popen):
            """A `Popen` whose first wait ends in `Overran` once the child is ready."""

            overran = False

            def wait(self, timeout=None):
                if not OverrunningPopen.overran:
                    OverrunningPopen.overran = True
                    for attempt in Retrying(
                        stop=stop_after_delay(10), wait=wait_fixed(0.02), reraise=True
                    ):
                        with attempt:
                            assert ready.exists(), f"the child has set its trap: no {ready}"
                    raise Overran
                return super().wait(timeout)

        monkeypatch.setattr(subprocess, "Popen", OverrunningPopen)
        monkeypatch.setattr(candidate, "STOP_WAIT", 10)
        self.tmp_path = tmp_path
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.kill_the_child)
            yield

    def kill_the_child(self):
        """Kill the child if it started and is still there."""
        if self.ready.exists():
            with contextlib.suppress(ProcessLookupError, ValueError):
                os.kill(int(self.ready.read_text()), signal.SIGKILL)

    def test_its_whole_group_gets_sigterm_and_is_gone_before_run_step_returns(self):
        with pytest.raises(Overran):
            candidate._run_step(
                f"sh -c {shlex.quote(self.child)} & wait", shell=True, cwd=self.tmp_path
            )

        noted = self.events.read_text().split() if self.events.exists() else []
        pid = int(self.ready.read_text())
        assert "term" in noted, f"the child, in the step's group, got SIGTERM: {noted}"
        assert "exit" in noted, f"the child had exited when the step returned: {noted}"
        assert not alive(pid), f"no process of the step's group is left: {pid} is alive"


TIMES_OUT = object()


class FakePopen:
    """A `subprocess.Popen` stand-in for `candidate._git`: scripted output, a pid no process has.

    `communicate(timeout=...)` returns the scripted `(stdout, stderr)`, or, for `TIMES_OUT`, raises
    `TimeoutExpired` once and then returns empty output, as a reaped child does.
    """

    _pids = iter(range(4_300_000, 5_000_000))

    def __init__(self, command, outcome, timeouts):
        """Script `outcome`, a `(stdout, stderr, returncode)` tuple or `TIMES_OUT`."""
        self.args = self.command = command
        self.outcome, self.timeouts = outcome, timeouts
        self.pid = next(self._pids)
        self.returncode = None
        self.expired = False

    def communicate(self, input=None, timeout=None):
        """The scripted output; the timeout asked for is recorded."""
        self.timeouts.append(timeout)
        if self.outcome is TIMES_OUT:
            if not self.expired:
                self.expired = True
                raise subprocess.TimeoutExpired(self.command, timeout)
            self.returncode = -9
            return "", ""
        stdout, stderr, self.returncode = self.outcome
        return stdout, stderr

    def wait(self, timeout=None):
        """The return code."""
        return self.returncode

    def poll(self):
        """The return code, None until the output was read."""
        return self.returncode

    def kill(self):
        """Nothing to kill."""

    def __enter__(self):
        """Context-manager use, as `subprocess.run` makes of Popen."""
        return self

    def __exit__(self, *exc):
        """Nothing to release."""


class FakeGit:
    """`subprocess.Popen` answered by `FakePopen`s that `answer` scripts; `os.killpg` does nothing.

    Attributes:
        commands (list[list[str]]): Each command, in order.
        kwargs (list[dict]): Each call's keyword arguments, in order.
        timeouts (list): The `timeout` of each `communicate` call.
    """

    def __init__(self, monkeypatch, answer):
        """Install the fake until the test ends; `answer` maps a command to its outcome."""
        self.answer = answer
        self.commands, self.kwargs, self.timeouts = [], [], []
        monkeypatch.setattr(subprocess, "Popen", self.popen)
        monkeypatch.setattr(os, "killpg", lambda pgid, sig: None)

    def popen(self, command, **kwargs):
        """Record the call; a `FakePopen` scripted by `answer`."""
        self.commands.append(command)
        self.kwargs.append(kwargs)
        return FakePopen(command, self.answer(command), self.timeouts)


def fetch_only(hung=False):
    """An `answer` for `FakeGit`: `git fetch` passes, or hangs; any other command fails the test."""

    def answer(command):
        if command[:2] != ["git", "fetch"]:
            pytest.fail(f"unexpected command: {command}")
        return TIMES_OUT if hung else ("", "", 0)

    return answer


def spy_on_popen(monkeypatch):
    """Record each `subprocess.Popen` call's `(command, kwargs)` and still run it; the record."""
    real_popen = subprocess.Popen
    seen = []

    def spy(command, **kwargs):
        seen.append((command, kwargs))
        return real_popen(command, **kwargs)

    monkeypatch.setattr(subprocess, "Popen", spy)
    return seen


class TestGit:
    """README "Commands", `bench test` and `bench exec`: the git helpers they and the job share."""

    @pytest.fixture(autouse=True)
    def _repo(self, monkeypatch, tmp_path):
        self.repo = tmp_path / "repo"
        self.repo.mkdir()
        repo_with_one_commit(self.repo)
        self.monkeypatch, self.tmp_path = monkeypatch, tmp_path
        with contextlib.ExitStack() as self.cleanup:
            yield

    def git_out(self, *args):
        """The output of a git command in the repo."""
        return subprocess.run(
            ["git", *args], cwd=self.repo, stdout=subprocess.PIPE, text=True, check=True
        ).stdout.strip()

    def refs_and_fetch_head(self):
        """The repo's refs, and whether its `FETCH_HEAD` exists."""
        return self.git_out("for-each-ref"), (self.repo / ".git" / "FETCH_HEAD").exists()

    def assert_detached_never_prompting_and_captured(self, kwargs):
        """Fail unless a git call's keyword arguments detach it, never prompt and capture output."""
        assert kwargs["start_new_session"] is True, f"detached from the terminal: {kwargs}"
        prompt = kwargs["env"]["GIT_TERMINAL_PROMPT"]
        assert prompt == "0", f"never prompting: GIT_TERMINAL_PROMPT={prompt!r}"
        assert kwargs["stdout"] == subprocess.PIPE, f"stdout captured: {kwargs['stdout']}"
        assert kwargs["stderr"] == subprocess.PIPE, f"stderr captured: {kwargs['stderr']}"

    def test_resolve_takes_an_annotated_tag_to_the_commit_it_points_at(self):
        commit = self.git_out("rev-parse", "HEAD")
        self.git_out("tag", "-a", "-m", "release", "v1")
        tag = self.git_out("rev-parse", "v1")
        assert tag != commit, f"the tag {tag} is an object of its own, not the commit {commit}"

        resolved = candidate.resolve(self.repo, "v1")

        assert resolved == commit, f"v1 resolves to the commit {commit}, not {resolved}"

    def test_a_failed_fetch_raises_bench_failure_with_the_first_stderr_line(self):
        self.monkeypatch.setenv("LC_ALL", "C")
        sha = self.git_out("rev-parse", "HEAD")

        with pytest.raises(candidate.BenchFailure) as failure:
            candidate.fetch_from(self.repo, str(self.tmp_path / "no-such-remote.git"), sha)

        message = str(failure.value)
        assert message.startswith("git fetch: "), f"it names the command: {message!r}"
        assert "does not appear to be a git repository" in message, f"git's reason: {message!r}"
        assert "\n" not in message, f"only the first line: {message!r}"

    @pytest.mark.parametrize(
        ("answer", "says"),
        [
            pytest.param(fetch_only(hung=True), "git fetch: timed out after 30s", id="timed out"),
            pytest.param(lambda command: ("", "\n", 7), "git fetch: exit status 7", id="no stderr"),
        ],
    )
    def test_a_failed_network_call_says_why_naming_its_command(self, answer, says):
        FakeGit(self.monkeypatch, answer)

        with pytest.raises(candidate.BenchFailure) as failure:
            candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        said = str(failure.value)
        assert said == says, f"the failure is {says!r}, not {said!r}"

    def test_a_timed_out_network_call_kills_git_and_every_process_it_started(self):
        bin_dir, pid_file = self.tmp_path / "bin", self.tmp_path / "grandchild.pid"
        bin_dir.mkdir()
        fake_git = bin_dir / "git"
        fake_git.write_text(f"#!/bin/sh\nsleep 120 >/dev/null 2>&1 &\necho $! > {pid_file}\nwait\n")
        fake_git.chmod(0o755)
        self.monkeypatch.setenv("PATH", f"{bin_dir}:{os.environ['PATH']}")
        self.monkeypatch.setattr(candidate, "_NETWORK_TIMEOUT", 2)
        self.cleanup.callback(self.kill_named_in, pid_file)

        with pytest.raises(candidate.BenchFailure, match="timed out"):
            candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)
        grandchild = int(pid_file.read_text())

        for attempt in Retrying(stop=stop_after_delay(10), wait=wait_fixed(0.02), reraise=True):
            with attempt:
                assert not alive(grandchild), f"git's child {grandchild} is killed too"

    def kill_named_in(self, pid_file):
        """Kill the process `pid_file` names, if it does."""
        if pid_file.exists():
            with contextlib.suppress(ProcessLookupError):
                os.kill(int(pid_file.read_text()), signal.SIGKILL)

    def test_the_fetch_is_bounded_detached_never_prompting_and_captures_stderr(self):
        fake = FakeGit(self.monkeypatch, fetch_only())
        source, sha = self.tmp_path / "src", "0" * 40

        candidate.fetch_from(self.repo, str(source), sha)

        expected = [
            ["git", "fetch", "--no-write-fetch-head", "--no-auto-maintenance", str(source), sha]
        ]
        assert fake.commands == expected, f"objects only, from the directory: {fake.commands}"
        assert fake.timeouts == [30], f"bounded at 30 s: {fake.timeouts}"
        for kwargs in fake.kwargs:
            self.assert_detached_never_prompting_and_captured(kwargs)

    def test_every_git_call_is_detached_and_never_prompts(self):
        seen = spy_on_popen(self.monkeypatch)

        candidate.resolve(self.repo, "HEAD")
        candidate.preview(self.repo, "HEAD")
        fake = FakeGit(self.monkeypatch, fetch_only())
        candidate.fetch_from(self.repo, str(self.tmp_path), "0" * 40)

        assert len(seen) >= 3, f"resolve and preview ran git at least 3 times: {len(seen)}"
        for kwargs in [*(kwargs for _, kwargs in seen), *fake.kwargs]:
            self.assert_detached_never_prompting_and_captured(kwargs)

    def test_preview_of_a_clean_checkout_returns_sha_subject_and_clean(self):
        preview = candidate.preview(self.repo, "HEAD")

        expected = {"sha": self.git_out("rev-parse", "HEAD"), "subject": "first", "clean": True}
        assert preview == expected, f"the commit, its subject, a clean tree, {expected}: {preview}"

    def test_preview_reports_the_subject_of_the_commit_the_ref_names_not_of_head(self):
        first = self.git_out("rev-parse", "HEAD")
        (self.repo / "tracked.txt").write_text("two\n")
        self.git_out("commit", "-q", "-am", "second")

        preview = candidate.preview(self.repo, first)

        assert preview["sha"] == first, f"the ref's commit {first}: {preview}"
        assert preview["subject"] == "first", f"the ref's subject, first: {preview}"

    def test_preview_resolves_an_annotated_tag_to_the_commit(self):
        commit = self.git_out("rev-parse", "HEAD")
        self.git_out("tag", "-a", "-m", "release", "v1")

        preview = candidate.preview(self.repo, "v1")

        assert preview["sha"] == commit, f"v1 previews its commit {commit}: {preview}"

    @pytest.mark.parametrize(
        ("change", "clean"), [("modified", False), ("staged", False), ("untracked", True)]
    )
    def test_preview_is_clean_unless_a_tracked_file_changed(self, change, clean):
        if change == "untracked":
            (self.repo / "untracked.txt").write_text("x\n")
        else:
            (self.repo / "tracked.txt").write_text("changed\n")
        if change == "staged":
            self.git_out("add", "tracked.txt")

        preview = candidate.preview(self.repo, "HEAD")

        assert preview["clean"] is clean, (
            f"a {change} file leaves clean {clean}: {preview['clean']}"
        )

    def test_preview_of_an_unresolvable_ref_raises_called_process_error(self):
        with pytest.raises(subprocess.CalledProcessError):
            candidate.preview(self.repo, "no-such-ref")

    def test_preview_checks_status_without_taking_git_locks(self):
        seen = spy_on_popen(self.monkeypatch)

        candidate.preview(self.repo, "HEAD")

        status = next(command for command, _ in seen if "status" in command)
        assert status[:3] == ["git", "--no-optional-locks", "status"], f"no locks: {status}"
        assert "--porcelain" in status, f"machine-readable: {status}"

    def test_a_ref_resolves_in_the_source_directory_not_the_checkout(self):
        source = self.tmp_path / "src"
        source_repo(source)
        self.git_out("tag", "only-here")

        with pytest.raises(subprocess.CalledProcessError):
            candidate.resolve(self.repo, "only-here", str(source))

    def test_a_relative_source_directory_is_taken_against_the_callers_directory(self):
        unpushed = source_repo(self.tmp_path / "work" / "src")
        (self.tmp_path / "work" / "here").mkdir()
        self.monkeypatch.chdir(self.tmp_path / "work" / "here")

        candidate.fetch_from(self.repo, "../src", unpushed)

        assert has_commit(self.repo, unpushed), f"../src is the caller's sibling, at {unpushed}"

    def test_a_leading_tilde_in_the_source_directory_names_the_home_directory(self):
        unpushed = source_repo(self.tmp_path / "src")

        preview = candidate.preview(self.repo, "HEAD", "~/src")

        assert preview["sha"] == unpushed, f"~/src is HOME's, at {unpushed}: {preview}"

    def test_preview_of_a_source_directory_takes_the_commit_from_it_and_clean_from_the_checkout(
        self,
    ):
        unpushed = source_repo(self.tmp_path / "src")
        (self.repo / "tracked.txt").write_text("changed\n")

        preview = candidate.preview(self.repo, "HEAD", str(self.tmp_path / "src"))

        expected = {"sha": unpushed, "subject": "unpushed work", "clean": False}
        assert preview == expected, (
            f"the directory's commit and subject, the checkout's dirty tree: {preview}"
        )

    def test_a_fetch_from_a_directory_writes_the_commit_and_no_ref_and_no_fetch_head(self):
        unpushed = source_repo(self.tmp_path / "src")
        before = self.refs_and_fetch_head()

        candidate.fetch_from(self.repo, str(self.tmp_path / "src"), unpushed)

        assert has_commit(self.repo, unpushed), f"the clone holds {unpushed}"
        after = self.refs_and_fetch_head()
        assert after == before, f"no ref and no FETCH_HEAD is written: {before} became {after}"


class TestTheTreeFunctions:
    """README "Running it": `make_worktree` and `checkout_commit`, the path a job and exec share.

    `make_worktree` makes a place's tree as a detached worktree of the project's clone when it is
    missing; `checkout_commit` refuses a tree whose tracked files changed, then checks the commit
    out there. Both send git's output to the file they are given.
    """

    @pytest.fixture(autouse=True)
    def _clone(self, tmp_path, capfd):
        origin = tmp_path / "origin"
        origin.mkdir()
        repo_with_one_commit(origin)
        self.first = head_sha(origin)
        (origin / "tracked.txt").write_text("two\n")
        git(origin, "commit", "-q", "-am", "second")
        self.second = head_sha(origin)
        self.clone = tmp_path / "clone"
        git(tmp_path, "clone", "-q", "--no-checkout", str(origin), str(self.clone))
        self.tree = tmp_path / "builder"
        self.capfd = capfd
        with tempfile.TemporaryFile() as output:
            self.output = output
            yield

    def add_tree_at_first(self):
        """Make the tree as a detached worktree of the clone at the first commit, as git does."""
        git(self.clone, "worktree", "add", "-q", "--detach", str(self.tree), self.first)

    def is_detached(self):
        """Whether the tree's HEAD names a commit, not a branch."""
        branch = subprocess.run(
            ["git", "symbolic-ref", "-q", "HEAD"], cwd=self.tree, capture_output=True
        )
        return branch.returncode != 0

    def git_output(self):
        """Everything written to the output file so far."""
        self.output.seek(0)
        return self.output.read()

    def test_a_missing_tree_is_made_as_a_detached_worktree_of_the_clone(self):
        assert not self.tree.exists(), f"{self.tree} is missing before the call"

        candidate.make_worktree(self.clone, self.tree, self.output)

        trees = worktrees(self.clone)
        assert self.tree.resolve() in trees, f"{self.tree} is a worktree of the clone: {trees}"
        assert self.is_detached(), f"{self.tree} is detached, on no branch"

    def make(self):
        """Make the tree, git's output to the file."""
        candidate.make_worktree(self.clone, self.tree, self.output)

    def check_out_second(self):
        """Check the second commit out in the tree, git's output to the file."""
        candidate.checkout_commit(self.tree, self.second, self.output)

    @pytest.mark.parametrize(
        ("arrange", "act"),
        [
            pytest.param(lambda case: None, make, id="make"),
            pytest.param(add_tree_at_first, check_out_second, id="check out"),
        ],
    )
    def test_gits_output_goes_to_the_file_and_none_to_the_terminal(self, arrange, act):
        arrange(self)

        act(self)

        terminal = self.capfd.readouterr()
        written = self.git_output()
        assert written, f"git's output lands in the file it is given: {written!r}"
        assert terminal.out == "", f"nothing on stdout: {terminal.out!r}"
        assert terminal.err == "", f"nothing on stderr: {terminal.err!r}"

    def test_a_present_tree_is_left_as_it_is(self):
        self.add_tree_at_first()
        (self.tree / "left.txt").write_text("a file the tree already had\n")
        before = worktrees(self.clone)

        candidate.make_worktree(self.clone, self.tree, self.output)

        after = worktrees(self.clone)
        assert after == before, f"no tree is added: {before} became {after}"
        left = self.tree / "left.txt"
        assert left.exists(), f"the tree keeps what it held: no {left}"
        head = head_sha(self.tree)
        assert head == self.first, f"the tree stays at {self.first}, not {head}"

    @pytest.mark.parametrize("untracked", [False, True], ids=["clean", "an untracked file"])
    def test_the_commit_is_checked_out_in_the_tree(self, untracked):
        self.add_tree_at_first()
        if untracked:
            (self.tree / "untracked.txt").write_text("a file git does not track\n")

        candidate.checkout_commit(self.tree, self.second, self.output)

        head = head_sha(self.tree)
        assert head == self.second, f"the tree is at {self.second}, not {head}"

    @pytest.mark.parametrize("change", ["modified", "staged"])
    def test_a_tree_with_a_changed_tracked_file_is_refused_and_left_at_its_commit(self, change):
        self.add_tree_at_first()
        (self.tree / "tracked.txt").write_text("changed\n")
        if change == "staged":
            git(self.tree, "add", "tracked.txt")

        with pytest.raises(RuntimeError) as refused:
            candidate.checkout_commit(self.tree, self.second, self.output)

        said = str(refused.value)
        assert said.startswith("tree is dirty: ["), f"the refusal says the tree is dirty: {said!r}"
        head = head_sha(self.tree)
        assert head == self.first, f"a {change} tree is not checked out: it is at {head}"


PUBLISHED = "build/tmp/deploy/images/board"


class TestKeepBundles:
    """README "The job": the one bundle a build publishes for the machine is kept, once."""

    @pytest.fixture(autouse=True)
    def _folders(self, tmp_path):
        self.tree, self.kept = tmp_path / "tree", tmp_path / "kept"
        self.tree.mkdir()
        self.kept.mkdir()

    def holding(self, *names):
        """Put each of `names` in the tree as a file whose content is its own name."""
        for name in names:
            (self.tree / name).parent.mkdir(parents=True, exist_ok=True)
            (self.tree / name).write_text(f"{name}\n")

    def kept_names(self):
        """The names kept, sorted."""
        return sorted(p.name for p in self.kept.iterdir())

    def test_only_the_bundle_published_for_the_machine_is_kept(self):
        """Not a RAUC fixture file, another machine's, another type, or a bundle one level down."""
        self.holding(
            f"{PUBLISHED}/update-bundle-board.raucb",
            "tests/fixtures/rauc/update-bundle-board.raucb",
            f"{PUBLISHED}/update-bundle-board.manifest",
            "build/tmp/deploy/images/other/update-bundle-other.raucb",
            f"{PUBLISHED}/sub/nested-board.raucb",
        )

        candidate.keep_bundles(self.tree, "board", self.kept)

        kept = self.kept_names()
        assert kept == ["update-bundle-board.raucb"], (
            f"the published bundle is kept by name: {kept}"
        )

    def test_a_work_directory_copy_of_another_content_is_ignored(self):
        work = "build/tmp/work/board/update-bundle/1.0/deploy-update-bundle"
        self.holding(f"{PUBLISHED}/update-bundle-board.raucb", f"{work}/update-bundle-board.raucb")
        (self.tree / work / "update-bundle-board.raucb").write_text("older commit\n")

        candidate.keep_bundles(self.tree, "board", self.kept)

        content = (self.kept / "update-bundle-board.raucb").read_text()
        expected = f"{PUBLISHED}/update-bundle-board.raucb\n"
        assert content == expected, f"the published bundle is kept, not the work copy: {content!r}"

    def test_one_bundle_under_two_names_is_kept_once_as_the_file(self):
        self.holding(f"{PUBLISHED}/update-bundle-board-20261208.raucb")
        published = self.tree / PUBLISHED
        (published / "update-bundle-board.raucb").symlink_to("update-bundle-board-20261208.raucb")

        candidate.keep_bundles(self.tree, "board", self.kept)

        kept = self.kept_names()
        assert len(kept) == 1, f"the same content is kept once: {kept}"
        copy = next(self.kept.iterdir())
        assert not copy.is_symlink(), f"the copy {copy} is the file, not the link"

    @pytest.mark.parametrize(
        ("names", "says"),
        [
            pytest.param(
                [f"{PUBLISHED}/one.raucb", f"{PUBLISHED}/two.raucb"],
                "2 different bundles for board",
                id="two contents",
            ),
            pytest.param([], "publishes no .raucb file", id="empty tree"),
            pytest.param(["tests/good-bundle.raucb"], "publishes no .raucb file", id="a fixture"),
            pytest.param(
                ["build/tmp/deploy/images/other/update-bundle-other.raucb"],
                "publishes no .raucb file",
                id="another machine",
            ),
            pytest.param(
                [f"{PUBLISHED}/update-bundle-board.txt"],
                "publishes no .raucb file",
                id="not a bundle",
            ),
        ],
    )
    def test_anything_but_one_published_bundle_fails_as_the_candidates_and_keeps_nothing(
        self, names, says
    ):
        self.holding(*names)

        with pytest.raises(candidate.CandidateFailure) as failure:
            candidate.keep_bundles(self.tree, "board", self.kept)

        said = str(failure.value)
        assert says in said, f"the failure says {says!r}: {said!r}"
        assert self.kept_names() == [], f"nothing is copied: {self.kept_names()}"
