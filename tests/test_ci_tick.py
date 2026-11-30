"""`bench run`, the CI tick: one job per CI board per merge-queue entry, against a real coordinator.

GitHub is the one thing faked: `Check`'s calls answer from `GitHub`, in this process only. Every
board is held by someone else and every image is kept, so each job the tick starts waits in its
board's line, where labgrid lists it.
"""

import contextlib
import inspect

import pytest
from bench_host import BenchHost, ToyLayer
from helpers import add_settings, run_unit_settings

from wisebench import check, cli

ZERO, THREE = "raspberrypi0-wifi", "raspberrypi3"
REAL_INIT = check.Check.__init__


class GitHub:
    """The merge queue and the check runs on its commits, as the tick's `Check` sees them.

    Args:
        entries (list[dict]): The merge queue, `{pr, title, sha}` each.
        runs (list[tuple[str, str]]): `(sha, check name)` of every check run on a commit.
        started (list[tuple[str, str]]): `(sha, check name)` of every check run `start` made.
    """

    def __init__(self, monkeypatch):
        self.entries, self.runs, self.started = [], [], []
        github = self

        def __init__(self, repo, app_id, private_key, check, machine):
            inspect.signature(REAL_INIT).bind(self, repo, app_id, private_key, check, machine)
            self.name = f"{check} ({machine})"

        def merge_queue(self):
            return [dict(entry) for entry in github.entries]

        def posted(self, sha):
            return (sha, self.name) in github.runs

        def start(self, sha):
            github.runs.append((sha, self.name))
            github.started.append((sha, self.name))
            return len(github.runs)

        def complete(self, check_id, conclusion, title, summary):
            pass

        for fake in (__init__, merge_queue, posted, start, complete):
            monkeypatch.setattr(check.Check, fake.__name__, fake, raising=False)


class TestTheCiTick:
    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch):
        self.coordinator = coordinator
        coordinator.create_place("build")
        coordinator.create_place("zero", machine=ZERO, ci="yes")
        coordinator.create_place("three", machine=THREE, ci="yes")
        coordinator.create_place("prod", machine=ZERO)
        self.layer = ToyLayer(tmp_path / "layer")
        self.first, self.second = self.layer.commit("first entry"), self.layer.commit("second")
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch)
        self.bench.add_builder(self.layer)
        for board in ("zero", "three", "prod"):
            self.bench.add_board(board, self.layer)
            coordinator.hold(board)
        for sha in (self.first, self.second):
            for machine in (ZERO, THREE):
                self.bench.image(sha, machine).mkdir(parents=True)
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

    def test_a_tick_starts_one_job_per_ci_board_per_built_entry(self):
        ticked = cli.main(["run"])
        waiting = self.waiting(4)

        assert ticked == 0, f"the tick exits 0, not {ticked}"
        assert waiting == {
            self.job("zero", self.first),
            self.job("three", self.first),
            self.job("zero", self.second),
            self.job("three", self.second),
        }, f"one job per CI board per built entry, at priority -2, under its name: {waiting}"

    def test_a_tick_posts_each_types_check_in_progress_once_per_entry(self):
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
        waiting = self.waiting(3)

        assert (self.first, f"bench ({ZERO})") not in self.github.started, (
            f"an answered entry is not started again for its type: {self.github.started}"
        )
        assert self.job("zero", self.first) not in waiting, (
            f"no job of the answered type is started: {waiting}"
        )
        assert self.job("three", self.first) in waiting, (
            f"the other type's job is started: {waiting}"
        )

    def test_a_second_tick_starts_nothing_more(self):
        cli.main(["run"])
        self.waiting(4)

        cli.main(["run"])

        assert len(self.github.started) == 4, (
            f"the second tick starts no check run: {self.github.started}"
        )

    @pytest.mark.parametrize("closed", ["env.yaml is out", "the board is DISABLED"])
    def test_a_tick_starts_nothing_on_a_closed_ci_board_and_goes_on(self, closed):
        if closed == "env.yaml is out":
            (self.bench.board("zero") / "env.yaml").unlink()
        else:
            self.bench.disabled("zero").parent.mkdir(parents=True, exist_ok=True)
            self.bench.disabled("zero").write_text("a fault\n")

        ticked = cli.main(["run"])
        waiting = self.waiting(2)

        assert ticked == 0, f"a closed board is no error; the tick exits 0, not {ticked}"
        assert [name for _, name in self.github.started].count(f"bench ({ZERO})") == 0, (
            f"nothing is posted for the closed board's type ({closed}): {self.github.started}"
        )
        assert waiting == {self.job("three", self.first), self.job("three", self.second)}, (
            f"only the open CI board's jobs wait ({closed}): {waiting}"
        )
