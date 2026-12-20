"""`bench run`, the CI tick: one job per CI board per merge-queue entry, against a real coordinator.

GitHub is the one thing faked: `Check`'s calls answer from `bench_host.GitHub`, in this process.
Every board is held by someone else and every image is kept, so each job the tick starts waits in
its board's line, where labgrid lists it.
"""

import contextlib
from pathlib import Path

import pytest
from bench_host import GITHUB_REPO, BenchHost, GitHub, LayerMock, until
from helpers import add_settings, git, has_commit, run_unit_settings, settings_file

from wisebench import cli
from wisebench.lab import bench_run
from wisebench.lab.bench_test import CandidateFailure

ZERO, THREE = "raspberrypi0-wifi", "raspberrypi3"


class TestTheCiTick:
    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch, layer_project, capsys):
        self.coordinator, self.root = coordinator, bench_clone.root
        self.tmp, self.capsys = tmp_path, capsys
        coordinator.create_place("build")
        coordinator.create_place("zero", machine=ZERO, ci="yes")
        coordinator.create_place("three", machine=THREE, ci="yes")
        coordinator.create_place("prod", machine=ZERO)
        self.layer = LayerMock(tmp_path / "layer", layer_project)
        self.first, self.second = self.layer.commit("first entry"), self.layer.commit("second")
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, layer_project)
        self.bench.add_builder(self.layer)
        for board in ("zero", "three", "prod"):
            self.bench.add_board(board, self.layer)
            coordinator.hold(board)
        for sha in (self.first, self.second):
            for machine in (ZERO, THREE):
                self.bench.keep_image(sha, machine)
        key = tmp_path / "app.pem"
        key.write_text("not-a-real-key")
        add_settings(
            f'[github]\nrepo = "acme/layer"\napp_id = 7\nprivate_key = "{key}"\ncheck = "bench"\n'
        )
        add_settings(run_unit_settings())
        self.github = GitHub(monkeypatch)
        self.github.entries = [
            {"pr": 1, "title": "first", "sha": self.first},
            {"pr": 2, "title": "second", "sha": self.second},
            {"pr": 3, "title": "not built yet", "sha": None},
        ]
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def waiting(self, count):
        """Wait for `count` reservations; `(place, user, prio)` of each there then."""
        found = self.coordinator.reservations_once(lambda found: len(found) >= count)
        return {(each.filters.get("name"), each.user, each.prio) for each in found}

    def job(self, board, sha):
        """`(place, user, prio)` of the CI job of `sha` on `board`, waiting for its board."""
        return (board, f"ci-{board}-{sha[:7]}", -2)

    def tick_twice(self):
        """Tick, wait for its two jobs to reserve, as the timer's minute would, then tick again."""
        cli.main(["run"])
        self.waiting(2)
        cli.main(["run"])

    def test_a_tick_starts_one_job_per_ci_board_for_its_first_entry_without_the_check(self):
        ticked = cli.main(["run"])
        waiting = self.waiting(2)

        assert ticked == 0, f"the tick exits 0, not {ticked}"
        assert waiting == {self.job("zero", self.first), self.job("three", self.first)}, (
            f"each CI board's job is the head entry's, at priority -2, under its name: {waiting}"
        )
        assert len(self.github.started) == 2, (
            f"the second entry is the next tick's: {self.github.started}"
        )

    def test_ticks_post_each_types_check_in_progress_once_per_entry(self):
        self.tick_twice()
        self.waiting(4)

        cli.main(["run"])

        assert sorted(self.github.started) == sorted(
            [
                (self.first, f"bench ({ZERO})"),
                (self.first, f"bench ({THREE})"),
                (self.second, f"bench ({ZERO})"),
                (self.second, f"bench ({THREE})"),
            ]
        ), f"each type's check is started on each built entry once: {self.github.started}"

    def test_an_entry_that_carries_a_types_check_gets_no_job_of_that_type(self):
        self.github.runs.append((self.first, f"bench ({ZERO})"))

        cli.main(["run"])
        waiting = self.waiting(2)

        assert (self.first, f"bench ({ZERO})") not in self.github.started, (
            f"an answered entry is not started again for its type: {self.github.started}"
        )
        assert self.job("zero", self.first) not in waiting, (
            f"no job of the answered type is started: {waiting}"
        )
        assert self.job("three", self.first) in waiting, (
            f"the other type's job is started: {waiting}"
        )

    def test_a_third_tick_starts_nothing_more(self):
        self.tick_twice()
        self.waiting(4)

        cli.main(["run"])

        assert len(self.github.started) == 4, (
            f"a tick after every entry is answered starts no check run: {self.github.started}"
        )

    @pytest.mark.parametrize("closed", ["env.yaml is out", "the board is DISABLED"])
    def test_a_tick_starts_nothing_on_a_closed_ci_board_and_goes_on(self, closed):
        if closed == "env.yaml is out":
            (self.bench.board("zero") / "env.yaml").unlink()
        else:
            self.bench.disabled("zero").parent.mkdir(parents=True, exist_ok=True)
            self.bench.disabled("zero").write_text("a fault\n")

        ticked = cli.main(["run"])
        waiting = self.waiting(1)

        assert ticked == 0, f"a closed board is no error; the tick exits 0, not {ticked}"
        assert [name for _, name in self.github.started].count(f"bench ({ZERO})") == 0, (
            f"nothing is posted for the closed board's type ({closed}): {self.github.started}"
        )
        assert waiting == {self.job("three", self.first)}, (
            f"only the open CI board's job waits ({closed}): {waiting}"
        )

    def test_each_job_carries_the_id_of_the_check_its_tick_started(self):
        cli.main(["run"])
        self.waiting(2)

        jobs = self.bench.job_arguments()
        carried = {(job["sha"], job["board"], job["check_id"]) for job in jobs}
        started = {
            (self.first, board, self.github.started.index((self.first, f"bench ({machine})")) + 1)
            for board, machine in (("zero", ZERO), ("three", THREE))
        }
        assert carried == started, f"each job carries its type's check id: {carried}"

    def test_a_board_takes_the_merge_queues_entries_in_githubs_order(self):
        self.tick_twice()
        reservations = self.coordinator.reservations_once(lambda found: len(found) >= 4)

        created = {each.user: each.created for each in reservations}
        for board in ("zero", "three"):
            first, second = (created[f"ci-{board}-{sha[:7]}"] for sha in (self.first, self.second))
            assert first < second, f"{board} waits for the first entry before the second"

    @pytest.mark.parametrize(
        ("failure", "conclusion", "title"),
        [
            (None, "success", "PASS"),
            (
                CandidateFailure("target_suite failed\nE   assert False"),
                "failure",
                "target_suite failed",
            ),
            (
                OSError("cannot read /home/example/.config/wisebench/bench.env: refused"),
                "failure",
                "bench fault",
            ),
        ],
        ids=["passed", "failed", "bench fault"],
    )
    def test_a_ci_jobs_verdict_completes_its_check(self, failure, conclusion, title):
        job = bench_run.Job(
            str(self.root),
            "zero",
            ZERO,
            sha=self.first,
            ref=self.first,
            kind="run",
            pr=1,
            set_name=None,
            skip_build=False,
            check_id=42,
            pytest_args=[],
        )

        job._post(failure, Path("/anywhere/20261130T000000Z"))

        assert self.github.completed == [
            (f"bench ({ZERO})", 42, conclusion, title, "boards/zero/records/20261130T000000Z")
        ], f"the type's check 42 is completed with the verdict: {self.github.completed}"

    def test_a_ci_job_completes_the_check_its_tick_started(self):
        self.github.serve_jobs(self.tmp)
        self.github.entries = [{"pr": 1, "title": "first", "sha": self.first}]
        self.coordinator.release("zero")

        cli.main(["run"])
        completed = until(self.github.completed_in_jobs, bool, 60)

        check_id = self.github.started.index((self.first, f"bench ({ZERO})")) + 1
        (record,) = self.bench.records("zero")
        summary = f"boards/zero/records/{record.parent.name}"
        assert completed == [(f"bench ({ZERO})", check_id, "success", "PASS", summary)], (
            f"zero's job completes its type's check {check_id} with its verdict: {completed}"
        )

    def test_a_ci_job_that_cannot_post_its_verdict_ends_as_a_bench_fault(self):
        self.github.serve_jobs(self.tmp, fails="GitHub is down")
        self.github.entries = [{"pr": 1, "title": "first", "sha": self.first}]
        self.coordinator.release("zero")

        cli.main(["run"])
        ended = until(self.zero_markers, lambda markers: markers[-1:] == ["run error"], 60)

        assert ended[-1:] == ["run error"], f"zero's record ends run error: {ended}"
        reason = self.bench.disabled("zero").read_text().splitlines()[1]
        assert reason == "GitHub is down", f"zero's DISABLED gives the post's failure: {reason!r}"

    def test_a_ci_place_with_no_machine_tag_stops_the_tick_before_it_starts_anything(self):
        self.coordinator.create_place("bare", ci="yes")
        self.coordinator.hold("bare")
        self.bench.add_board("bare", self.layer)

        ticked = cli.main(["run"])

        assert ticked == 2, f"the tick refuses with exit 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert "labgrid has no place bare with a machine tag" in err, f"it says why: {err!r}"
        assert self.github.started == [], f"no check is started: {self.github.started}"
        assert self.coordinator.reservations() == [], "no job waits in labgrid"

    def test_the_tick_fetches_origin_into_the_clone_before_it_starts_a_check(self):
        pushed_since = self.layer.commit("pushed after the clone")
        for machine in (ZERO, THREE):
            self.bench.keep_image(pushed_since, machine)
        self.github.entries = [{"pr": 4, "title": "pushed since", "sha": pushed_since}]

        ticked = cli.main(["run"])
        waiting = self.waiting(2)

        assert ticked == 0, f"the tick exits 0, not {ticked}"
        assert has_commit(self.bench.clone, pushed_since), "the merge-queue commit is fetched"
        assert waiting == {self.job("zero", pushed_since), self.job("three", pushed_since)}, (
            f"the jobs of the fetched commit are started: {waiting}"
        )

    def test_a_tick_whose_fetch_fails_starts_no_check_and_closes_no_board(self):
        git(self.bench.clone, "remote", "set-url", "origin", str(self.tmp / "gone.git"))

        ticked = cli.main(["run"])

        assert ticked == 2, f"the tick fails with exit 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: git fetch: "), f"it gives the fetch's failure: {err!r}"
        assert self.github.started == [], f"no check is started: {self.github.started}"
        assert self.coordinator.reservations() == [], "no job waits in labgrid"
        assert not self.bench.disabled("zero").exists(), "no board is DISABLED by a tick's fault"

    def zero_markers(self):
        """The `bench:` markers of every record on zero, oldest first, the time left out."""
        text = "".join(each.read_text() for each in self.bench.records("zero"))
        return [line.split(" ", 2)[2] for line in text.splitlines() if line.startswith("bench: ")]


