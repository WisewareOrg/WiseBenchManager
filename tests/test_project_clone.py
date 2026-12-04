"""The bench's own clone and worktrees: made when missing, kept between jobs, fetched at queue time.

`bench test` on a host that holds only its configuration: the project clone `<state>/clone` is made
when a job is queued, and the builder's and the board's trees are worktrees of it, made when the
job's phase begins and kept for the next job. The ssh URL of the project is read from git's own
`url.insteadOf`, so the clone comes from the toy layer's local origin.
"""

import contextlib

import pytest
from bench_host import GITHUB_REPO, MACHINE, BenchHost, ToyLayer
from helpers import add_settings, git, has_commit, head_sha, run_unit_settings, settings_file

BUILDER_STEPS = ["precondition", "build", "bundle", "host_suite"]
BOARD_STEPS = ["precondition", "target_suite"]
JOBS = [
    pytest.param((), ["builder", "checkout"], id="a full job"),
    pytest.param(("--skip-build",), ["checkout"], id="a --skip-build job"),
]


class TestAHostThatHoldsOnlyItsConfiguration:
    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch):
        self.coordinator, self.tmp, self.monkeypatch = coordinator, tmp_path, monkeypatch
        coordinator.create_place("build")
        coordinator.create_place("prod", machine=MACHINE)
        self.layer = ToyLayer(tmp_path / "layer")
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch)
        self.bench.open_board("prod")
        self.bench.serve_origin_as_github(self.layer)
        self.github_table = f'[github]\nrepo = "{GITHUB_REPO}"\n'
        add_settings(self.github_table)
        add_settings(run_unit_settings())
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(self.bench.kill_jobs)
            yield

    def trees(self, names):
        """The paths of the named trees of the bench: `builder` and `checkout`."""
        paths = {
            "builder": self.bench.root / "builder",
            "checkout": self.bench.board("prod") / "checkout",
        }
        return [paths[name] for name in names]

    def run_job(self, *options, ref=None):
        """Run `bench test --board prod` to the end of its job; the finished `bench test`."""
        started = self.bench.run("test", "--board", "prod", *options, ref or self.layer.sha)
        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert self.bench.jobs_after_waiting() == [], "the job ends"
        return started

    def steps_since(self, count):
        """The toy layer's logged steps after the first `count`."""
        return self.layer.steps()[count:]

    def test_the_clone_is_made_when_the_job_is_queued_and_a_tree_when_its_phase_begins(self):
        self.coordinator.hold("build")

        started = self.bench.run("test", "--board", "prod", self.layer.sha)
        waiting = self.coordinator.reservations_once(lambda found: len(found) == 1)

        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert len(waiting) == 1, f"the job waits for the builder: {waiting}"
        assert self.bench.worktrees() == {self.bench.clone.resolve()}, (
            "the clone is made at queue time and holds no tree yet"
        )
        assert not (self.bench.root / "builder").exists(), "no builder tree before its phase"

        self.coordinator.release("build")
        assert self.bench.jobs_after_waiting() == [], "the job ends once it has the builder"
        assert (self.bench.root / "builder").resolve() in self.bench.worktrees(), (
            "the builder's tree is made when its phase begins"
        )

    @pytest.mark.parametrize(("options", "phases"), JOBS)
    def test_a_job_makes_the_clone_and_the_trees_it_runs_in_as_worktrees_of_it(
        self, options, phases
    ):
        sha = self.layer.sha

        self.run_job(*options)

        expected = {self.bench.clone.resolve(), *(tree.resolve() for tree in self.trees(phases))}
        assert self.bench.worktrees() == expected, (
            f"the trees the job ran in are worktrees of the one clone: {self.bench.worktrees()}"
        )
        ran = [(each.step, each.cwd) for each in self.layer.steps()]
        by_phase = {"builder": BUILDER_STEPS, "checkout": BOARD_STEPS}
        want = [
            (step, str(tree))
            for name, tree in zip(phases, self.trees(phases), strict=True)
            for step in by_phase[name]
        ]
        assert ran == want, f"each phase runs in its own tree: {ran}"
        heads = {each.head for each in self.layer.steps()}
        assert heads == {sha}, f"every step runs at the job's commit {sha}: {heads}"

    @pytest.mark.parametrize(("options", "phases"), JOBS)
    def test_a_second_job_reuses_the_clone_and_the_trees(self, options, phases):
        self.run_job(*options)
        trees = self.trees(phases)
        for tree in trees:
            (tree / "kept.txt").write_text("left by the first job\n")
        before = self.bench.worktrees()
        first_steps = len(self.layer.steps())
        later = self.layer.commit("later")

        self.run_job(*options, ref=later)

        assert self.bench.worktrees() == before, "the second job makes no tree"
        for tree in trees:
            assert (tree / "kept.txt").exists(), f"the second job keeps what is in {tree}"
        second = self.steps_since(first_steps)
        assert second, "the second job ran its steps"
        assert {each.head for each in second} == {later}, f"it ran at its own commit {later}"
        assert {each.cwd for each in second} == {str(tree) for tree in trees}, (
            "it ran in the first job's trees"
        )

    def test_dash_c_brings_an_unpushed_commit_into_the_clone_and_fetches_nothing_from_origin(self):
        self.bench.add_clone(self.layer)
        work = self.tmp / "work"
        self.layer.clone_to(work)
        (work / "change.txt").write_text("unpushed\n")
        git(work, "add", "change.txt")
        git(work, "-c", "user.email=a@b.invalid", "-c", "user.name=a", "commit", "-q", "-m", "x")
        unpushed = head_sha(work)
        pushed_since = self.layer.commit("pushed after the clone and the work copy")
        self.coordinator.hold("build")

        started = self.bench.run("test", "--board", "prod", "-C", str(work), unpushed)

        assert started.returncode == 0, f"bench test starts a job of {unpushed}: {started}"
        assert has_commit(self.bench.clone, unpushed), "the clone holds the directory's commit"
        assert not has_commit(self.bench.clone, pushed_since), "origin is not fetched for -C"

    def test_a_clone_that_cannot_be_made_refuses_the_job(self):
        settings_file().write_text(settings_file().read_text().replace(self.github_table, ""))
        self.monkeypatch.setenv("GIT_SSH_COMMAND", "false")

        refused = self.bench.run("test", "--board", "prod", self.layer.sha)

        assert refused.returncode == 2, f"bench test refuses with exit 2: {refused}"
        assert refused.stderr.startswith("BENCH ERROR: git clone: "), (
            f"it gives the clone's own failure: {refused.stderr!r}"
        )
        assert self.bench.jobs() == [], "no job is started"
