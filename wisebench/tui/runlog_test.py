"""`runlog.parse_run`: a run's log and suite reports read into the run model."""

import functools
import subprocess
from collections.abc import Callable
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import NamedTuple

import pytest

from tests.helpers import (
    FIXTURES,
    a_job,
    already_held,
    head_sha,
    repo_with_one_commit,
    write_bench_toml,
    write_lg_env,
    write_suite,
)
from tests.status_helpers import NAMES, STAMP, TEST_STARTED, mark, queued, real_run, rep, stage_of
from wisebench.lab import candidate
from wisebench.tui import runlog
from wisebench.tui.records import Records
from wisebench.tui.runlog import Run, Stage

STARTED = datetime(2026, 11, 10, 3, 0, 0, tzinfo=UTC)


def log(*parts: str) -> str:
    """The parts joined into one log text.

    Args:
        *parts: The pieces of the log.

    Returns:
        The log text.
    """
    return "".join(parts)


def parse(text: str, reports: dict[str, list[dict]] | None = None, record: str = STAMP) -> Run:
    """Parse a log text and its suite reports into a `Run`.

    Args:
        text: The log text.
        reports: Each suite's report lines, by suite name.
        record: The run's record name.

    Returns:
        The run.
    """
    return runlog.parse_run(record, text, reports or {})


def suite_log(*body: str, stage: str = "target_suite") -> str:
    """A log holding one suite stage whose body is `body`, left open.

    Args:
        *body: The pieces of the stage's body.
        stage: The suite stage.

    Returns:
        The log text.
    """
    return log(TEST_STARTED, mark(f"stage {stage} started", 1), *body)


def target(*body: str, reports: list[dict] | None = None) -> Stage:
    """The target_suite stage parsed from `body`, with `reports` as its report.jsonl lines.

    Args:
        *body: The pieces of the stage's body.
        reports: The report.jsonl lines.

    Returns:
        The stage.
    """
    run = parse(suite_log(*body), {"target_suite": reports} if reports else None)
    return stage_of(run, "target_suite")


def secs(n: int, micro: int = 0) -> datetime:
    """The run's start time plus `n` seconds and `micro` microseconds.

    Args:
        n: Seconds after the start.
        micro: Microseconds after that.

    Returns:
        The moment.
    """
    return STARTED + timedelta(seconds=n, microseconds=micro)


GRAMMAR = {
    "run fields": (
        log(mark("run started kind=run ref=feature/x pr=7"), mark("run failed", 12, 30)),
        lambda r: (r.kind, r.ref, r.pr, r.started, r.result, r.ended),
        ("run", "feature/x", 7, STARTED, "failed", STARTED + timedelta(minutes=12, seconds=30)),
    ),
    "absent pr, sha and result are None": (
        log(TEST_STARTED, mark("stage checkout started"), mark("stage checkout passed", 0, 5)),
        lambda r: (r.pr, r.result, r.ended, stage_of(r, "checkout").sha),
        (None, None, None, None),
    ),
    "every stage state, in the sequence of a test run": (
        log(
            TEST_STARTED,
            mark("stage checkout started"),
            mark("stage checkout passed sha=0123456789abcdef", 0, 2),
            mark("stage precondition started", 0, 3),
            mark("stage precondition failed reason=hook exited 1", 0, 4),
            mark("stage build skipped", 0, 5),
            mark("stage bundle started", 0, 6),
            mark("stage bundle error reason=boom", 0, 7),
            mark("stage host_suite started", 0, 8),
        ),
        lambda r: (
            [(s.name, s.state) for s in r.stages],
            stage_of(r, "checkout").sha,
            stage_of(r, "host_suite").ended,
            stage_of(r, "target_suite").started,
        ),
        (
            [
                ("checkout", "passed"),
                ("precondition", "failed"),
                ("build", "skipped"),
                ("bundle", "error"),
                ("host_suite", "open"),
                ("target_suite", "not-started"),
            ],
            "0123456789abcdef",
            None,
            None,
        ),
    ),
    "whole-second and microsecond timestamps": (
        log(
            TEST_STARTED,
            mark("stage checkout started", 0, 1, ".250000"),
            mark("stage checkout passed", 0, 3),
        ),
        lambda r: (stage_of(r, "checkout").started, stage_of(r, "checkout").ended),
        (secs(1, 250000), secs(3)),
    ),
    "a nodeid with spaces, brackets and an absolute path is kept whole": (
        suite_log(
            mark("test queued /abs/target suite/t.py::case[a b-/c d]", 1, 1),
            mark("test started /abs/target suite/t.py::case[a b-/c d]", 1, 2),
        ),
        lambda r: [s.name for s in stage_of(r, "target_suite").sections],
        ["/abs/target suite/t.py::case[a b-/c d]"],
    ),
    "a bench prefix mid-line is output, not a marker": (
        log(
            TEST_STARTED,
            mark("stage build started", 1),
            "see bench: 2026-11-10T03:05:00+00:00 run passed\n",
        ),
        lambda r: (r.result, stage_of(r, "build").lines),
        (None, ("see bench: 2026-11-10T03:05:00+00:00 run passed",)),
    ),
}


