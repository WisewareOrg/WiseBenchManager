"""BenchTest: one run of a commit, in the builder's tree and then the board's, in one log."""

import os
import shutil
import subprocess
import sys
from contextlib import contextmanager
from datetime import UTC, datetime
from pathlib import Path

from wisebench import git_adapter
from wisebench.config import Config, settings_path
from wisebench.errors import BenchFailure, CandidateFailure
from wisebench.plugin import (
    BENCH_CANDIDATE_OPTION,
    BENCH_HOLDS_BUILD,
    BENCH_IMAGE_DIR,
    BENCH_MACHINE,
    BENCH_PRIORITY,
    BENCH_RECORD_DIR,
    BENCH_SET,
    BENCH_SHA,
    BENCH_SKIP_BUILD,
    BENCH_TREE,
    TIMESTAMP,
    write_mark,
)


class BenchTest:
    """One run of a commit: the builder's stages, then the board's, in one run folder and log.

    `begin` opens the log; `build_stages` and `board_stages` each run in their own tree, and the
    last one called writes the final `run <outcome>` line.
    """

    def __init__(
        self,
        checkout,
        ref,
        set_name,
        *,
        result_dir,
        sha,
        builder=None,
        skip_build=False,
        kind,
        name,
        pr=None,
        machine,
        priority,
        source=None,
    ):
        """Bind one run to the board's checkout, the builder's, a commit and its options.

        Args:
            checkout (pathlib.Path): The board's clone of the layer, where the target suite runs.
            ref (str): The name the record shows.
            set_name (str | None): The replay set name from `--set`, or None.
            result_dir (pathlib.Path): The records directory the run's folder goes in.
            sha (str): The commit to test; each tree fetches it and checks it out.
            builder (pathlib.Path | None): The builder's clone, where `build_stages` runs.
            skip_build (bool): Skip `build`, `bundle` and the host suite; the target suite runs
                with `bench_candidate` `None`, against the board as it is.
            kind (str): `"test"` or `"run"`, for the run-started line only.
            name (str): The run's labgrid name, written on the run-started line.
            pr (int | None): The PR a queue entry names, appended to the run-started line as
                `pr=<n>` when given.
            machine (str): The board's `machine` tag, passed to every hook and suite as
                `BENCH_MACHINE`.
            priority (int): The labgrid priority the run waits at, passed as `BENCH_PRIORITY`.
            source (str | None): A directory to fetch `sha` from, as typed; None fetches from each
                tree's own `origin`.
        """
        self.checkout = checkout
        self.builder = builder
        self.result_dir = Path(result_dir)
        self.ref = ref
        self.set_name = set_name or ""
        self.skip_build = skip_build
        self.kind = kind
        self.name = name
        self.pr = pr
        self.sha = sha
        self.machine = machine
        self.priority = priority
        self.source = source
        self.run_dir = self.log = None

    def begin(self):
        """Open the run folder and `bench.log`, and write the `run started` line with this pid."""
        self.run_dir, self.log = self._open_log(self.result_dir)
        pr = f" pr={self.pr}" if self.pr is not None else ""
        started = f"run started kind={self.kind} ref={self.ref}{pr} pid={os.getpid()}"
        self._mark(self.log, f"{started} name={self.name}")

    def discard(self):
        """Close the log and remove the run folder, for a run cancelled while it waited.

        The run folder goes whatever stages had run; a built image stays in `images/`.
        """
        self.log.close()
        shutil.rmtree(self.run_dir)

    def build_stages(self, image_dir, post=None):
        """In the builder's tree: checkout, precondition, build, bundle and the host suite.

        The hooks and the host suite get `BENCH_IMAGE_DIR` set to `image_dir`, which this creates;
        it is renamed without its `.partial` suffix once the host suite passes. They also get
        `BENCH_HOLDS_BUILD=1`. Writes the final `run` line only when it raises.

        Args:
            image_dir (pathlib.Path): `images/<commit>/<machine>.partial`.
            post (Callable[[CandidateFailure | None, pathlib.Path], None] | None): Called in a
                `posted` stage with the failure when a `CandidateFailure` ends the run, and the
                run's folder.

        Raises:
            BenchFailure: A precondition hook faulted, or pytest itself faulted.
            CandidateFailure: A `build`/`bundle` hook, or a test's own call, failed.
            Exception: Any other step raised, propagated unwrapped.
        """
        image_dir.mkdir(parents=True, exist_ok=True)
        outcome = "error"
        try:
            try:
                env, config = self._stages_env(self.builder, image_dir)
                env[BENCH_HOLDS_BUILD] = "1"
                self._precondition(config, env)
                with self._stage("build"):
                    self._run_hook(
                        self.builder, config.hooks["build"], env, CandidateFailure, "build"
                    )
                with self._stage("bundle"):
                    self._run_hook(
                        self.builder, config.hooks["bundle"], env, CandidateFailure, "bundle"
                    )
                with self._stage("host_suite"):
                    self._run_suite(self.builder, "host_suite", config.host_suite, env, [])
            except CandidateFailure as failure:
                if post is not None:
                    self._post(post, failure)
                outcome = "failed"
                raise
            image_dir.rename(image_dir.with_name(image_dir.name.removesuffix(".partial")))
            outcome = None
        finally:
            if outcome:
                self._finish(outcome)

    def board_stages(self, lg_env, image_dir, pytest_args, post=None):
        """In the board's checkout: checkout, precondition and the target suite.

        Writes the final `run` line.

        Args:
            lg_env (str): Path to the board's labgrid env file (`LG_ENV`).
            image_dir (pathlib.Path): `images/<commit>/<machine>`, passed as `BENCH_IMAGE_DIR`.
            pytest_args (list[str]): Arguments after `--`, passed to the target suite only.
            post (Callable[[CandidateFailure | None, pathlib.Path], None] | None): Called in a
                `posted` stage when the run passes (with `None`) or a `CandidateFailure` ends it
                (with that failure), and with the run's folder, before the `run passed|failed`
                line; the failure is then re-raised. A `post` that raises ends the run as
                `run error`.

        Raises:
            BenchFailure: A precondition hook faulted, or pytest itself faulted.
            CandidateFailure: A test's own call failed.
            Exception: Any other step raised, or `post` raised, propagated unwrapped.
        """
        outcome = "error"
        try:
            try:
                env, config = self._stages_env(self.checkout, image_dir, "board_")
                self._precondition(config, env, "board_")
                candidate_args = [] if self.skip_build else [BENCH_CANDIDATE_OPTION, self.sha]
                target_args = ["--lg-env", lg_env, *candidate_args, *pytest_args]
                with self._stage("target_suite"):
                    self._run_suite(
                        self.checkout, "target_suite", config.target_suite, env, target_args
                    )
            except CandidateFailure as failure:
                if post is not None:
                    self._post(post, failure)
                outcome = "failed"
                raise
            if post is not None:
                self._post(post, None)
            outcome = "passed"
        finally:
            self._finish(outcome)

    def skip_build_stages(self, reason):
        """Write the builder's five stages as skipped, for a run that does not build.

        Args:
            reason (str): Why: `--skip-build` or `image exists`.
        """
        for name in ("checkout", "precondition", "build", "bundle", "host_suite"):
            self._mark(self.log, f"stage {name} skipped reason={reason}")

    def _stages_env(self, tree, image_dir, prefix=""):
        """Check out the commit in `tree`, load its config and make the stages' environment.

        Args:
            tree (pathlib.Path): The tree to check out in.
            image_dir (pathlib.Path): Passed as `BENCH_IMAGE_DIR`.
            prefix (str): `board_` for the board's tree, named in its stage markers.

        Returns:
            tuple[dict[str, str], wisebench.config.Config]: The environment and the configuration.
        """
        with self._stage(f"{prefix}checkout") as info:
            self._checkout_commit(tree)
            config = Config.load(tree / "bench.toml", settings_path())
            info["sha"] = self.sha
        env = {
            **os.environ,
            BENCH_SHA: self.sha,
            BENCH_TREE: str(tree),
            BENCH_SET: self.set_name,
            BENCH_MACHINE: self.machine,
            BENCH_PRIORITY: str(self.priority),
            BENCH_IMAGE_DIR: str(image_dir),
        }
        if self.skip_build:
            env[BENCH_SKIP_BUILD] = "true"
        return env, config

    def _precondition(self, config, env, prefix=""):
        """Run the precondition hook in the tree `env` names, as stage `<prefix>precondition`."""
        with self._stage(f"{prefix}precondition"):
            self._run_hook(
                Path(env[BENCH_TREE]),
                config.hooks["precondition"],
                env,
                BenchFailure,
                "precondition",
            )

    def _finish(self, outcome):
        """Write the final `run <outcome>` line and close the log."""
        self._mark(self.log, f"run {outcome}")
        self.log.close()

    def _post(self, post, failure):
        """Call `post(failure, run_dir)` inside the `posted` stage."""
        with self._stage("posted"):
            post(failure, self.run_dir)

    def _open_log(self, result_dir):
        """Create `result_dir/<stamp>/bench.log`, retrying with `-2`, `-3` on a collision.

        Returns:
            tuple[pathlib.Path, BinaryIO]: The run's folder and its log, opened append-binary.
        """
        stamp = datetime.now(UTC).strftime(TIMESTAMP)
        suffix = 1
        while True:
            run_dir = Path(result_dir) / (stamp if suffix == 1 else f"{stamp}-{suffix}")
            try:
                run_dir.mkdir(parents=True)
                break
            except FileExistsError:
                suffix += 1
        return run_dir, open(run_dir / "bench.log", "ab+")

    def _mark(self, log, text):
        """Append one `bench: <iso> <text>` line to the log.

        A leading newline goes first if the log doesn't already end in one.
        """
        write_mark(log.fileno(), text)

    @contextmanager
    def _stage(self, name):
        """Bracket one stage with `started`/`passed`/`failed`/`error` lines.

        Yields a dict the body may set `sha` on, appended to the `passed` line.

        Raises:
            BaseException: Whatever the body raised, after logging it as the stage's
                failed/error line.
        """
        info = {}
        self._mark(self.log, f"stage {name} started")
        try:
            yield info
        except BaseException as exc:
            outcome = "failed" if isinstance(exc, CandidateFailure) else "error"
            reason = str(exc).splitlines()[0] if str(exc) else type(exc).__name__
            self._mark(self.log, f"stage {name} {outcome} reason={reason}")
            raise
        else:
            sha = f" sha={info['sha']}" if "sha" in info else ""
            self._mark(self.log, f"stage {name} passed{sha}")

    def _checkout_commit(self, tree):
        """Fetch the commit into `tree`, refuse a dirty tree, check the commit out.

        Git's own output lands in the log.

        Raises:
            RuntimeError: The tree has modified or staged tracked files.
            BenchFailure: The fetch failed.
            subprocess.CalledProcessError: The checkout failed.
        """
        git_adapter.fetch(tree, self.sha, self.source, self.log)
        status = subprocess.run(
            ["git", "status", "--porcelain"],
            cwd=tree,
            stdout=subprocess.PIPE,
            stderr=self.log,
            text=True,
            check=True,
        ).stdout
        dirty = [line for line in status.splitlines() if not line.startswith("??")]
        if dirty:
            raise RuntimeError(f"tree is dirty: {dirty}")
        subprocess.run(
            ["git", "checkout", self.sha],
            cwd=tree,
            stdout=self.log,
            stderr=subprocess.STDOUT,
            check=True,
        )

    def _run_hook(self, tree, command, env, failure_cls, name):
        """Run one configured hook in `tree`, its output appended to the log.

        Args:
            tree (pathlib.Path): Where the hook runs.
            command (str): The hook's shell command line.
            env (dict[str, str]): The subprocess environment.
            failure_cls (type[Exception]): `BenchFailure` for `precondition`, `CandidateFailure`
                for `build`/`bundle`.
            name (str): The hook's name, for the raised failure's message.

        Raises:
            failure_cls: The hook exited nonzero.
        """
        try:
            subprocess.run(
                command,
                shell=True,
                cwd=tree,
                env=env,
                stdout=self.log,
                stderr=subprocess.STDOUT,
                check=True,
            )
        except subprocess.CalledProcessError as exc:
            raise failure_cls(f"{name} exited {exc.returncode}") from exc

    def _run_suite(self, tree, stage, suite, env, extra_args):
        """Run pytest on one suite directory of `tree`, its output appended to the log.

        The suite's records go in `<run folder>/<stage>/` (`BENCH_RECORD_DIR`).
        The suite runs unbuffered and with `--capture=tee-sys`, so its output reaches the log live.

        Args:
            tree (pathlib.Path): The clone the suite is in, and runs in.
            stage (str): The stage's name, which names the suite's record folder.
            suite (str): The suite's path, relative to `tree`.
            env (dict[str, str]): The subprocess environment.
            extra_args (list[str]): Extra pytest arguments, after the fixed ones.

        Raises:
            CandidateFailure: pytest exited 1 -- a test's own call failed.
            BenchFailure: pytest exited anything else nonzero -- interrupted, internal error,
                usage error, no tests collected, or a fixture erroring during setup or teardown
                (`plugin.py` substitutes its own exit status whenever the session reports an
                error).
        """
        command = [
            sys.executable,
            "-m",
            "pytest",
            suite,
            "--rootdir",
            str(tree),
            "-o",
            "addopts=",
            "--capture=tee-sys",
            *extra_args,
        ]
        suite_env = {
            **env,
            "PYTHONUNBUFFERED": "1",
            BENCH_RECORD_DIR: str((self.run_dir / stage).resolve()),
        }
        result = subprocess.run(
            command, cwd=tree, env=suite_env, stdout=self.log, stderr=subprocess.STDOUT
        )
        if result.returncode == 1:
            raise CandidateFailure(f"{suite} failed")
        if result.returncode != 0:
            raise BenchFailure(f"{suite} pytest exited {result.returncode}")
