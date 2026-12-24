"""`plugin`: the runner's marker lines in a suite's log, and what importing it needs."""

import json
import os
import subprocess
import sys
from collections.abc import Iterator
from pathlib import Path

import pytest

from wisebench.fixtures import plugin
from wisebench.fixtures.plugin import write_mark


class TestWriteMark:
    """README "The record": the runner's lines are `bench: <ISO time> <event>`, each on its own."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path) -> None:
        """Point the log at a file in the test's temporary folder.

        Args:
            tmp_path: The test's temporary folder.
        """
        self.log = tmp_path / "bench.log"

    def mark(self) -> None:
        """Append the marker `event` to the log through a descriptor opened as the runner does."""
        fd = os.open(self.log, os.O_RDWR | os.O_APPEND)
        try:
            write_mark(fd, "event")
        finally:
            os.close(fd)

    @pytest.mark.parametrize(
        ("before", "kept"),
        [(b"partial output", "partial output"), (b"whole line\n", "whole line")],
        ids=["a partial line", "a whole line"],
    )
    def test_a_mark_starts_on_a_fresh_line_only_when_the_file_does_not_end_in_one(
        self, before: bytes, kept: str
    ) -> None:
        """A mark gets its own line, with a newline added first only after a partial line.

        Args:
            before: The log's contents before the mark.
            kept: The text the line before the mark must keep.
        """
        self.log.write_bytes(before)

        self.mark()

        lines = self.log.read_text().split("\n")
        assert lines[0] == kept, f"the line before the mark is kept as {kept!r}: {lines}"
        assert lines[1].startswith("bench: "), f"the mark is the next line, none blank: {lines}"
        assert lines[1].endswith(" event"), f"the mark ends with its event: {lines}"


class TestTheImportBoundary:
    """ADR 0002 rev 1, replay with mitmproxy: mitmproxy runs only as processes of its own environment."""

    def test_the_runner_and_its_plugin_import_without_mitmproxy(self) -> None:
        """A fresh interpreter, since an import already made in this one would hide the import."""
        blocked = "import sys; sys.modules['mitmproxy'] = None; import wisebench.fixtures.plugin"

        result = subprocess.run([sys.executable, "-c", blocked], capture_output=True, text=True)

        assert result.returncode == 0, f"the plugin imports without mitmproxy: {result.stderr}"


class TestRunRecord:
    """The plugin writes `report.jsonl`, `run.json` and marker lines only when `BENCH_RECORD_DIR` is set."""

    @pytest.fixture(autouse=True)
    def _setup(self, pytester: pytest.Pytester, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> Iterator[None]:
        """Write the inner suite (the plugin loads through its entry point) and send its marker lines to a file.

        Args:
            pytester: Runs the inner suite in process.
            monkeypatch: Restores the environment and the marker descriptor.
            tmp_path: Holds the record folder and the marker file.

        Yields:
            None: While the marker file is open.
        """
        self.pytester, self.monkeypatch = pytester, monkeypatch
        self.record = tmp_path / "record"
        self.marks = tmp_path / "marks.log"
        fd = os.open(self.marks, os.O_RDWR | os.O_APPEND | os.O_CREAT)
        monkeypatch.setattr(plugin, "_STDOUT_FD", fd)
        pytester.makeini("[pytest]\naddopts = -p no:randomly\n")
        pytester.makepyfile(
            test_inner="""
            import pytest

            @pytest.fixture
            def layer(bench_candidate):
                return bench_candidate

            def test_one(layer):
                pass

            def test_two():
                pass
            """
        )
        yield
        os.close(fd)

    def in_a_job(self) -> None:
        """Set `BENCH_RECORD_DIR`, and the commit and set the plugin records."""
        self.monkeypatch.setenv(plugin.BENCH_RECORD_DIR, str(self.record))
        self.monkeypatch.setenv(plugin.BENCH_SHA, "abc123")
        self.monkeypatch.setenv(plugin.BENCH_SET, "smoke")
        self.monkeypatch.delenv(plugin.BENCH_SKIP_BUILD, raising=False)

    def test_a_job_run_writes_run_json_with_its_command_line_and_environment_fields(self) -> None:
        """`run.json` holds the version, command line, times, exit status and each set field."""
        self.in_a_job()

        result = self.pytester.runpytest_inprocess("-q")

        data = json.loads((self.record / "run.json").read_text())
        assert result.ret == 0 and data["exit_status"] == 0, f"the run passes: {result.ret} {data}"
        assert data["test_commit"] == "abc123" and data["set"] == "smoke", f"the set fields are kept: {data}"
        assert "skip_build" not in data, f"a field whose variable is unset is left out: {data}"
        assert "-q" in data["command_line"], f"the command line is recorded: {data['command_line']}"
        assert {"version", "start", "end"} <= set(data), f"the version and times are recorded: {sorted(data)}"
        assert (self.record / "report.jsonl").is_file(), "pytest-reportlog writes into the record folder"

    def test_a_job_run_marks_each_test_queued_each_layer_setup_and_each_test_started(self) -> None:
        """The marker lines name every queued test, the setup of a fixture taking `bench_candidate`, and each start."""
        self.in_a_job()

        self.pytester.runpytest_inprocess()

        events = [line.split(" ", 2)[2] for line in self.marks.read_text().splitlines()]
        assert events == [
            "test queued test_inner.py::test_one",
            "test queued test_inner.py::test_two",
            "setup layer started",
            "test started test_inner.py::test_one",
            "test started test_inner.py::test_two",
        ], f"the marks are {events}"

    def test_a_run_outside_a_job_writes_no_record_and_no_marks(self) -> None:
        """Without `BENCH_RECORD_DIR` neither `run.json` nor a marker line is written."""
        self.monkeypatch.delenv(plugin.BENCH_RECORD_DIR, raising=False)

        result = self.pytester.runpytest_inprocess()

        assert result.ret == 0, f"the run passes: {result.ret}"
        assert self.marks.read_text() == "", "no marker line is written"
        assert not self.record.exists(), "no record folder is made"

    @pytest.mark.parametrize("job", [True, False], ids=["in a job", "outside a job"])
    def test_a_setup_error_ends_the_session_with_exit_status_90(self, job: bool) -> None:
        """A fixture erroring in setup replaces pytest's exit status with 90, and `run.json` records it.

        Args:
            job: Whether `BENCH_RECORD_DIR` is set.
        """
        self.pytester.makepyfile(
            test_broken="""
            import pytest

            @pytest.fixture
            def broken():
                raise RuntimeError("setup failed")

            def test_x(broken):
                pass
            """
        )
        if job:
            self.in_a_job()

        result = self.pytester.runpytest_inprocess("test_broken.py")

        assert result.ret == plugin.SETUP_ERROR_EXIT_STATUS == 90, f"the exit status is {result.ret}"
        if job:
            recorded = json.loads((self.record / "run.json").read_text())["exit_status"]
            assert recorded == 90, f"run.json records {recorded}"

    def test_the_candidate_and_image_options_reach_the_fixtures_and_default_to_none(self) -> None:
        """`--bench-candidate` and `--bench-image` give `bench_candidate` and a `Path` for `bench_image`."""
        self.pytester.makepyfile(
            test_options="""
            from pathlib import Path

            def test_given(bench_candidate, bench_image):
                assert bench_candidate == "deadbeef"
                assert bench_image == Path("/images/a.img")
                assert isinstance(bench_image, Path)
            """
        )
        self.pytester.makepyfile(
            test_defaults="""
            def test_absent(bench_candidate, bench_image):
                assert bench_candidate is None
                assert bench_image is None
            """
        )

        given = self.pytester.runpytest_inprocess(
            "test_options.py", "--bench-candidate", "deadbeef", "--bench-image", "/images/a.img"
        )
        absent = self.pytester.runpytest_inprocess("test_defaults.py")

        assert given.ret == 0, f"the given options are read: {given.stdout.str()}"
        assert absent.ret == 0, f"the absent options are None: {absent.stdout.str()}"