class TestTheMarkerGrammar:
    """README "The record": `bench.log`'s marker lines and the suites' reports, read into a run."""

    @pytest.mark.parametrize(("text", "read", "expected"), GRAMMAR.values(), ids=GRAMMAR)
    def test_the_marker_grammar_is_read_into_the_run(
        self, text: str, read: Callable[[Run], object], expected: object
    ) -> None:
        """The marker grammar is read into the run.

        Args:
            text: The log text.
            read: Reads what the case checks from the run.
            expected: What it reads.
        """
        found = read(parse(text))

        assert found == expected, f"read {found}, not {expected}"

    def test_sections_split_at_markers_and_ids_are_stable_across_a_re_parse(self) -> None:
        """A section runs to the next marker; lines before the first marker belong to the stage.

        The last section keeps the summary; the id is (stage, kind, name, occurrence) and survives
        a re-parse of the grown log.
        """
        body = [
            "collecting ...\n",
            queued("t.py::a", "t.py::b", minute=1, second=1),
            "stage preamble\n",
            mark("setup fx started", 1, 2),
            "fixture output\n",
            mark("test started t.py::a", 1, 3),
            "a output\n",
            mark("test started t.py::a", 1, 4),
            mark("test started t.py::b", 1, 5),
            "=== 2 passed in 1.0s ===\n",
        ]

        stage = target(*body)
        grown = target(*body, "more\n")

        sections = [(s.id[1:], s.lines) for s in stage.sections]
        ids, grown_ids = [s.id for s in stage.sections], [s.id for s in grown.sections]
        assert stage.lines == ("collecting ...", "stage preamble"), (
            f"the lines before the first marker are the stage's: {stage.lines}"
        )
        assert sections == [
            (("setup", "fx", 0), ("fixture output",)),
            (("test", "t.py::a", 0), ("a output",)),
            (("test", "t.py::a", 1), ()),
            (("test", "t.py::b", 0), ("=== 2 passed in 1.0s ===",)),
        ], f"a section per marker, holding the lines to the next: {sections}"
        assert grown_ids == ids, f"the ids survive a re-parse: {grown_ids}, not {ids}"

    def test_test_rows_follow_queue_order_with_unstarted_tests_emitted_in_place(self) -> None:
        """Queued tests that never started are body-less rows.

        Each sits before the next started test, or after the last row at stage end; a setup
        section sits at its marker.
        """
        stage = target(
            queued(*(f"t.py::{n}" for n in "abcde"), minute=1, second=1),
            mark("test started t.py::a", 1, 2),
            mark("setup fx started", 1, 3),
            mark("test started t.py::c", 1, 4),
            reports=[
                rep("t.py::a", "call", "passed"),
                rep("t.py::a", "teardown", "passed"),
                rep("t.py::b", "setup", "skipped"),
                rep("t.py::b", "teardown", "passed"),
                rep("t.py::c", "call", "failed"),
                rep("t.py::c", "teardown", "passed"),
                rep("t.py::d", "setup", "failed"),
                rep("t.py::d", "teardown", "passed"),
            ],
        )

        names = [s.name for s in stage.sections]
        outcomes = [(s.name, s.outcome) for s in stage.sections if s.kind == "test"]
        last = stage.sections[-1]
        assert names == ["t.py::a", "fx", *(f"t.py::{n}" for n in "bcde")], (
            f"rows in queue order, the setup at its marker: {names}"
        )
        assert outcomes == [
            ("t.py::a", "passed"),
            ("t.py::b", "skipped"),
            ("t.py::c", "failed"),
            ("t.py::d", "failed"),
            ("t.py::e", "not-started"),
        ], f"each test's outcome from its reports: {outcomes}"
        assert last.started is None, f"a test that never started has no start: {last.started}"

    @pytest.mark.parametrize(
        ("phases", "outcome"),
        [
            ((("setup", "passed"), ("call", "passed")), "open"),
            ((("setup", "passed"), ("call", "passed"), ("teardown", "failed")), "failed"),
            ((("setup", "skipped"), ("call", "failed"), ("teardown", "passed")), "failed"),
        ],
        ids=["open until teardown", "teardown failure", "failed beats skipped"],
    )
    def test_a_tests_outcome_is_open_until_its_teardown_then_the_worst_of_its_phases(
        self, phases: tuple[tuple[str, str], ...], outcome: str
    ) -> None:
        """A tests outcome is open until its teardown then the worst of its phases.

        Args:
            phases: Each reported phase and its outcome.
            outcome: The test's outcome.
        """
        stage = target(
            queued("t.py::a", minute=1, second=1),
            mark("test started t.py::a", 1, 2),
            reports=[rep("t.py::a", when, result) for when, result in phases],
        )

        found = stage.sections[0].outcome
        assert found == outcome, f"phases {phases} make the test {outcome}, not {found}"

    @pytest.mark.parametrize("setup_outcome", ["passed", "failed"])
    def test_a_setup_sections_outcome_is_the_following_tests_setup_report(self, setup_outcome: str) -> None:
        """A setup sections outcome is the following tests setup report.

        Args:
            setup_outcome: The outcome of the test's setup report.
        """
        stage = target(
            queued("t.py::a", minute=1, second=1),
            mark("setup fx started", 1, 2),
            mark("test started t.py::a", 1, 3),
            reports=[rep("t.py::a", "setup", setup_outcome)],
        )

        found = stage.sections[0].outcome
        assert found == setup_outcome, f"the setup is {setup_outcome}, as reported, not {found}"

    def test_a_failed_test_carries_its_crash_line_and_the_last_traceback_entrys_lines(self) -> None:
        """A failed test carries its crash line and the last traceback entrys lines."""
        longrepr = {
            "reprcrash": {"path": "/w/t.py", "lineno": 12, "message": "assert 1 == 2"},
            "reprtraceback": {
                "reprentries": [
                    {"type": "ReprEntry", "data": {"lines": ["first entry"]}},
                    {
                        "type": "ReprEntry",
                        "data": {"lines": ["    def f():", ">   assert 1 == 2"]},
                    },
                ]
            },
            "sections": [],
        }

        stage = target(
            queued("t.py::bad", "t.py::good", minute=1, second=1),
            mark("test started t.py::bad", 1, 2),
            mark("test started t.py::good", 1, 3),
            reports=[
                rep("t.py::bad", "call", "failed", longrepr),
                rep("t.py::bad", "teardown", "passed"),
                rep("t.py::good", "call", "passed"),
                rep("t.py::good", "teardown", "passed"),
            ],
        )

        bad, good = stage.sections
        expected = ("/w/t.py:12: assert 1 == 2", "    def f():", ">   assert 1 == 2")
        assert bad.failure == expected, f"the crash line, then the last entry: {bad.failure}"
        assert good.failure == (), f"a passed test carries no failure: {good.failure}"

    @pytest.mark.parametrize(
        ("longrepr", "expected"),
        [
            pytest.param(
                {"reprtraceback": {"reprentries": [{"data": {"lines": ["only entry"]}}]}},
                ("only entry",),
                id="no crash line",
            ),
            pytest.param(
                {"reprcrash": {"path": "/w/t.py", "lineno": 3, "message": "boom"}},
                ("/w/t.py:3: boom",),
                id="no traceback",
            ),
        ],
    )
    def test_a_failure_carries_only_the_parts_its_report_has(self, longrepr: dict, expected: tuple[str, ...]) -> None:
        """A failure carries only the parts its report has.

        Guards against a failure report with no crash line or no traceback raising (`_failure`).

        Args:
            longrepr: The failed phase's representation, with one of its two parts.
            expected: The failure lines.
        """
        stage = target(
            queued("t.py::bad", minute=1, second=1),
            mark("test started t.py::bad", 1, 2),
            reports=[rep("t.py::bad", "call", "failed", longrepr), rep("t.py::bad", "teardown", "passed")],
        )

        (bad,) = stage.sections
        assert bad.failure == expected, f"only what the report has: {bad.failure}, not {expected}"

    def test_a_marker_whose_time_does_not_parse_is_an_output_line_not_an_event(self) -> None:
        """A marker whose time does not parse is an output line, not an event.

        Guards against a marker with an unreadable time raising, or being read as an event (`parse_run`).
        """
        garbled = "bench: not-a-time stage build passed\n"

        run = parse(log(TEST_STARTED, mark("stage build started", 1), garbled))

        build = stage_of(run, "build")
        assert build.state == "open", f"the garbled marker ends nothing: {build.state}"
        assert build.lines == (garbled.rstrip("\n"),), f"it is read as output: {build.lines}"