class TestATickOnAHostWithNoTrees:
    """A host that holds only its configuration: no clone, no builder, no board checkout."""

    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch, layer_project, capsys):
        self.coordinator, self.root, self.capsys = coordinator, bench_clone.root, capsys
        coordinator.create_place("zero", machine=ZERO, ci="yes")
        coordinator.hold("zero")
        self.layer = LayerMock(tmp_path / "layer", layer_project)
        self.sha = self.layer.sha
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, layer_project)
        self.bench.open_board("zero")
        self.bench.serve_origin_as_github(self.layer)
        self.bench.keep_image(self.sha, ZERO)
        key = tmp_path / "app.pem"
        key.write_text("not-a-real-key")
        add_settings(
            f'[github]\nrepo = "{GITHUB_REPO}"\napp_id = 7\nprivate_key = "{key}"\n'
            'check = "bench"\n'
        )
        add_settings(run_unit_settings())
        self.github = GitHub(monkeypatch)
        self.github.entries = [{"pr": 1, "title": "first", "sha": self.sha}]
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def test_a_tick_makes_the_clone_and_starts_the_job(self):
        ticked = cli.main(["run"])
        found = self.coordinator.reservations_once(lambda found: len(found) == 1)

        assert ticked == 0, f"the tick exits 0, not {ticked}: {self.capsys.readouterr().err!r}"
        assert [(each.user, each.prio) for each in found] == [(f"ci-zero-{self.sha[:7]}", -2)], (
            f"the job of the head entry waits for its board: {found}"
        )
        assert has_commit(self.bench.clone, self.sha), "the tick made the clone"

    def test_a_tick_whose_clone_cannot_be_made_starts_no_check_and_closes_no_board(
        self, monkeypatch
    ):
        settings = settings_file()
        settings.write_text(settings.read_text().replace(GITHUB_REPO, "acme/unreachable"))
        monkeypatch.setenv("GIT_SSH_COMMAND", "false")

        ticked = cli.main(["run"])

        assert ticked == 2, f"the tick fails with exit 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: git clone: "), f"it gives the clone's failure: {err!r}"
        assert self.github.started == [], f"no check is started: {self.github.started}"
        assert self.coordinator.reservations() == [], "no job waits in labgrid"
        assert not self.bench.disabled("zero").exists(), "no board is DISABLED by a tick's fault"

    def test_a_jobs_verdict_is_posted_before_any_tree_is_read(self):
        job = bench_run.Job(
            str(self.root),
            "zero",
            ZERO,
            sha=self.sha,
            ref=self.sha,
            kind="run",
            pr=1,
            set_name=None,
            skip_build=False,
            check_id=42,
            pytest_args=[],
        )

        job._post(None, Path("/anywhere/20261130T000000Z"))

        assert self.github.completed == [
            (f"bench ({ZERO})", 42, "success", "PASS", "boards/zero/records/20261130T000000Z")
        ], f"the check is completed from the host's settings alone: {self.github.completed}"
