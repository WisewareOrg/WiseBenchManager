"""The plugin's own record (run.json's fields, the reportlog path) and the bench_candidate
fixture."""

import json
import os
import re
import subprocess
import sys

import pytest

from wisebench.plugin import SETUP_ERROR_EXIT_STATUS, write_mark


@pytest.fixture(autouse=True)
def _record_dir(monkeypatch, bench_clone):
    """Record each run in one stamp folder under the board's records, as the runner does."""
    monkeypatch.setenv("BENCH_RECORD_DIR", str(bench_clone.records / "20260101T000000Z"))


def _run_one_passing_test(pytester, monkeypatch, bench_clone):
    pytester.makepyfile("def test_pass():\n    assert True\n")
    result = pytester.runpytest()
    result.assert_outcomes(passed=1)
    run_dirs = list(bench_clone.records.iterdir())
    assert len(run_dirs) == 1
    return run_dirs[0]


@pytest.mark.parametrize(
    ("body", "expected_exit_status"),
    [
        ("def test_pass():\n    assert True\n", 0),
        ("def test_fail():\n    assert False\n", 1),
    ],
)
def test_run_json_has_the_named_fields(
    pytester, monkeypatch, bench_clone, body, expected_exit_status
):
    """run.json has exactly the always-present fields, with the right exit_status."""
    pytester.makepyfile(body)
    result = pytester.runpytest()
    assert result.ret == expected_exit_status
    run_dirs = list(bench_clone.records.iterdir())
    assert len(run_dirs) == 1
    data = json.loads((run_dirs[0] / "run.json").read_text())
    assert set(data) == {"version", "command_line", "start", "end", "exit_status"}
    assert data["version"]
    assert data["command_line"]
    assert data["start"] < data["end"]
    assert data["exit_status"] == expected_exit_status


def test_reportlog_lands_under_the_results_dir(pytester, monkeypatch, bench_clone):
    """report.jsonl lands under the results directory."""
    run_dir = _run_one_passing_test(pytester, monkeypatch, bench_clone)
    assert (run_dir / "report.jsonl").is_file()


def test_run_json_carries_the_bench_fields_that_are_set(pytester, monkeypatch, bench_clone):
    """run.json carries test_commit and set from their env vars, and omits unset fields."""
    monkeypatch.setenv("BENCH_SHA", "deadbeef")
    monkeypatch.setenv("BENCH_SET", "scratch-set")
    run_dir = _run_one_passing_test(pytester, monkeypatch, bench_clone)
    data = json.loads((run_dir / "run.json").read_text())
    assert data["test_commit"] == "deadbeef"
    assert "tree" not in data
    assert data["set"] == "scratch-set"
    assert "skip_build" not in data


def test_run_json_carries_skip_build_when_set(pytester, monkeypatch, bench_clone):
    """run.json carries skip_build when BENCH_SKIP_BUILD is set."""
    monkeypatch.setenv("BENCH_SKIP_BUILD", "true")
    run_dir = _run_one_passing_test(pytester, monkeypatch, bench_clone)
    data = json.loads((run_dir / "run.json").read_text())
    assert data["skip_build"] == "true"


def test_a_fixture_setup_error_substitutes_the_exit_status(pytester, monkeypatch, bench_clone):
    """A fixture erroring during setup substitutes SETUP_ERROR_EXIT_STATUS for pytest's own."""
    pytester.makepyfile("""
        import pytest

        @pytest.fixture
        def broken():
            raise RuntimeError("board unreachable")

        def test_one(broken):
            pass
    """)
    result = pytester.runpytest()
    assert result.ret == SETUP_ERROR_EXIT_STATUS
    run_dirs = list(bench_clone.records.iterdir())
    data = json.loads((run_dirs[0] / "run.json").read_text())
    assert data["exit_status"] == SETUP_ERROR_EXIT_STATUS