KAS = "2026-11-10 03:10:00 - INFO     - NOTE: "


def build(*lines: str, stage: str = "build") -> runlog.BuildProgress:
    """The build stage's progress parsed from output `lines` under `stage`.

    Args:
        *lines: The stage's output lines.
        stage: The stage the lines are under.

    Returns:
        The stage's progress.
    """
    run = parse(log(TEST_STARTED, mark(f"stage {stage} started", 1), *(f"{x}\n" for x in lines)))
    progress = stage_of(run, stage).progress
    assert progress is not None, f"{stage} has progress"
    return progress


class TestBuildProgress:
    """README "Running it", the watch view: a build is headed by bitbake's task progress."""

    def test_build_progress_reads_the_last_task_count_and_the_tasks_still_running(self) -> None:
        """The last `Running task N of M` anywhere on a line, and the tasks still running.

        A task runs once Started until a later Succeeded or Failed. Kas-prefixed starts are
        host-local times, bare ones None; a recipe of three or more dash fields loses the last two.
        """
        progress = build(
            KAS + "Running task 5 of 10 (/layers/a.bb:do_fetch)",
            KAS + "recipe linux-yocto-6.6.1-r0: task do_compile: Started",
            KAS + "recipe zlib-1.3-r0: task do_compile: Started",
            "NOTE: recipe base-files: task do_install: Started",
            "NOTE: recipe zlib-1.3-r0: task do_compile: Succeeded",
            "NOTE: recipe gcc-13-r0: task do_compile: Started",
            "NOTE: recipe gcc-13-r0: task do_compile: Failed",
            "prefix NOTE: Running task 7 of 10 (/layers/b.bb:do_compile)",
        )

        counted = (progress.done, progress.total)
        running = {(t.recipe, t.task, t.started) for t in progress.tasks}
        assert counted == (7, 10), f"the last count line's: {counted}"
        assert running == {
            ("linux-yocto", "do_compile", datetime(2026, 11, 10, 3, 10, 0).astimezone()),
            ("base-files", "do_install", None),
        }, f"the tasks started and not ended: {running}"

    def test_real_bitbake_excerpts_parse_into_build_progress(self) -> None:
        """A kas-prefixed excerpt of a real build and a bare excerpt of a real `kas shell` bundle.

        The count of the last `Running task`, the tasks still open, the recipe without -PV-PR, a
        host-local start for the prefixed lines and None for the bare ones.
        """
        kas = stage_of(parse((FIXTURES / "bitbake_build.log").read_text()), "build").progress
        bare = build(*(FIXTURES / "bitbake_bare.log").read_text().splitlines())
        assert kas is not None, "the kas build has progress"

        kas_count = (kas.done, kas.total)
        kas_tasks = {(t.recipe, t.task) for t in kas.tasks}
        glibc = {t.recipe: t.started for t in kas.tasks}["glibc"]
        bare_count = (bare.done, bare.total)
        bare_tasks = [(t.recipe, t.task, t.started) for t in bare.tasks]
        assert kas_count == (1740, 7291), f"the kas excerpt's last count: {kas_count}"
        assert kas_tasks == {
            ("glibc", "do_create_spdx"),
            ("python3", "do_compile"),
            ("shadow", "do_compile"),
            ("gcc-runtime", "do_package"),
            ("libice", "do_compile"),
        }, f"the kas excerpt's open tasks: {kas_tasks}"
        assert glibc == datetime(2026, 11, 4, 18, 34, 18).astimezone(), f"a kas start is host-local: {glibc}"
        assert bare_count == (7307, 7308), f"the bare excerpt's last count: {bare_count}"
        assert bare_tasks == [("update-bundle", "do_deploy", None)], (
            f"the bare excerpt's open task, with no start: {bare_tasks}"
        )

    def test_a_started_build_has_progress_with_zero_counts_before_any_count_line(self) -> None:
        """A started build has progress with zero counts before any count line."""
        progress = build("NOTE: recipe x-1-r0: task do_x: Started")

        counted = (progress.done, progress.total)
        running = [(t.recipe, t.task) for t in progress.tasks]
        assert counted == (0, 0), f"nothing counted yet: {counted}"
        assert running == [("x", "do_x")], f"its started task: {running}"

    @pytest.mark.parametrize(
        ("lines", "expected"),
        [
            (
                ["NOTE: Running setscene task 3600 of 3615 (/l/a.bb:do_fetch_setscene)"],
                (3600, 3615),
            ),
            (
                [
                    "NOTE: Running setscene task 3600 of 3615 (/l/a.bb:do_fetch_setscene)",
                    "NOTE: Running task 7 of 10 (/l/b.bb:do_compile)",
                ],
                (7, 10),
            ),
            (
                [
                    "NOTE: Running task 7 of 10 (/l/b.bb:do_compile)",
                    "NOTE: Running setscene task 3600 of 3615 (/l/a.bb:do_fetch_setscene)",
                ],
                (3600, 3615),
            ),
        ],
        ids=["setscene", "task after setscene", "the last count line of either kind wins"],
    )
    def test_the_counts_are_those_of_the_last_count_line_of_either_kind(
        self, lines: list[str], expected: tuple[int, int]
    ) -> None:
        """The counts are those of the last count line of either kind.

        Args:
            lines: The build's output lines.
            expected: The done and total counts.
        """
        progress = build(*lines)

        counted = (progress.done, progress.total)
        assert counted == expected, f"the last count line's {expected}, not {counted}"

    @pytest.mark.parametrize(
        ("text", "stage"),
        [
            (TEST_STARTED, "build"),
            (TEST_STARTED + mark("stage build skipped", 0, 5), "build"),
            (
                TEST_STARTED + mark("stage precondition started", 1) + "NOTE: Running task 1 of 2 (/l/a.bb:do_x)\n",
                "precondition",
            ),
        ],
        ids=["not started", "skipped", "a count outside the build stage"],
    )
    def test_a_build_not_started_or_skipped_or_outside_the_build_stage_has_no_progress(
        self, text: str, stage: str
    ) -> None:
        """A build not started or skipped or outside the build stage has no progress.

        Args:
            text: The log text.
            stage: The stage whose progress is read.
        """
        progress = stage_of(parse(text), stage).progress

        assert progress is None, f"{stage} has no progress: {progress}"


