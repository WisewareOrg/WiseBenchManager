"""`Records`: a records folder read into runs, newest first, a run re-read only when a file of it
changed.
"""

import json
import os
from pathlib import Path

import pytest
from status_helpers import STAMP, TEST_STARTED, mark, queued, rep, stage_of

from wisebench.tui.records import Records

ROOT = os.geteuid() == 0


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
    head = TEST_STARTED + mark("stage build started", 1)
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
    files are not runs.
    """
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
    text = (
        TEST_STARTED
        + mark("stage target_suite started", 1)
        + queued("t.py::a", "t.py::b")
        + mark("test started t.py::a", 1, 2)
        + mark("test started t.py::b", 1, 3)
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
