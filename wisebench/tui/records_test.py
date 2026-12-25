"""`Records`: a records folder read into runs, newest first.

A run is re-read only when one of its files changed.
"""

import json
import os
from collections.abc import Callable
from pathlib import Path

import pytest

from tests.status_helpers import STAMP, TEST_STARTED, mark, queued, rep, stage_of
from wisebench.tui.records import Records
from wisebench.tui.runlog import Stage

ROOT = os.geteuid() == 0


def remove(run_dir: Path) -> None:
    """Remove a run's folder and its log.

    Args:
        run_dir: The run's folder.
    """
    (run_dir / "bench.log").unlink()
    run_dir.rmdir()


def unreadable(run_dir: Path) -> None:
    """Grow a run's log, then make it unreadable.

    Args:
        run_dir: The run's folder.
    """
    (run_dir / "bench.log").write_text(TEST_STARTED + "more\n")
    (run_dir / "bench.log").chmod(0)


class TestRecords:
    """README "The record" and "Running it": the watch reads the board's records as they grow.

    Each run's `bench.log` and its suites' `report.jsonl`, from the board's records folder.
    """

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path) -> None:
        """Read the records folder `tmp_path`.

        Args:
            tmp_path: The test's own temporary directory.
        """
        self.folder = tmp_path
        self.records = Records(tmp_path)

    def write(
        self,
        name: str = STAMP,
        text: str = "",
        reports: dict[str, list[dict]] | None = None,
        raw: bytes | None = None,
    ) -> Path:
        """Write run `name`'s `bench.log`, and each suite's `report.jsonl`; the run's folder.

        Args:
            name: The run's folder name.
            text: The text of the run's `bench.log`.
            reports: Each suite's report lines, by suite name.
            raw: The bytes of `bench.log`, taking the place of `text`.

        Returns:
            The run's folder.
        """
        run_dir = self.folder / name
        run_dir.mkdir(parents=True)
        (run_dir / "bench.log").write_bytes(raw if raw is not None else text.encode())
        for suite, lines in (reports or {}).items():
            (run_dir / suite).mkdir()
            body = "".join(json.dumps(line) + "\n" for line in lines)
            (run_dir / suite / "report.jsonl").write_text(body)
        return run_dir

    def append(self, run_dir: Path, data: bytes) -> None:
        """Append raw bytes to run `run_dir`'s `bench.log`.

        Args:
            run_dir: The run's folder.
            data: The bytes to append.
        """
        with open(run_dir / "bench.log", "ab") as log:
            log.write(data)

    def build(self) -> Stage:
        """The build stage of the newest run, as the folder stands.

        Returns:
            The build stage.
        """
        return stage_of(self.records.runs()[0], "build")

    def refs(self) -> list[str | None]:
        """The ref of each run, newest first.

        Returns:
            The refs.
        """
        return [run.ref for run in self.records.runs()]

    def test_crlf_and_invalid_utf8_are_read_without_raising(self) -> None:
        """Crlf and invalid utf8 are read without raising."""
        raw = (
            TEST_STARTED.replace("\n", "\r\n")
            + mark("stage build started", 1).replace("\n", "\r\n")
            + "out \xff line\r\n"
            + mark("stage build passed", 2).replace("\n", "\r\n")
        ).encode("latin-1")
        self.write(raw=raw)

        (run,) = self.records.runs()

        build = stage_of(run, "build")
        assert run.ref == "main", f"the started line is read through its CR: ref {run.ref!r}"
        assert build.state == "passed", f"the build's end is read through its CR: {build.state}"
        assert build.lines == ("out � line",), f"a bad byte is replaced: {build.lines}"

    def test_a_last_line_without_its_newline_is_held_until_the_newline_lands(self) -> None:
        """A last line without its newline is held until the newline lands."""
        run_dir = self.write(text=TEST_STARTED + mark("stage build started", 1) + "half an output line")

        before_newline = self.build().lines
        self.append(run_dir, b"\n")
        after_newline = self.build().lines
        self.append(run_dir, mark("stage build passed", 2).rstrip("\n").encode())
        held_state = self.build().state
        self.append(run_dir, b"\n")
        landed_state = self.build().state

        assert before_newline == (), f"a line with no newline yet is held: {before_newline}"
        assert after_newline == ("half an output line",), f"it lands with it: {after_newline}"
        assert held_state == "open", f"a marker with no newline yet is held: {held_state}"
        assert landed_state == "passed", f"it lands with it: {landed_state}"

    def test_runs_are_newest_first_by_stamp_then_numeric_suffix_and_need_a_bench_log(self) -> None:
        """`-10` sorts after `-2`; the bare stamp is suffix 1.

        Folders without bench.log, and plain files, are not runs.
        """
        for name in (STAMP, f"{STAMP}-2", f"{STAMP}-10", "20261111T000000Z", "20261109T000000Z"):
            self.write(name, TEST_STARTED)
        (self.folder / "20261112T000000Z" / "host_suite").mkdir(parents=True)
        (self.folder / "DISABLED").write_text("x\n")

        found = [run.record for run in self.records.runs()]

        assert found == [
            "20261111T000000Z",
            f"{STAMP}-10",
            f"{STAMP}-2",
            STAMP,
            "20261109T000000Z",
        ], f"newest first, a suffix read as a number: {found}"

    def test_suite_reports_are_read_from_each_suites_report_jsonl_and_a_cut_last_line_is_ignored(
        self,
    ) -> None:
        """Suite reports are read from each suites report jsonl and a cut last line is ignored."""
        run_dir = self.write(
            text=(
                TEST_STARTED
                + mark("stage target_suite started", 1)
                + queued("t.py::a", "t.py::b")
                + mark("test started t.py::a", 1, 2)
                + mark("test started t.py::b", 1, 3)
            ),
            reports={
                "target_suite": [
                    rep("t.py::a", "call", "passed"),
                    rep("t.py::a", "teardown", "passed"),
                ]
            },
        )
        with open(run_dir / "target_suite" / "report.jsonl", "a") as report:
            report.write('{"$report_type": "TestReport", "nodeid": "t.py::b", "wh')

        (run,) = self.records.runs()

        outcomes = {s.name: s.outcome for s in stage_of(run, "target_suite").sections}
        assert outcomes == {"t.py::a": "passed", "t.py::b": "open"}, (
            f"a's report is read, b's cut line is not: {outcomes}"
        )

    @pytest.mark.parametrize(
        "damage",
        [
            pytest.param(remove, id="removed"),
            pytest.param(
                unreadable,
                id="unreadable",
                marks=pytest.mark.skipif(ROOT, reason="root reads a mode-000 file"),
            ),
        ],
    )
    def test_a_record_that_vanishes_or_cannot_be_read_drops_out_of_the_next_runs(
        self, damage: Callable[[Path], None]
    ) -> None:
        """A record that vanishes or cannot be read drops out of the next runs.

        Args:
            damage: Damages the run's folder.
        """
        self.write(STAMP, TEST_STARTED)
        bad = self.write("20261111T000000Z", TEST_STARTED)
        before = [run.record for run in self.records.runs()]
        damage(bad)

        left = [run.record for run in self.records.runs()]

        assert sorted(before) == sorted([STAMP, "20261111T000000Z"]), f"both runs are read before the damage: {before}"
        assert left == [STAMP], f"the damaged run drops out: {left}"

    def test_a_same_size_rewrite_with_the_old_mtime_is_not_reread_but_a_size_change_is(self) -> None:
        """A same size rewrite with the old mtime is not reread but a size change is."""
        new = mark("run started kind=test ref=bbbb")
        path = self.write(text=mark("run started kind=test ref=aaaa")) / "bench.log"
        before = path.stat()
        first = self.refs()

        path.write_text(new)
        os.utime(path, ns=(before.st_atime_ns, before.st_mtime_ns))
        same_size = self.refs()
        path.write_text(new + mark("stage checkout started", 1))
        grown = self.refs()

        assert first == ["aaaa"], f"the first read: {first}"
        assert same_size == ["aaaa"], f"a same size and mtime rewrite is not read: {same_size}"
        assert grown == ["bbbb"], f"a change of size is read: {grown}"

    def test_a_records_folder_that_does_not_exist_holds_no_runs(self) -> None:
        """A records folder that does not exist holds no runs.

        Guards against the views failing when the records folder does not exist yet (`Records.runs`).
        """
        records = Records(self.folder / "absent")

        found = records.runs()

        assert found == [], f"a missing folder is an empty board: {found}"

    def test_a_bench_log_without_a_run_started_line_is_not_a_run(self) -> None:
        """A bench.log without a run started line is not a run, and a run with one beside it is.

        Guards against a log with no run started line being listed as a run (`Records.runs`).
        """
        self.write("20261111T000000Z", "no marker here\n")
        self.write(STAMP, TEST_STARTED)

        found = [run.record for run in self.records.runs()]

        assert found == [STAMP], f"only the run that started is listed: {found}"