CANDIDATE_SUITE = (
    "import pytest\n\n\n@pytest.fixture\ndef board(bench_candidate):\n    return bench_candidate\n"
    "\n\ndef test_one(board):\n    assert board\n"
)


def passing(path: Path) -> None:
    """Write a passing host suite and a passing target suite.

    Args:
        path: The tree to write the suites in.
    """
    write_suite(path, "host_suite")
    write_suite(path, "target_suite")


def failing_host(path: Path) -> None:
    """Write a failing host suite.

    Args:
        path: The tree to write the suite in.
    """
    write_suite(path, "host_suite", passing=False)


def candidate_fixture(path: Path) -> None:
    """Write a passing host suite and a target suite whose fixture takes `bench_candidate`.

    Args:
        path: The tree to write the suites in.
    """
    write_suite(path, "host_suite")
    (path / "target_suite").mkdir()
    (path / "target_suite" / "test_one.py").write_text(CANDIDATE_SUITE)


def states(*of_each: str) -> dict[str, str]:
    """Map the stage names in order to the given states.

    Args:
        *of_each: The state of each stage, in order.

    Returns:
        The states by stage name.
    """
    return dict(zip(NAMES, of_each, strict=True))


def one(stage: str, outcome: str = "passed") -> list[tuple[str, str, str]]:
    """The (kind, name, outcome) rows of the one test a `write_suite` suite holds.

    Args:
        stage: The suite's name.
        outcome: The test's outcome.

    Returns:
        The rows.
    """
    return [("test", f"{stage}/test_one.py::test_one", outcome)]


