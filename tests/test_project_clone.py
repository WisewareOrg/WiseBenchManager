"""The bench's own clone and worktrees: made when missing, kept between jobs, fetched at queue time.

`bench test` on a host that holds only its configuration: the project clone `<state>/clone` is made
when a job is queued, and the builder's and the board's trees are worktrees of it, made when the
job's phase begins and kept for the next job. The ssh URL of the project is read from git's own
`url.insteadOf`, so the clone comes from the toy layer's local origin.
"""

import contextlib
from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace

import pytest
from bench_host import GITHUB_REPO, MACHINE, BenchHost, Coordinator, Step, ToyLayer, ToyWorld
from helpers import add_settings, run_unit_settings, settings_file

BUILDER_STEPS = ["precondition", "build", "bundle", "host_suite"]
BOARD_STEPS = ["precondition", "target_suite"]
JOBS = [
    pytest.param((), ["builder", "checkout"], id="a full job"),
    pytest.param(("--skip-build",), ["checkout"], id="a --skip-build job"),
]


class TestAHostThatHoldsOnlyItsConfiguration:
    """A bench whose state folder holds settings and a board's access file, and nothing else."""

    @pytest.fixture(autouse=True)
    def _bench(
        self,
        bench_clone: SimpleNamespace,
        coordinator: Coordinator,
        tmp_path: Path,
        monkeypatch: pytest.MonkeyPatch,
        toy_world: ToyWorld,
    ) -> Iterator[None]:
        """Set up the places, the toy layer, the bench host and the settings; kill its jobs at teardown.

        Args:
            bench_clone: The fake state folder.
            coordinator: The real coordinator the places are made on.
            tmp_path: The test's own temporary directory.
            monkeypatch: Restores the environment at teardown.
            toy_world: The session's world.

        Yields:
            None: While the bench is set up; its jobs are killed at teardown.
        """
        self.coordinator, self.tmp, self.monkeypatch = coordinator, tmp_path, monkeypatch
        coordinator.create_place("build")
        coordinator.create_place("prod", machine=MACHINE)
        self.layer = ToyLayer(tmp_path / "layer", toy_world)
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, toy_world)
        self.bench.open_board("prod")
        self.bench.serve_origin_as_github(self.layer)
        self.github_table = f'[github]\nrepo = "{GITHUB_REPO}"\n'
        add_settings(self.github_table)
        add_settings(run_unit_settings())
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def trees(self, names: list[str]) -> list[Path]:
        """The paths of the named trees of the bench: `builder` and `checkout`.

        Args:
            names: The trees' names.

        Returns:
            Their paths, in the order named.
        """
        paths = {
            "builder": self.bench.root / "builder",
            "checkout": self.bench.board("prod") / "checkout",
        }
        return [paths[name] for name in names]

    def assert_a_job_runs_to_its_end(self, *options: str, ref: str | None = None) -> None:
        """Run `bench test --board prod` and assert it starts a job that ends.

        Args:
            *options: Options of `bench test`.
            ref: The ref to test; the toy layer's first commit when None.
        """
        started = self.bench.run("test", "--board", "prod", *options, ref or self.layer.sha)
        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert self.bench.jobs_after_waiting() == [], "the job ends"

    def steps_since(self, count: int) -> list[Step]:
        """The toy layer's logged steps after the first `count`.

        Args:
            count: How many steps to skip.

        Returns:
            The later steps.
        """
        return self.layer.steps()[count:]

    def test_the_clone_is_made_when_the_job_is_queued_and_holds_no_tree_before_a_phase_begins(self) -> None:
        """With the builder held, the queued job has made the clone, and neither tree."""
        self.coordinator.hold("build")

        started = self.bench.run("test", "--board", "prod", self.layer.sha)
        waiting = self.coordinator.reservations_once(lambda found: len(found) == 1)

        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert len(waiting) == 1, f"the job waits for the builder: {waiting}"
        assert self.bench.worktrees() == {self.bench.clone.resolve()}, (
            "the clone is made at queue time and holds no tree yet"
        )
        assert not (self.bench.root / "builder").exists(), "no builder tree before its phase"

    @pytest.mark.parametrize(("options", "phases"), JOBS)
    def test_a_job_makes_the_clone_and_the_trees_it_runs_in_as_worktrees_of_it(
        self, options: tuple[str, ...], phases: list[str]
    ) -> None:
        """A job's steps run at its commit, each phase in its own worktree of the one clone.

        Args:
            options: The options of `bench test`.
            phases: The trees the job runs in.
        """
        sha = self.layer.sha

        self.assert_a_job_runs_to_its_end(*options)

        expected = {self.bench.clone.resolve(), *(tree.resolve() for tree in self.trees(phases))}
        assert self.bench.worktrees() == expected, (
            f"the trees the job ran in are worktrees of the one clone: {self.bench.worktrees()}"
        )
        ran = [(each.step, each.cwd) for each in self.layer.steps()]
        by_phase = {"builder": BUILDER_STEPS, "checkout": BOARD_STEPS}
        want = [
            (step, str(tree)) for name, tree in zip(phases, self.trees(phases), strict=True) for step in by_phase[name]
        ]
        assert ran == want, f"each phase runs in its own tree: {ran}"
        heads = {each.head for each in self.layer.steps()}
        assert heads == {sha}, f"every step runs at the job's commit {sha}: {heads}"

    @pytest.mark.parametrize(("options", "phases"), JOBS)
    def test_a_second_job_reuses_the_clone_and_the_trees(self, options: tuple[str, ...], phases: list[str]) -> None:
        """A file left in each tree by the first job is still there for the second, at the later commit.

        Args:
            options: The options of `bench test`.
            phases: The trees the jobs run in.
        """
        self.assert_a_job_runs_to_its_end(*options)
        trees = self.trees(phases)
        for tree in trees:
            (tree / "kept.txt").write_text("left by the first job\n")
        before = self.bench.worktrees()
        first_steps = len(self.layer.steps())
        later = self.layer.commit("later")

        self.assert_a_job_runs_to_its_end(*options, ref=later)

        assert self.bench.worktrees() == before, "the second job makes no tree"
        for tree in trees:
            assert (tree / "kept.txt").exists(), f"the second job keeps what is in {tree}"
        second = self.steps_since(first_steps)
        assert second, "the second job ran its steps"
        assert {each.head for each in second} == {later}, f"it ran at its own commit {later}"
        assert {each.cwd for each in second} == {str(tree) for tree in trees}, "it ran in the first job's trees"

    @pytest.mark.parametrize(
        "replacement",
        ["", '[github]\nrepo = "acme/unreachable"\n'],
        ids=["no repo configured", "a configured repo ssh cannot reach"],
    )
    def test_a_clone_that_cannot_be_made_refuses_the_job(self, replacement: str) -> None:
        """With no repo to clone or one ssh cannot reach, `bench test` exits 2 with git's own failure.

        Args:
            replacement: The settings text that replaces the `[github]` table.
        """
        settings_file().write_text(settings_file().read_text().replace(self.github_table, replacement))
        self.monkeypatch.setenv("GIT_SSH_COMMAND", "false")

        refused = self.bench.run("test", "--board", "prod", self.layer.sha)

        assert refused.returncode == 2, f"bench test refuses with exit 2: {refused}"
        assert refused.stderr.startswith("BENCH ERROR: git clone: "), (
            f"it gives the clone's own failure: {refused.stderr!r}"
        )
        assert self.bench.jobs() == [], "no job is started"
