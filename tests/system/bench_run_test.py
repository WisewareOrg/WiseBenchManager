"""`bench run`, the CI tick, against a real coordinator: the jobs it starts, and their verdicts.

GitHub is the one thing mocked: `Check`'s calls answer from `helpers.GitHub`, in this process.
Every board is held by someone else and every image is kept, so each job the tick starts waits in
its board's line, where labgrid lists it.
"""

import pytest

from tests.bench_host import HostCase
from tests.helpers import (
    MACHINE,
    OTHER_MACHINE,
    GitHub,
    add_settings,
    github_app,
    remove_settings,
    run_unit_settings,
    until,
)
from wisebench import cli


class TestTheCiTick(HostCase):
    """README "Commands", `bench run`, and "The job"."""

    @pytest.fixture(autouse=True)
    def _bench(self, _host: None) -> None:
        """Make the boards and hold them, keep each entry's images, and set up the GitHub mock and its merge queue.

        Args:
            _host: Orders this fixture after the host is made.
        """
        self.coordinator.create_place("zero", machine=MACHINE, ci="yes")
        self.coordinator.create_place("three", machine=OTHER_MACHINE, ci="yes")
        self.coordinator.create_place("prod", machine=MACHINE)
        self.first, self.second = self.layer.commit("first entry"), self.layer.commit("second")
        self.bench.add_builder(self.layer)
        for board in ("zero", "three", "prod"):
            self.bench.add_board(board, self.layer)
            self.coordinator.hold(board)
        for sha in (self.first, self.second):
            for machine in (MACHINE, OTHER_MACHINE):
                self.bench.keep_image(sha, machine)
        github_app(self.tmp)
        add_settings(run_unit_settings())
        self.github = GitHub(self.monkeypatch)
        self.github.entries = [
            {"pr": 1, "title": "first", "sha": self.first},
            {"pr": 2, "title": "second", "sha": self.second},
            {"pr": 3, "title": "not built yet", "sha": None},
        ]

    def waiting(self, count: int) -> set[tuple[str | None, str, float]]:
        """Wait for `count` reservations; `(place, user, prio)` of each there then.

        Args:
            count: How many reservations to wait for.

        Returns:
            The place, user and priority of each reservation.
        """
        found = self.coordinator.reservations_once(lambda found: len(found) >= count)
        return {(each.filters.get("name"), each.user, each.prio) for each in found}

    def job(self, board: str, sha: str) -> tuple[str, str, int]:
        """`(place, user, prio)` of the CI job of `sha` on `board`, waiting for its board.

        Args:
            board: The board's name.
            sha: The commit the job tests.

        Returns:
            The place, user and priority.
        """
        return (board, f"ci-{board}-{sha[:7]}", -2)

    def test_a_tick_starts_one_job_per_ci_board_for_its_first_entry_without_the_check(self) -> None:
        """(i) `bench run`: each detached CI job waits under its own name at -2."""
        ticked = cli.main(["run"])
        waiting = self.waiting(2)

        assert ticked == 0, f"the tick exits 0, not {ticked}"
        assert waiting == {self.job("zero", self.first), self.job("three", self.first)}, (
            f"each CI board's job is the head entry's, at priority -2, under its name: {waiting}"
        )
        started = self.github.started
        assert len(started) == 2, f"the second entry is the next tick's: {started}"

    def test_a_tick_runs_without_a_run_unit(self) -> None:
        """(i) `bench run` on a host whose settings have no `[run]` table."""
        settings = remove_settings(run_unit_settings())
        assert "[run]" not in settings, f"the settings have no [run] table: {settings!r}"

        ticked = cli.main(["run"])
        waiting = self.waiting(2)

        assert ticked == 0, f"the tick exits 0 with no [run] unit, not {ticked}"
        assert waiting == {self.job("zero", self.first), self.job("three", self.first)}, (
            f"each CI board's job waits as it does with a [run] unit: {waiting}"
        )

    def test_a_ci_job_completes_the_check_its_tick_started(self) -> None:
        """(i) and (ii): the check id crosses from the tick into the detached job, which posts."""
        self.github.serve_jobs(self.tmp)
        self.github.entries = [{"pr": 1, "title": "first", "sha": self.first}]
        self.coordinator.release("zero")

        cli.main(["run"])
        completed = until(self.github.completed_in_jobs, bool, 60)

        check_id = self.github.started.index((self.first, f"bench ({MACHINE})")) + 1
        record = self.assert_one_record("zero")
        summary = f"boards/zero/records/{record.parent.name}"
        assert completed == [(f"bench ({MACHINE})", check_id, "success", "PASS", summary)], (
            f"zero's job completes its type's check {check_id} with its verdict: {completed}"
        )