def ignore_the_verdict(failure: object, run_dir: Path) -> None:
    """A post of the verdict that does nothing: the run's `posted` stage runs and passes.

    Args:
        failure: The failure being posted.
        run_dir: The run's folder.
    """


class RealRun(NamedTuple):
    """How a real run is set up, and what its record reads back as.

    Attributes:
        setup: Writes the tree's suites.
        expected: Each stage's state.
        sections: Each suite's (kind, name, outcome) rows.
        result: The run's result.
        raises: The exception the run raises; None when it raises none.
        precondition: The `bench.toml` precondition hook.
        skip_build: Whether the job skips the build.
        post: The job's post of its verdict; None: no `posted` stage.
    """

    setup: Callable
    expected: dict
    sections: dict
    result: str = "passed"
    raises: type | None = None
    precondition: str = "true"
    skip_build: bool = False
    post: Callable | None = ignore_the_verdict


P, S, N = "passed", "skipped", "not-started"
REAL_RUNS = {
    "passing": RealRun(
        setup=passing,
        expected=states(P, P, P, P, P, P, P),
        sections={"host_suite": one("host_suite"), "target_suite": one("target_suite")},
    ),
    "skip-build": RealRun(
        setup=lambda path: write_suite(path, "target_suite"),
        expected=states(P, P, S, S, S, P, P),
        sections={"target_suite": one("target_suite")},
        skip_build=True,
    ),
    "failing suite": RealRun(
        setup=failing_host,
        expected=states(P, P, P, P, "failed", N, P),
        sections={"host_suite": one("host_suite", "failed")},
        result="failed",
        raises=candidate.CandidateFailureError,
    ),
    "fixture taking bench_candidate": RealRun(
        setup=candidate_fixture,
        expected=states(P, P, P, P, P, P, P),
        sections={
            "host_suite": one("host_suite"),
            "target_suite": [("setup", "board", P), *one("target_suite")],
        },
    ),
    "error": RealRun(
        setup=lambda path: None,
        expected=states(P, "error", N, N, N, N, N),
        sections={},
        result="error",
        raises=candidate.BenchFailureError,
        precondition="false",
        post=None,
    ),
}