def test_bench_candidate_defaults_to_none(pytester, monkeypatch):
    """bench_candidate is None without --bench-candidate."""
    pytester.makepyfile("""
        def test_candidate_is_none(bench_candidate):
            assert bench_candidate is None
    """)
    result = pytester.runpytest()
    result.assert_outcomes(passed=1)


def test_bench_candidate_reads_the_command_line_option(pytester, monkeypatch):
    """bench_candidate reads --bench-candidate's value."""
    pytester.makepyfile("""
        def test_candidate_is_the_built_commit(bench_candidate):
            assert bench_candidate == "deadbeef"
    """)
    result = pytester.runpytest("--bench-candidate", "deadbeef")
    result.assert_outcomes(passed=1)


def test_a_run_outside_the_runner_records_nothing_and_prints_no_bench_line(
    pytester, monkeypatch, bench_clone
):
    """With BENCH_RECORD_DIR unset, nothing is written and no `bench:` line prints."""
    monkeypatch.delenv("BENCH_RECORD_DIR", raising=False)
    pytester.makepyfile("def test_pass():\n    assert True\n")
    result = pytester.runpytest("-s")
    result.assert_outcomes(passed=1)
    assert list(bench_clone.records.iterdir()) == []
    assert not (pytester.path / "report.jsonl").exists()
    assert not any(line.startswith("bench:") for line in result.outlines)


def test_record_dir_receives_the_records_directly_with_no_stamp_folder(
    pytester, monkeypatch, bench_clone
):
    """With BENCH_RECORD_DIR set, report.jsonl and run.json land directly in it."""
    record_dir = pytester.path / "direct"
    monkeypatch.setenv("BENCH_RECORD_DIR", str(record_dir))
    pytester.makepyfile("def test_pass():\n    assert True\n")
    result = pytester.runpytest()
    result.assert_outcomes(passed=1)
    assert sorted(p.name for p in record_dir.iterdir()) == ["report.jsonl", "run.json"]
    assert list(bench_clone.records.iterdir()) == []


def test_write_mark_starts_on_a_fresh_line_only_when_the_file_does_not_end_in_one(tmp_path):
    """write_mark prepends a newline to a file not ending in one, and adds none to one that does."""
    unterminated = tmp_path / "unterminated.log"
    unterminated.write_bytes(b"partial output")
    terminated = tmp_path / "terminated.log"
    terminated.write_bytes(b"whole line\n")
    for path in (unterminated, terminated):
        fd = os.open(path, os.O_RDWR | os.O_APPEND)
        try:
            write_mark(fd, "event")
        finally:
            os.close(fd)

    unterminated_lines = unterminated.read_text().split("\n")
    assert unterminated_lines[0] == "partial output"
    assert unterminated_lines[1].startswith("bench: ")
    terminated_lines = terminated.read_text().split("\n")
    assert terminated_lines[0] == "whole line"
    assert terminated_lines[1].startswith("bench: ")


def test_the_marker_hooks_mark_a_test_queued_and_started_and_only_candidate_fixtures_set_up(
    pytester, monkeypatch, tmp_path
):
    """With BENCH_RECORD_DIR set, a run marks each test queued and started, and marks the setup
    of a fixture that takes bench_candidate and of no other."""
    monkeypatch.setenv("BENCH_RECORD_DIR", str(tmp_path / "record"))
    pytester.makepyfile(
        test_one="""
        import pytest

        @pytest.fixture
        def board(bench_candidate):
            return bench_candidate

        @pytest.fixture
        def plain():
            return 1

        def test_one(board, plain):
            assert board is None
    """
    )

    log = tmp_path / "bench.log"
    with log.open("a+b") as out:
        subprocess.run(
            [sys.executable, "-m", "pytest", "--capture=tee-sys"],
            cwd=pytester.path,
            stdout=out,
            check=True,
        )

    marks = re.findall(r"bench: \S+ (.*)", log.read_text())
    assert marks == [
        "test queued test_one.py::test_one",
        "setup board started",
        "test started test_one.py::test_one",
    ]
