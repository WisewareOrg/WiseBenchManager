"""The plugin's own record (run.json's fields, the reportlog path) and the bench_candidate fixture."""

import json
import os
import re
import subprocess
import sys
from pathlib import Path
from types import SimpleNamespace

import pytest

from wisebench.fixtures.plugin import SETUP_ERROR_EXIT_STATUS, write_mark


def _records_written(*folders: Path) -> list[Path]:
    """Every report.jsonl and run.json under `folders`.

    Args:
        *folders: The directories searched.

    Returns:
        The files, sorted.
    """
    return sorted(found for folder in folders for name in ("report.jsonl", "run.json") for found in folder.rglob(name))


def _run_one_passing_test(pytester: pytest.Pytester, record_dir: Path) -> Path:
    """Run one passing test under the plugin; the record folder it wrote to.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        record_dir: The record folder the plugin writes to.

    Returns:
        `record_dir`.
    """
    pytester.makepyfile("def test_pass():\n    assert True\n")
    result = pytester.runpytest()
    result.assert_outcomes(passed=1)
    return record_dir


@pytest.mark.parametrize(
    ("body", "expected_exit_status"),
    [
        ("def test_pass():\n    assert True\n", 0),
        ("def test_fail():\n    assert False\n", 1),
    ],
)
def test_run_json_has_the_named_fields(
    pytester: pytest.Pytester, job_record_dir: Path, body: str, expected_exit_status: int
) -> None:
    """run.json has exactly the always-present fields, with the right exit_status.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        job_record_dir: The run's record folder, as `BENCH_RECORD_DIR` names it.
        body: The test module's source.
        expected_exit_status: The exit status pytest returns for it.
    """
    pytester.makepyfile(body)
    result = pytester.runpytest()
    assert result.ret == expected_exit_status
    data = json.loads((job_record_dir / "run.json").read_text())
    assert set(data) == {"version", "command_line", "start", "end", "exit_status"}
    assert data["version"]
    assert data["command_line"]
    assert data["start"] < data["end"]
    assert data["exit_status"] == expected_exit_status


def test_reportlog_lands_under_the_results_dir(pytester: pytest.Pytester, job_record_dir: Path) -> None:
    """report.jsonl lands under the results directory.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        job_record_dir: The run's record folder, as `BENCH_RECORD_DIR` names it.
    """
    run_dir = _run_one_passing_test(pytester, job_record_dir)
    assert (run_dir / "report.jsonl").is_file()


def test_run_json_carries_the_bench_fields_that_are_set(
    pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, job_record_dir: Path
) -> None:
    """run.json carries test_commit and set from their env vars, and omits unset fields.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
        job_record_dir: The run's record folder, as `BENCH_RECORD_DIR` names it.
    """
    monkeypatch.setenv("BENCH_SHA", "deadbeef")
    monkeypatch.setenv("BENCH_SET", "scratch-set")
    run_dir = _run_one_passing_test(pytester, job_record_dir)
    data = json.loads((run_dir / "run.json").read_text())
    assert data["test_commit"] == "deadbeef"
    assert "tree" not in data
    assert data["set"] == "scratch-set"
    assert "skip_build" not in data


def test_run_json_carries_skip_build_when_set(
    pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, job_record_dir: Path
) -> None:
    """run.json carries skip_build when BENCH_SKIP_BUILD is set.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
        job_record_dir: The run's record folder, as `BENCH_RECORD_DIR` names it.
    """
    monkeypatch.setenv("BENCH_SKIP_BUILD", "true")
    run_dir = _run_one_passing_test(pytester, job_record_dir)
    data = json.loads((run_dir / "run.json").read_text())
    assert data["skip_build"] == "true"


BROKEN_FIXTURE = """
    import pytest

    @pytest.fixture
    def broken():
        raise RuntimeError("board unreachable")

    def test_one(broken):
        pass
"""


def test_a_fixture_setup_error_substitutes_the_exit_status(pytester: pytest.Pytester, job_record_dir: Path) -> None:
    """In a job, a fixture erroring during setup substitutes SETUP_ERROR_EXIT_STATUS for pytest's own.

    The status is substituted in the exit code and in run.json.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        job_record_dir: The run's record folder, as `BENCH_RECORD_DIR` names it.
    """
    pytester.makepyfile(BROKEN_FIXTURE)

    result = pytester.runpytest()

    assert result.ret == SETUP_ERROR_EXIT_STATUS
    data = json.loads((job_record_dir / "run.json").read_text())
    assert data["exit_status"] == SETUP_ERROR_EXIT_STATUS


