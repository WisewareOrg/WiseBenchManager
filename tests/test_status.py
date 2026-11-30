"""`wisebench.runlog` and `records`: the log and report files read into the run model."""

import json
import os
from datetime import UTC, datetime, timedelta
from pathlib import Path

import pytest
from helpers import (
    write_suite,
)
from status_helpers import NAMES, STAMP, mark, real_run, rep, stage_of
from test_bench_test import make_layer, run_all

from wisebench import errors, runlog
from wisebench.records import Records

TEST_STARTED = mark("run started kind=test ref=main")
STARTED = datetime(2026, 11, 10, 3, 0, 0, tzinfo=UTC)
ROOT = os.geteuid() == 0


def log(*parts):
    """The parts joined into one log text."""
    return "".join(parts)


def parse(text, reports=None, record=STAMP):
    """Parse a log text and its suite reports into a `Run`."""
    return runlog.parse_run(record, text, reports or {})


def suite_log(*body, stage="target_suite"):
    """A log holding one suite stage whose body is `body`, left open."""
    return log(TEST_STARTED, mark(f"stage {stage} started", 1), *body)


def target(*body, reports=None):
    """The target_suite stage parsed from `body`, with `reports` as its report.jsonl lines."""
    run = parse(suite_log(*body), {"target_suite": reports} if reports else None)
    return stage_of(run, "target_suite")


def queued(*ids):
    """One `test queued` marker per node id."""
    return [mark(f"test queued {i}", 1, 1) for i in ids]


def write_record(directory, name=STAMP, text="", reports=None, raw=None):
    """Write `directory/<name>/bench.log` (and each suite's report.jsonl); return the folder."""
    run_dir = Path(directory) / name
    run_dir.mkdir(parents=True)
    (run_dir / "bench.log").write_bytes(raw if raw is not None else text.encode())
    for suite, lines in (reports or {}).items():
        (run_dir / suite).mkdir()
        body = "".join(json.dumps(line) + "\n" for line in lines)
        (run_dir / suite / "report.jsonl").write_text(body)
    return run_dir


def secs(n, micro=0):
    """The run's start time plus `n` seconds and `micro` microseconds."""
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
                ("board_checkout", "not-started"),
                ("board_precondition", "not-started"),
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


@pytest.mark.parametrize(("text", "read", "expected"), GRAMMAR.values(), ids=GRAMMAR)
def test_the_marker_grammar_is_read_into_the_run(text, read, expected):
    assert read(parse(text)) == expected


