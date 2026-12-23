"""The plugin against real pytest runs: its record, its markers and its fixtures.

Its record is run.json's fields and the reportlog path; its fixtures are `bench_candidate` and
`bench_image`.
"""

import json
import re
import subprocess
import sys
from pathlib import Path
from typing import Any

import pytest

from tests.contract.pytester_suite import SuiteCase
from wisebench.fixtures.plugin import SETUP_ERROR_EXIT_STATUS

PASSING = "def test_pass():\n    assert True\n"
FAILING = "def test_fail():\n    assert False\n"
BROKEN_FIXTURE = """
    import pytest

    @pytest.fixture
    def broken():
        raise RuntimeError("board unreachable")

    def test_one(broken):
        pass
"""
RUN_JSON_FIELDS = {"version", "command_line", "start", "end", "exit_status"}


class TestARecordInAJob(SuiteCase):
    """README "The record": in a job, the plugin writes `report.jsonl` and `run.json`.

    `BENCH_RECORD_DIR` names the suite's folder and the records land directly in it.
    """

    @pytest.fixture(autouse=True)
    def _job(self, _suite: None) -> None:
        """Run as a job does: `BENCH_RECORD_DIR` names the record folder.

        Args:
            _suite: Orders this fixture after the suite case's own fixture.
        """
        self.record_dir = self.in_a_job()

    def run_json(self) -> dict[str, Any]:
        """The suite's `run.json`, parsed.

        Returns:
            The parsed `run.json`.
        """
        return json.loads((self.record_dir / "run.json").read_text())

    @pytest.mark.parametrize(("body", "exit_status"), [(PASSING, 0), (FAILING, 1)])
    def test_run_json_has_the_named_fields(self, body: str, exit_status: int) -> None:
        """Run json has the named fields.

        Args:
            body: The suite's module text.
            exit_status: The exit status pytest ends with.
        """
        result = self.run(body)

        data = self.run_json()
        assert result.ret == exit_status, f"pytest exits {exit_status}, not {result.ret}"
        assert set(data) == RUN_JSON_FIELDS, f"run.json's fields: {sorted(data)}"
        assert data["version"], f"the version the suite ran under: {data['version']!r}"
        assert data["command_line"], f"the pytest command line: {data['command_line']!r}"
        assert data["start"] < data["end"], f"it starts before it ends: {data}"
        assert data["exit_status"] == exit_status, f"run.json's exit status: {data}"

    def test_the_records_land_directly_in_the_record_dir_with_no_stamp_folder(self) -> None:
        """The records land directly in the record dir with no stamp folder."""
        self.run(PASSING)

        names = sorted(path.name for path in self.record_dir.iterdir())
        written = self.written("report.jsonl", "run.json")
        expected = [self.record_dir / "report.jsonl", self.record_dir / "run.json"]
        assert names == ["report.jsonl", "run.json"], f"the record dir holds: {names}"
        assert written == expected, f"the records are written there and nowhere else: {written}"

    def test_run_json_carries_the_bench_fields_that_are_set(self) -> None:
        """`test_commit` and `set` come from their variables.

        A field whose variable is unset is left out.
        """
        self.monkeypatch.setenv("BENCH_SHA", "deadbeef")
        self.monkeypatch.setenv("BENCH_SET", "scratch-set")

        self.run(PASSING)

        data = self.run_json()
        bench = {key: data[key] for key in data.keys() - RUN_JSON_FIELDS}
        assert bench == {"test_commit": "deadbeef", "set": "scratch-set"}, (
            f"only the set variables, under their field names: {bench}"
        )

    def test_run_json_carries_skip_build_when_set(self) -> None:
        """Run json carries skip build when set."""
        self.monkeypatch.setenv("BENCH_SKIP_BUILD", "true")

        self.run(PASSING)

        data = self.run_json()
        assert data.get("skip_build") == "true", f"skip_build from BENCH_SKIP_BUILD: {data}"

    def test_a_fixture_setup_error_substitutes_the_exit_status(self) -> None:
        """Pytest's own status is replaced, in the exit code and in run.json."""
        result = self.run(BROKEN_FIXTURE)

        data = self.run_json()
        bound = SETUP_ERROR_EXIT_STATUS
        assert result.ret == bound, f"pytest exits {bound}, not {result.ret}"
        assert data["exit_status"] == bound, f"run.json's exit status is {bound}: {data}"

    def test_the_marker_hooks_mark_a_test_queued_and_started_and_only_candidate_fixtures_set_up(
        self,
    ) -> None:
        """Each test is marked queued and started.

        A fixture's setup is marked only when it takes `bench_candidate`.
        """
        self.write(
            name="test_one",
            source="""
            import pytest

            @pytest.fixture
            def board(bench_candidate):
                return bench_candidate

            @pytest.fixture
            def plain():
                return 1

            def test_one(board, plain):
                assert board is None
            """,
        )
        log = self.pytester.path / "bench.log"

        with log.open("a+b") as out:
            subprocess.run(
                [sys.executable, "-m", "pytest", "--capture=tee-sys"],
                cwd=self.pytester.path,
                stdout=out,
                check=True,
            )

        marks = re.findall(r"bench: \S+ (.*)", log.read_text())
        assert marks == [
            "test queued test_one.py::test_one",
            "setup board started",
            "test started test_one.py::test_one",
        ], f"queued, the candidate fixture's setup, then started: {marks}"