def test_a_fixture_setup_error_outside_a_job_still_exits_with_the_substituted_status(
    pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, bench_clone: SimpleNamespace
) -> None:
    """Outside a job the exit code is SETUP_ERROR_EXIT_STATUS and no run.json is written.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
        bench_clone: The fake state folder.
    """
    monkeypatch.delenv("BENCH_RECORD_DIR", raising=False)
    pytester.makepyfile(BROKEN_FIXTURE)

    result = pytester.runpytest()

    assert result.ret == SETUP_ERROR_EXIT_STATUS
    written = _records_written(bench_clone.root.parent, pytester.path)
    assert written == [], f"a run outside a job wrote {written}; it must write no record"


def test_bench_candidate_defaults_to_none(pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch) -> None:
    """bench_candidate is None without --bench-candidate.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
    """
    pytester.makepyfile("""
        def test_candidate_is_none(bench_candidate):
            assert bench_candidate is None
    """)
    result = pytester.runpytest()
    result.assert_outcomes(passed=1)


def test_bench_candidate_reads_the_command_line_option(
    pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch
) -> None:
    """bench_candidate reads --bench-candidate's value.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
    """
    pytester.makepyfile("""
        def test_candidate_is_the_built_commit(bench_candidate):
            assert bench_candidate == "deadbeef"
    """)
    result = pytester.runpytest("--bench-candidate", "deadbeef")
    result.assert_outcomes(passed=1)


def test_a_run_outside_a_job_writes_no_record_and_prints_no_bench_line(
    pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, bench_clone: SimpleNamespace
) -> None:
    """With BENCH_RECORD_DIR unset, nothing is written and no `bench:` line prints.

    No report.jsonl or run.json is written anywhere.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
        bench_clone: The fake state folder.
    """
    monkeypatch.delenv("BENCH_RECORD_DIR", raising=False)
    pytester.makepyfile("def test_pass():\n    assert True\n")

    result = pytester.runpytest("-s")

    result.assert_outcomes(passed=1)
    written = _records_written(bench_clone.root.parent, pytester.path)
    assert written == [], f"a run outside a job wrote {written}; it must write no record"
    assert not any(line.startswith("bench:") for line in result.outlines)


def test_record_dir_receives_the_records_directly_with_no_stamp_folder(
    pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, bench_clone: SimpleNamespace
) -> None:
    """With BENCH_RECORD_DIR set, report.jsonl and run.json land directly in it.

    Args:
        pytester: Runs pytest on files made in a scratch directory.
        monkeypatch: Patches the environment and attributes for this test only.
        bench_clone: The fake state folder.
    """
    record_dir = pytester.path / "direct"
    monkeypatch.setenv("BENCH_RECORD_DIR", str(record_dir))
    pytester.makepyfile("def test_pass():\n    assert True\n")
    result = pytester.runpytest()
    result.assert_outcomes(passed=1)
    assert sorted(p.name for p in record_dir.iterdir()) == ["report.jsonl", "run.json"]
    written = _records_written(bench_clone.root.parent, pytester.path)
    assert written == [record_dir / "report.jsonl", record_dir / "run.json"]


def test_write_mark_starts_on_a_fresh_line_only_when_the_file_does_not_end_in_one(tmp_path: Path) -> None:
    """write_mark prepends a newline to a file not ending in one, and adds none to one that does.

    Args:
        tmp_path: The test's own temporary directory.
    """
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


@pytest.mark.usefixtures("job_record_dir")
def test_the_marker_hooks_mark_a_test_queued_and_started_and_only_candidate_fixtures_set_up(
    pytester: pytest.Pytester, tmp_path: Path
) -> None:
    """With BENCH_RECORD_DIR set, a run marks each test queued and started.

    It marks the setup of a fixture that takes bench_candidate and of no other.

    Args:
        pytester: Makes the test module the child pytest runs.
        tmp_path: Holds the log the child pytest writes.
    """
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