def test_sections_split_at_markers_and_ids_are_stable_across_a_re_parse():
    """A section runs to the next marker; lines before the first marker belong to the stage; the
    last section keeps the summary; the id is (stage, kind, name, occurrence) and survives."""
    body = [
        "collecting ...\n",
        *queued("t.py::a", "t.py::b"),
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

    assert stage.lines == ("collecting ...", "stage preamble")
    assert [(s.id[1:], s.lines) for s in stage.sections] == [
        (("setup", "fx", 0), ("fixture output",)),
        (("test", "t.py::a", 0), ("a output",)),
        (("test", "t.py::a", 1), ()),
        (("test", "t.py::b", 0), ("=== 2 passed in 1.0s ===",)),
    ]
    assert [s.id for s in target(*body, "more\n").sections] == [s.id for s in stage.sections]


def test_test_rows_follow_queue_order_with_unstarted_tests_emitted_in_place():
    """Queued tests that never started are body-less rows: before the next started test, or
    after the last row at stage end; a setup section sits at its marker."""
    stage = target(
        *queued(*(f"t.py::{n}" for n in "abcde")),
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

    assert [s.name for s in stage.sections] == ["t.py::a", "fx", *(f"t.py::{n}" for n in "bcde")]
    assert [(s.name, s.outcome) for s in stage.sections if s.kind == "test"] == [
        ("t.py::a", "passed"),
        ("t.py::b", "skipped"),
        ("t.py::c", "failed"),
        ("t.py::d", "failed"),
        ("t.py::e", "not-started"),
    ]
    assert stage.sections[-1].started is None


@pytest.mark.parametrize(
    ("phases", "outcome"),
    [
        ((("setup", "passed"), ("call", "passed")), "open"),
        ((("setup", "passed"), ("call", "passed"), ("teardown", "failed")), "failed"),
        ((("setup", "skipped"), ("call", "failed"), ("teardown", "passed")), "failed"),
    ],
    ids=["open until teardown", "teardown failure", "failed beats skipped"],
)
def test_a_tests_outcome_is_open_until_its_teardown_then_the_worst_of_its_phases(phases, outcome):
    stage = target(
        *queued("t.py::a"),
        mark("test started t.py::a", 1, 2),
        reports=[rep("t.py::a", when, result) for when, result in phases],
    )
    assert stage.sections[0].outcome == outcome


@pytest.mark.parametrize("setup_outcome", ["passed", "failed"])
def test_a_setup_sections_outcome_is_the_following_tests_setup_report(setup_outcome):
    stage = target(
        *queued("t.py::a"),
        mark("setup fx started", 1, 2),
        mark("test started t.py::a", 1, 3),
        reports=[rep("t.py::a", "setup", setup_outcome)],
    )
    assert stage.sections[0].outcome == setup_outcome


def test_a_failed_test_carries_its_crash_line_and_the_last_traceback_entrys_lines():
    longrepr = {
        "reprcrash": {"path": "/w/t.py", "lineno": 12, "message": "assert 1 == 2"},
        "reprtraceback": {
            "reprentries": [
                {"type": "ReprEntry", "data": {"lines": ["first entry"]}},
                {"type": "ReprEntry", "data": {"lines": ["    def f():", ">   assert 1 == 2"]}},
            ]
        },
        "sections": [],
    }
    stage = target(
        *queued("t.py::bad", "t.py::good"),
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
    assert bad.failure == ("/w/t.py:12: assert 1 == 2", "    def f():", ">   assert 1 == 2")
    assert good.failure == ()


def test_crlf_and_invalid_utf8_are_read_without_raising(tmp_path):
    raw = (
        TEST_STARTED.replace("\n", "\r\n")
        + mark("stage build started", 1).replace("\n", "\r\n")
        + "out \xff line\r\n"
        + mark("stage build passed", 2).replace("\n", "\r\n")
    ).encode("latin-1")
    write_record(tmp_path, raw=raw)

    (run,) = Records(tmp_path).runs()

    assert (run.ref, stage_of(run, "build").state) == ("main", "passed")
    assert stage_of(run, "build").lines == ("out \ufffd line",)


def test_a_last_line_without_its_newline_is_held_until_the_newline_lands(tmp_path):
    head = log(TEST_STARTED, mark("stage build started", 1))
    run_dir = write_record(tmp_path, text=head + "half an output line")
    records = Records(tmp_path)

    def build():
        """A reader of the build stage of the log as it stands."""
        return stage_of(records.runs()[0], "build")

    def append(data):
        """Append raw bytes to the record's bench.log."""
        with open(run_dir / "bench.log", "ab") as f:
            f.write(data)

    before_newline = build().lines
    append(b"\n")
    after_newline = build().lines
    append(mark("stage build passed", 2).rstrip("\n").encode())
    held_state = build().state
    append(b"\n")
    landed_state = build().state

    assert before_newline == ()
    assert after_newline == ("half an output line",)
    assert held_state == "open"
    assert landed_state == "passed"


def test_runs_are_newest_first_by_stamp_then_numeric_suffix_and_need_a_bench_log(tmp_path):
    """`-10` sorts after `-2`; the bare stamp is suffix 1; folders without bench.log and plain
    files are not runs."""
    for name in (STAMP, f"{STAMP}-2", f"{STAMP}-10", "20261111T000000Z", "20261109T000000Z"):
        write_record(tmp_path, name, TEST_STARTED)
    (tmp_path / "20261112T000000Z" / "host_suite").mkdir(parents=True)
    (tmp_path / "DISABLED").write_text("x\n")

    assert [run.record for run in Records(tmp_path).runs()] == [
        "20261111T000000Z",
        f"{STAMP}-10",
        f"{STAMP}-2",
        STAMP,
        "20261109T000000Z",
    ]


def test_suite_reports_are_read_from_each_suites_report_jsonl_and_a_cut_last_line_is_ignored(
    tmp_path,
):
    text = suite_log(
        *queued("t.py::a", "t.py::b"),
        mark("test started t.py::a", 1, 2),
        mark("test started t.py::b", 1, 3),
    )
    run_dir = write_record(
        tmp_path,
        text=text,
        reports={
            "target_suite": [rep("t.py::a", "call", "passed"), rep("t.py::a", "teardown", "passed")]
        },
    )
    with open(run_dir / "target_suite" / "report.jsonl", "a") as f:
        f.write('{"$report_type": "TestReport", "nodeid": "t.py::b", "wh')

    (run,) = Records(tmp_path).runs()

    assert {s.name: s.outcome for s in stage_of(run, "target_suite").sections} == {
        "t.py::a": "passed",
        "t.py::b": "open",
    }


@pytest.mark.parametrize("damage", ["removed", "unreadable"])
def test_a_record_that_vanishes_or_cannot_be_read_drops_out_of_the_next_runs(tmp_path, damage):
    if damage == "unreadable" and ROOT:
        pytest.skip("root reads a mode-000 file")
    write_record(tmp_path, STAMP, TEST_STARTED)
    bad = write_record(tmp_path, "20261111T000000Z", TEST_STARTED)
    records = Records(tmp_path)
    assert len(records.runs()) == 2

    if damage == "removed":
        (bad / "bench.log").unlink()
        bad.rmdir()
    else:
        (bad / "bench.log").write_text(TEST_STARTED + "more\n")
        (bad / "bench.log").chmod(0)

    assert [r.record for r in records.runs()] == [STAMP]


def test_a_same_size_rewrite_with_the_old_mtime_is_not_reread_but_a_size_change_is(tmp_path):
    old = mark("run started kind=test ref=aaaa")
    new = mark("run started kind=test ref=bbbb")
    path = write_record(tmp_path, text=old) / "bench.log"
    before = path.stat()
    records = Records(tmp_path)
    first = [r.ref for r in records.runs()]

    path.write_text(new)
    os.utime(path, ns=(before.st_atime_ns, before.st_mtime_ns))
    same_size = [r.ref for r in records.runs()]

    path.write_text(new + mark("stage checkout started", 1))
    grown = [r.ref for r in records.runs()]

    assert (first, same_size, grown) == (["aaaa"], ["aaaa"], ["bbbb"])


KAS = "2026-11-10 03:10:00 - INFO     - NOTE: "


def build(*lines, stage="build"):
    """The build stage's progress parsed from output `lines` under `stage`."""
    run = parse(log(TEST_STARTED, mark(f"stage {stage} started", 1), *(f"{x}\n" for x in lines)))
    return stage_of(run, stage).progress


def test_build_progress_reads_the_last_task_count_and_the_tasks_still_running():
    """Last `Running task N of M` anywhere on a line; tasks Started with no later
    Succeeded/Failed; kas-prefixed starts are host-local times, bare ones None; a recipe of
    three or more dash fields loses the last two."""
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

    assert (progress.done, progress.total) == (7, 10)
    assert {(t.recipe, t.task, t.started) for t in progress.tasks} == {
        ("linux-yocto", "do_compile", datetime(2026, 11, 10, 3, 10, 0).astimezone()),
        ("base-files", "do_install", None),
    }


FIXTURES = Path(__file__).parent / "fixtures"


def test_real_bitbake_excerpts_parse_into_build_progress():
    """A kas-prefixed excerpt of a real build and a bare excerpt of a real `kas shell` bundle:
    the count of the last `Running task`, the tasks still open, the recipe without -PV-PR, a
    host-local start for the prefixed lines and None for the bare ones."""
    kas = stage_of(parse((FIXTURES / "bitbake_build.log").read_text()), "build").progress
    assert (kas.done, kas.total) == (1740, 7291)
    started = datetime(2026, 11, 4, 18, 34, 18).astimezone()
    assert {(t.recipe, t.task) for t in kas.tasks} == {
        ("glibc", "do_create_spdx"),
        ("python3", "do_compile"),
        ("shadow", "do_compile"),
        ("gcc-runtime", "do_package"),
        ("libice", "do_compile"),
    }
    assert {t.recipe: t.started for t in kas.tasks}["glibc"] == started

    bare = build(*(FIXTURES / "bitbake_bare.log").read_text().splitlines())
    assert (bare.done, bare.total) == (7307, 7308)
    assert [(t.recipe, t.task, t.started) for t in bare.tasks] == [
        ("update-bundle", "do_deploy", None)
    ]


def test_a_started_build_has_progress_with_zero_counts_before_any_count_line():
    progress = build("NOTE: recipe x-1-r0: task do_x: Started")
    assert (progress.done, progress.total) == (0, 0)
    assert [(t.recipe, t.task) for t in progress.tasks] == [("x", "do_x")]


@pytest.mark.parametrize(
    ("lines", "expected"),
    [
        (["NOTE: Running setscene task 3600 of 3615 (/l/a.bb:do_fetch_setscene)"], (3600, 3615)),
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
def test_the_counts_are_those_of_the_last_count_line_of_either_kind(lines, expected):
    progress = build(*lines)
    assert (progress.done, progress.total) == expected


def test_a_build_not_started_or_skipped_or_outside_the_build_stage_has_no_progress():
    assert stage_of(parse(log(TEST_STARTED)), "build").progress is None
    skipped = parse(log(TEST_STARTED, mark("stage build skipped", 0, 5)))
    assert stage_of(skipped, "build").progress is None
    assert build("NOTE: Running task 1 of 2 (/l/a.bb:do_x)", stage="precondition") is None


CANDIDATE_SUITE = (
    "import pytest\n\n\n@pytest.fixture\ndef board(bench_candidate):\n    return bench_candidate\n"
    "\n\ndef test_one(board):\n    assert board\n"
)


def passing(path):
    """Write a passing host suite and a passing target suite."""
    write_suite(path, "host_suite")
    write_suite(path, "target_suite")


def failing_host(path):
    """Write a failing host suite."""
    write_suite(path, "host_suite", passing=False)


def candidate_fixture(path):
    """Write a passing host suite and a target suite whose fixture takes `bench_candidate`."""
    write_suite(path, "host_suite")
    (path / "target_suite").mkdir(exist_ok=True)
    (path / "target_suite" / "test_one.py").write_text(CANDIDATE_SUITE)


def states(*of_each):
    """Map the stage names in order to the given states."""
    return dict(zip(NAMES, of_each, strict=True))


def one(stage, outcome="passed"):
    """The (kind, name, outcome) rows of the one test a `write_suite` suite holds."""
    return [("test", f"{stage}/test_one.py::test_one", outcome)]


P, S, N = "passed", "skipped", "not-started"
REAL_RUNS = {
    "passing": (
        passing,
        {},
        states(P, P, P, P, P, P, P, P, P),
        {"host_suite": one("host_suite"), "target_suite": one("target_suite")},
        "passed",
        None,
    ),
    "skip-build": (
        lambda path: write_suite(path, "target_suite"),
        {"skip_build": True},
        states(S, S, S, S, S, P, P, P, P),
        {"target_suite": one("target_suite")},
        "passed",
        None,
    ),
    "failing suite": (
        failing_host,
        {},
        states(P, P, P, P, "failed", N, N, N, P),
        {"host_suite": one("host_suite", "failed")},
        "failed",
        errors.CandidateFailure,
    ),
    "fixture taking bench_candidate": (
        candidate_fixture,
        {},
        states(P, P, P, P, P, P, P, P, P),
        {
            "host_suite": one("host_suite"),
            "target_suite": [("setup", "board", P), *one("target_suite")],
        },
        "passed",
        None,
    ),
    "error": (
        lambda path: None,
        {"precondition": "false", "post": False},
        states(P, "error", N, N, N, N, N, N, N),
        {},
        "error",
        errors.BenchFailure,
    ),
}


@pytest.mark.parametrize(
    ("setup", "options", "expected", "sections", "result", "raises"),
    REAL_RUNS.values(),
    ids=REAL_RUNS,
)
def test_a_log_written_by_a_real_bench_test_run_parses_into_the_model(
    tmp_path, setup, options, expected, sections, result, raises
):
    """The parser reads what a run's `BenchTest` wrote: stage states, result, sha, pr, sections
    and the real report.jsonl outcome and failure lines, for each way a run can end."""
    layer = make_layer(tmp_path, precondition=options.get("precondition", "true"), extra=setup)
    post = None if options.get("post") is False else (lambda failure, run_dir: None)
    try:
        run_all(
            tmp_path,
            layer,
            post=post,
            skip_build=options.get("skip_build", False),
            kind="run",
            pr=7,
        )
        raised = None
    except Exception as exc:
        raised = exc

    assert type(raised) is (raises or type(None))
    (run,) = Records(tmp_path / "records").runs()
    assert (run.kind, run.ref, run.pr, run.result) == ("run", "HEAD", 7, result)
    assert {s.name: s.state for s in run.stages} == expected
    assert len(next(stage.sha for stage in run.stages if stage.sha)) == 40
    for name in ("host_suite", "target_suite"):
        found = stage_of(run, name).sections
        assert [(s.kind, s.name, s.outcome) for s in found] == sections.get(name, [])
        assert all(bool(s.failure) == (s.outcome == "failed") for s in found)


def test_a_committed_real_host_record_parses_into_the_model():
    """A scrubbed record of a real `bench test`: stage states, sha, build output left on the
    stage, the setup row and the bracketed absolute nodeid of the real target suite."""
    run = real_run()

    assert (run.kind, run.ref[:7], run.pr, run.result) == ("test", "39e00d7", None, "passed")
    assert run.ended - run.started == timedelta(minutes=10, seconds=13)
    assert [(s.name, s.state) for s in run.stages] == [
        (name, "passed") for name in ("checkout", "precondition", "build", "bundle", "host_suite")
    ] + [("board_checkout", "not-started"), ("board_precondition", "not-started")] + [
        ("target_suite", "passed")
    ]
    assert len(stage_of(run, "checkout").sha) == 40
    build = stage_of(run, "build")
    assert build.sections == ()
    assert any("Tasks Summary" in line for line in build.lines)
    assert [(s.kind, s.outcome) for s in stage_of(run, "host_suite").sections] == [
        ("test", "passed")
    ] * 2
    target = stage_of(run, "target_suite").sections
    assert [(s.kind, s.outcome) for s in target] == [("setup", "passed")] + [("test", "passed")] * 4
    assert target[0].name == "install_candidate"
    assert target[-1].name.endswith(
        "test_instance_reaches_out[/srv/bench/tests/replay/sets/cards4-live/flows.har]"
    )


def test_the_started_line_names_the_run_after_its_pid_and_an_older_one_has_no_name():
    named = parse(mark("run started kind=test ref=main pid=5 name=hand-zero-1-abc1234"))
    unnamed = parse(mark("run started kind=test ref=main pid=5"))

    assert (named.pid, named.name) == (5, "hand-zero-1-abc1234")
    assert (unnamed.pid, unnamed.name) == (5, None)


def test_a_log_of_two_trees_parses_into_separate_checkout_and_precondition_stages():
    text = log(
        mark("run started kind=test ref=main"),
        mark("stage checkout started", 0),
        mark("stage checkout passed sha=" + "a" * 40, 0, 2),
        mark("stage precondition started", 1),
        mark("stage precondition passed", 1, 2),
        mark("stage board_checkout started", 20),
        mark("stage board_checkout passed sha=" + "b" * 40, 20, 2),
        mark("stage board_precondition started", 21),
        mark("stage board_precondition passed", 21, 2),
    )

    run = parse(text)

    assert [
        (s.name, s.state) for s in run.stages if "checkout" in s.name or "precondition" in s.name
    ] == [
        ("checkout", "passed"),
        ("precondition", "passed"),
        ("board_checkout", "passed"),
        ("board_precondition", "passed"),
    ]
    assert stage_of(run, "checkout").sha == "a" * 40
    assert stage_of(run, "board_checkout").sha == "b" * 40


def test_a_skipped_stage_with_a_reason_is_skipped():
    text = log(
        mark("run started kind=test ref=main"),
        *(
            mark(f"stage {name} skipped reason=image exists")
            for name in ("checkout", "precondition", "build", "bundle", "host_suite")
        ),
    )

    run = parse(text)

    for name in ("checkout", "precondition", "build", "bundle", "host_suite"):
        assert stage_of(run, name).state == "skipped", name