SUITES = ("host_suite", "target_suite")


class TestWhatARealRunWrote:
    """README "The record": the parser reads what `Candidate.run` writes, and a real record."""

    @pytest.fixture(autouse=True)
    def _setup(self, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
        """Make a repository with one commit in `tmp_path` and run candidates in it.

        Args:
            monkeypatch: Bounds the candidate's subprocess calls and sets the working directory.
            tmp_path: The test's own temporary directory.
        """
        monkeypatch.setattr(candidate.subprocess, "run", functools.partial(subprocess.run, timeout=60))
        monkeypatch.chdir(tmp_path)
        repo_with_one_commit(tmp_path)
        self.tree = tmp_path

    def run_a_job(self, real: RealRun) -> Exception | None:
        """Run a CI job of PR 7 in the tree, set up as `real` says; what it raised, or None.

        Args:
            real: How the run is set up.

        Returns:
            What the job raised, or None.
        """
        write_bench_toml(self.tree, precondition=real.precondition)
        real.setup(self.tree)
        job = a_job(self.tree, skip_build=real.skip_build, kind="run", pr=7)
        try:
            job.run(write_lg_env(self.tree), [], holding=already_held, post=real.post)
        except Exception as raised:
            return raised
        return None

    @pytest.mark.parametrize("real", REAL_RUNS.values(), ids=REAL_RUNS)
    def test_a_log_written_by_a_real_bench_test_run_parses_into_the_model(self, real: RealRun) -> None:
        """Each way a run can end reads back as the run model.

        Stage states, result, sha, pr, sections and the real report.jsonl outcomes and failures.

        Args:
            real: How the run is set up, and what its record reads back as.
        """
        raised = self.run_a_job(real)

        (run,) = Records(self.tree / "records").runs()
        started = (run.kind, run.ref, run.pr)
        states = {s.name: s.state for s in run.stages}
        sha = stage_of(run, "checkout").sha
        found = {name: stage_of(run, name).sections for name in SUITES}
        rows = {name: [(s.kind, s.name, s.outcome) for s in each] for name, each in found.items()}
        wrong = [
            (s.name, s.outcome, s.failure)
            for each in found.values()
            for s in each
            if bool(s.failure) != (s.outcome == "failed")
        ]
        assert type(raised) is (real.raises or type(None)), f"the run raised {raised!r}"
        assert started == ("run", "HEAD", 7), f"the started line's kind, ref and pr: {started}"
        assert run.result == real.result, f"the run's result is {real.result}, not {run.result}"
        assert run.name == f"hand-zero-{head_sha(self.tree)[:7]}", f"the job's name: {run.name!r}"
        assert states == real.expected, f"each stage's state: {states}"
        assert len(sha or "") == 40, f"checkout's line carries the commit: {sha!r}"
        assert rows == {name: real.sections.get(name, []) for name in SUITES}, f"each suite's rows: {rows}"
        assert wrong == [], f"a failure carried by a test that did not fail, or missing: {wrong}"

    def test_a_committed_real_host_record_parses_into_the_model(self) -> None:
        """A scrubbed record of a real `bench test` reads back as the run model.

        Stage states, sha, build output left on the stage, the setup row and the bracketed
        absolute nodeid of the real target suite.
        """
        run = real_run()

        assert run.ref is not None, "a run names its ref"
        started = (run.kind, run.ref[:7], run.pr)
        assert run.ended is not None and run.started is not None, "a finished run has both times"
        took = run.ended - run.started
        states = [(s.name, s.state) for s in run.stages]
        build = stage_of(run, "build")
        host = [(s.kind, s.outcome) for s in stage_of(run, "host_suite").sections]
        target_rows = stage_of(run, "target_suite").sections
        target_ = [(s.kind, s.outcome) for s in target_rows]
        sha = stage_of(run, "checkout").sha
        summaries = [line for line in build.lines if "Tasks Summary" in line]
        assert started == ("test", "39e00d7", None), f"kind, ref and pr: {started}"
        assert run.result == "passed", f"the result: {run.result}"
        assert took == timedelta(minutes=10, seconds=13), f"it took {took}"
        assert states == [(name, "passed") for name in NAMES[:-1]], f"every stage passed: {states}"
        assert len(sha or "") == 40, f"checkout's line carries the commit: {sha!r}"
        assert build.sections == (), f"a build has no sections: {build.sections}"
        assert summaries, f"the build keeps its Tasks Summary; its last lines: {build.lines[-3:]}"
        assert host == [("test", "passed")] * 2, f"the host suite's rows: {host}"
        assert target_ == [("setup", "passed")] + [("test", "passed")] * 4, f"the target suite's rows: {target_}"
        assert target_rows[0].name == "install_candidate", f"the setup: {target_rows[0].name}"
        assert target_rows[-1].name.endswith(
            "test_instance_reaches_out[/srv/bench/tests/replay/sets/cards4-live/flows.har]"
        ), f"the bracketed absolute nodeid is kept whole: {target_rows[-1].name}"
