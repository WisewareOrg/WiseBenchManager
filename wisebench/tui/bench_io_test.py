"""`BenchIO`: what the watch view reads of one board from labgrid, answered by its stand-in."""

import pytest
from labgrid_stand_in import install
from status_helpers import OLDER, STAMP, run_log

from wisebench.tui import bench_io


class BenchIOCase:
    """The test's own state folder, and labgrid answering from its stand-in."""

    @pytest.fixture(autouse=True)
    def _bench_io(self, bench_clone, monkeypatch):
        self.labgrid = install(monkeypatch)
        self.root = bench_clone.root


class TestTheLiveRunOnABoard(BenchIOCase):
    """README "Commands", `bench status --watch`: the board's lock decides its live run.

    The live run is the unfinished record whose name holds the board.
    """

    HOLDER, WAITER = "hand-prod-aaaaaaa", "hand-prod-bbbbbbb"

    @pytest.fixture(autouse=True)
    def _board(self, _bench_io):
        self.labgrid.create_place("prod")
        records = self.root / "boards" / "prod" / "records"
        for stamp, name in ((OLDER, self.HOLDER), (STAMP, self.WAITER)):
            (records / stamp).mkdir(parents=True)
            (records / stamp / "bench.log").write_text(run_log("target_suite", name=name))
        (records.parent / "env.yaml").write_text("targets: {}\n")
        self.labgrid.hold("prod", user=self.HOLDER)
        self.labgrid.reserve("prod", self.WAITER, -1)

    def test_the_run_holding_the_board_is_first_and_live_though_a_newer_one_waits(self):
        seen = bench_io.BenchIO(self.root, "prod").look()

        first = seen.runs[0].record
        assert first == OLDER, f"the holder's run comes first, not {first}"
        live = seen.bench.live
        assert live is True, f"the run holding the board is live, not live={live}"

    def test_with_the_board_free_a_waiting_jobs_newer_run_is_not_live(self):
        self.labgrid.release("prod", user=self.HOLDER)

        seen = bench_io.BenchIO(self.root, "prod").look()

        first = seen.runs[0].record
        assert first == STAMP, f"the newest run comes first, not {first}"
        live = seen.bench.live
        assert live is False, f"a job waiting for the board is not live on it, not live={live}"


class TestTheJobsOfABoard(BenchIOCase):
    """README "Commands", `bench status --watch`: what waits for the board, in either line.

    A job waits in its board's line or in the builder's (ADR 0005 rev 4: labgrid is the queue).
    """

    @pytest.fixture(autouse=True)
    def _places(self, _bench_io):
        for place in ("build", "zero", "alpha"):
            self.labgrid.create_place(place)

    def test_the_boards_own_line_comes_first_then_its_jobs_waiting_for_the_builder(self):
        self.labgrid.reserve("build", "hand-zero-1111111", -1)
        self.labgrid.reserve("build", "hand-alpha-2222222", -1)
        self.labgrid.reserve("zero", "ci-zero-3333333", -2)

        jobs = bench_io.BenchIO(self.root, "zero").jobs()

        names = [each["name"] for each in jobs]
        assert names == ["ci-zero-3333333", "hand-zero-1111111"], (
            f"zero's own line, then its job waiting for the builder, not another board's: {names}"
        )