class TestOutsideAJob(SuiteCase):
    """README "The record": run on its own, the plugin writes no record and prints no `bench:`."""

    def test_a_run_outside_a_job_writes_no_record_and_prints_no_bench_line(self) -> None:
        """A run outside a job writes no record and prints no bench line."""
        result = self.run(PASSING, "-s")

        written = self.written("report.jsonl", "run.json")
        bench = [line for line in result.outlines if line.startswith("bench:")]
        assert result.ret == 0, f"the test passes: {result.ret}"
        assert written == [], f"a run outside a job wrote {written}; it must write no record"
        assert bench == [], f"no bench: line prints: {bench}"

    def test_a_fixture_setup_error_outside_a_job_still_exits_with_the_substituted_status(self) -> None:
        """A fixture setup error outside a job still exits with the substituted status."""
        result = self.run(BROKEN_FIXTURE)

        written = self.written("report.jsonl", "run.json")
        bound = SETUP_ERROR_EXIT_STATUS
        assert result.ret == bound, f"pytest exits {bound}, not {result.ret}"
        assert written == [], f"a run outside a job wrote {written}; it must write no record"


class TestTheFixtures(SuiteCase):
    """README "What a layer provides": `bench_candidate` and `bench_image`, `None` outside a run."""

    @pytest.mark.parametrize(
        ("fixture", "args", "expected"),
        [
            ("bench_candidate", (), None),
            ("bench_candidate", ("--bench-candidate", "deadbeef"), "deadbeef"),
            ("bench_image", (), None),
            (
                "bench_image",
                ("--bench-image", "/kept/update-bundle.raucb"),
                Path("/kept/update-bundle.raucb"),
            ),
        ],
        ids=["candidate unset", "candidate", "image unset", "image as a path"],
    )
    def test_a_fixture_is_its_command_line_option_and_none_without_it(
        self, fixture: str, args: tuple[str, ...], expected: str | Path | None
    ) -> None:
        """A fixture is its command line option and none without it.

        Args:
            fixture: The fixture's name.
            args: The command-line arguments given to pytest.
            expected: The value the fixture has.
        """
        body = f"def test_value({fixture}):\n    print('VALUE=' + repr({fixture}))\n"

        result = self.run(body, "-s", *args)

        values = [line.split("VALUE=")[1] for line in result.outlines if "VALUE=" in line]
        assert values == [repr(expected)], f"{fixture} with {args} is {expected!r}: {values}"
