"""`bench exec <place> -- <command>`: a command run holding a place, against a real coordinator.

Exec runs as the installed `bench` command, from a developer's working copy of a layer mock whose
`HEAD` is a commit `origin` does not have. It holds `build` or a board's place for the command's
whole life, in that place's tree at the caller's commit; a process the holder started passes
straight through. These tests read labgrid's own reservations and holders, and the state folder's
`holds/`.
"""

import contextlib
import itertools
import json
import os
import signal
import subprocess

import pytest
from bench_host import BIN, GITHUB_REPO, MACHINE, BenchHost, LayerMock, eventually
from helpers import add_settings, git, head_sha, run_unit_settings

BOARD = "zero"
UNLISTED = "unlisted"
SIGPIPE_BIT = 1 << (signal.SIGPIPE - 1)
SIGXFSZ_BIT = 1 << (signal.SIGXFSZ - 1)


WHERE_AND_WHAT = "pwd -P; git rev-parse HEAD"


def touching(path):
    """A command that creates `path`."""
    return ["touch", str(path)]


def where_and_what():
    """A command that prints its working directory, physically, then the `HEAD` there."""
    return ["sh", "-c", WHERE_AND_WHAT]


def waiting_on(path):
    """A command that creates `<path>.started`, then waits until `path` exists."""
    return ["sh", "-c", f"touch {path}.started; while [ ! -e {path} ]; do sleep 0.1; done"]


def environment_of(printed):
    """The variables of a `/proc/<pid>/environ` dump, as a dict."""
    pairs = [each.partition("=") for each in printed.split("\0") if each]
    return {key: value for key, _, value in pairs}


class Exec:
    """One `bench <argv>` process, started in a session of its own, its output in two files.

    Args:
        folder (pathlib.Path): Where its `stdout` and `stderr` files go.
        argv (list[str]): The arguments after `bench`.
        cwd (pathlib.Path): The directory it is started in.
        stdin (pathlib.Path | None): A file read as its standard input; None reads nothing.
        env (dict[str, str] | None): Its environment; None inherits this process's.
    """

    def __init__(self, folder, argv, cwd, stdin=None, env=None):
        folder.mkdir(parents=True)
        self.stdout_file, self.stderr_file = folder / "stdout", folder / "stderr"
        with contextlib.ExitStack() as files:
            out = files.enter_context(self.stdout_file.open("w"))
            err = files.enter_context(self.stderr_file.open("w"))
            given = files.enter_context(stdin.open()) if stdin else subprocess.DEVNULL
            self.process = subprocess.Popen(
                [BIN / "bench", *argv],
                cwd=cwd,
                stdin=given,
                stdout=out,
                stderr=err,
                env=env,
                start_new_session=True,
            )
        self.pid = self.process.pid

    def returncode_within(self, seconds=60):
        """Wait up to `seconds` for it to end; its exit status, or None if it is still running."""
        try:
            return self.process.wait(seconds)
        except subprocess.TimeoutExpired:
            return None

    @property
    def returncode(self):
        """Its exit status once it has ended; None while it runs."""
        return self.process.poll()

    def stdout(self):
        """Everything it wrote on stdout so far."""
        return self.stdout_file.read_text()

    def stderr(self):
        """Everything it wrote on stderr so far."""
        return self.stderr_file.read_text()

    def bench_errors(self):
        """Its stderr lines that are the bench's own refusals, `BENCH ERROR: ...`."""
        return [line for line in self.stderr().splitlines() if line.startswith("BENCH ERROR: ")]

    def session_left_running(self):
        """Whether any process of its session is still alive once it has ended and been reaped."""
        try:
            os.killpg(self.pid, 0)
        except ProcessLookupError:
            return False
        return True

    def kill(self):
        """Kill it and everything in its session, if any of them is still alive."""
        with contextlib.suppress(ProcessLookupError):
            os.killpg(self.pid, signal.SIGKILL)
        self.process.wait()


class TestBenchExec:
    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch, wisebenchmanager_mock):
        self.coordinator, self.tmp = coordinator, tmp_path
        self.root, self.elsewhere = bench_clone.root, bench_clone.elsewhere
        self.bench_env = bench_clone.bench_env
        coordinator.create_place("build")
        coordinator.create_place(BOARD, machine=MACHINE)
        self.layer = LayerMock(tmp_path / "layer", wisebenchmanager_mock)
        self.bench = BenchHost(bench_clone.root, tmp_path, monkeypatch, wisebenchmanager_mock)
        self.bench.open_board(BOARD)
        self.bench.serve_origin_as_github(self.layer)
        add_settings(f'[github]\nrepo = "{GITHUB_REPO}"\n')
        self.caller = tmp_path / "work"
        self.layer.clone_to(self.caller)
        self.unpushed = self.commit_in_the_callers_copy("work in progress")
        self.trees = {"build": self.root / "builder", BOARD: self.bench.board(BOARD) / "checkout"}
        self.ran = tmp_path / "ran"
        self.numbers = itertools.count(1)
        with contextlib.ExitStack() as cleanup:
            self.cleanup = cleanup
            cleanup.callback(self.bench.kill_jobs)
            yield

    def commit_in_the_callers_copy(self, subject):
        """Commit a change in the caller's working copy only, never pushed; its sha."""
        git(self.caller, "config", "user.email", "bench@example.invalid")
        git(self.caller, "config", "user.name", "bench")
        (self.caller / "work.txt").write_text(f"{subject}\n")
        git(self.caller, "add", "work.txt")
        git(self.caller, "commit", "-q", "-m", subject)
        return head_sha(self.caller)

    def start(self, *argv, cwd=None, stdin=None, env=None):
        """Start `bench <argv>` from the caller's working copy, or `cwd`; it keeps running."""
        started = Exec(
            self.tmp / f"exec-{next(self.numbers)}", list(argv), cwd or self.caller, stdin, env
        )
        self.cleanup.callback(started.kill)
        return started

    def run(self, *argv, cwd=None, stdin=None, env=None):
        """Run `bench <argv>` from the caller's working copy, or `cwd`, to its end; the `Exec`."""
        finished = self.start(*argv, cwd=cwd, stdin=stdin, env=env)
        finished.returncode_within()
        return finished

    def reservation_for(self, place):
        """Wait for a reservation whose filter names `place`; it, or None."""
        found = self.coordinator.reservations_once(
            lambda found: any(each.filters.get("name") == place for each in found)
        )
        return next((each for each in found if each.filters.get("name") == place), None)

    def assert_nothing_left(self):
        """Assert no place is held, no reservation waits and no hold record is left."""
        assert self.coordinator.reservations() == [], "no reservation is left"
        assert self.coordinator.holder("build") is None, "the builder is released"
        assert self.coordinator.holder(BOARD) is None, f"{BOARD} is released"
        assert self.bench.hold_records() == [], (
            f"no hold record is left: {self.bench.hold_records()}"
        )

    def term_as_forked(self, command):
        """An environment in which exec sends itself SIGTERM as `command` is forked, before its
        `Popen` returns (tests/job_process/sitecustomize.py); and the file the seam touches."""
        fired = self.tmp / "term-as-forked"
        seam = json.dumps({"argv": command, "fired": str(fired)})
        return {**os.environ, "WISEBENCH_TERM_AS_FORKED": seam}, fired

    @contextlib.contextmanager
    def held_by_another_owner(self, place):
        """Hold `place` for the block as another owner would.

        An exec that reserved the place before refusing would wait behind this hold, outlast
        the wait and exit with no refusal, so the hold is what makes "reserves nothing" fail.
        """
        self.coordinator.hold(place)
        try:
            yield
        finally:
            self.coordinator.release(place)

    # Refusals before anything is reserved.

    @pytest.mark.parametrize(
        "refusal",
        [
            "a name that is neither build nor a board",
            "a board with no env.yaml",
            "no command",
            "nothing after --",
            "a caller outside any checkout",
            "an unreadable bench.env for build",
        ],
    )
    def test_a_refused_exec_exits_2_runs_nothing_and_reserves_nothing(self, refusal):
        place, cwd = "build", None
        command = ["--", *touching(self.ran)]
        if refusal == "a name that is neither build nor a board":
            place = "nowhere"
        elif refusal == "a board with no env.yaml":
            place = BOARD
            (self.bench.board(BOARD) / "env.yaml").unlink()
        elif refusal == "no command":
            command = []
        elif refusal == "nothing after --":
            command = ["--"]
        elif refusal == "a caller outside any checkout":
            cwd = self.elsewhere
        elif refusal == "an unreadable bench.env for build":
            self.bench_env.unlink()
        else:
            raise AssertionError(f"no arrangement for the refusal {refusal!r}")

        with self.held_by_another_owner(place) if place != "nowhere" else contextlib.nullcontext():
            refused = self.run("exec", place, *command, cwd=cwd)

        assert refused.returncode == 2, f"exec refuses with exit 2 ({refusal}): {refused.stderr()}"
        assert len(refused.bench_errors()) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    def test_a_command_that_does_not_exist_exits_2_and_releases_the_place(self):
        refused = self.run("exec", "build", "--", str(self.tmp / "no-such-command"))

        assert refused.returncode == 2, f"exec refuses with exit 2: {refused.stderr()!r}"
        assert len(refused.bench_errors()) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        self.assert_nothing_left()

    def test_a_place_labgrid_does_not_have_is_refused_with_exit_2_and_nothing_reserved(self):
        self.bench.open_board(UNLISTED)

        refused = self.run("exec", UNLISTED, "--", *touching(self.ran))

        assert refused.returncode == 2, f"exec refuses a place labgrid lacks: {refused.stderr()!r}"
        errors = refused.bench_errors()
        assert len(errors) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        assert UNLISTED in errors[0], f"the line names the missing labgrid place: {errors[0]!r}"
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    def test_a_disabled_board_still_runs_the_command(self):
        disabled = self.bench.disabled(BOARD)
        disabled.parent.mkdir(parents=True)
        disabled.write_text("a fault\n")

        ran = self.run("exec", BOARD, "--", *touching(self.ran))

        assert ran.returncode == 0, f"exec runs on a DISABLED board: {ran.stderr()!r}"
        assert self.ran.exists(), "the command ran"
        self.assert_nothing_left()

    def test_a_hold_record_left_empty_by_a_killed_holder_does_not_refuse_an_exec(self):
        record = self.bench.root / "holds" / "build"
        record.parent.mkdir(parents=True, exist_ok=True)
        record.write_text("")

        ran = self.run("exec", "build", "--", *touching(self.ran))

        assert ran.returncode == 0, f"exec runs past a leftover record: {ran.stderr()!r}"
        assert self.ran.exists(), "the command ran"
        self.assert_nothing_left()

    # Waiting in the place's line.

    def test_exec_waits_at_priority_0_saying_so_and_runs_once_the_place_is_free(self):
        self.coordinator.hold(BOARD)
        inside_a_ci_job = {**os.environ, "BENCH_PRIORITY": "-2"}
        waiting = self.start("exec", BOARD, "--", *touching(self.ran), env=inside_a_ci_job)
        reservation = self.reservation_for(BOARD)
        for attempt in eventually():
            with attempt:
                assert waiting.stderr(), "exec says it is waiting"
        notice = waiting.stderr()
        ran_while_held = self.ran.exists()

        self.coordinator.release(BOARD)
        returncode = waiting.returncode_within()

        assert reservation is not None, f"exec reserves {BOARD}"
        assert reservation.prio == 0, (
            f"exec ignores the inherited BENCH_PRIORITY, reserving at 0: {reservation.prio}"
        )
        assert BOARD in notice, f"the notice names the place: {notice!r}"
        assert not ran_while_held, "the command waits for the place"
        assert returncode == 0, f"exec ends with the command's status: {waiting.stderr()!r}"
        assert self.ran.exists(), "the command runs once the place is free"
        self.assert_nothing_left()

    def test_a_reservation_cancelled_while_waiting_exits_2_and_runs_nothing(self):
        self.coordinator.hold(BOARD)
        waiting = self.start("exec", BOARD, "--", *touching(self.ran))
        reservation = self.reservation_for(BOARD)
        assert reservation is not None, f"exec waits for {BOARD}"

        self.coordinator.cancel(reservation.token)
        returncode = waiting.returncode_within()
        self.coordinator.release(BOARD)

        assert returncode == 2, f"a cancelled exec exits 2: {waiting.stderr()!r}"
        assert len(waiting.bench_errors()) == 1, f"one BENCH ERROR line: {waiting.stderr()!r}"
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    def test_a_board_whose_env_yaml_goes_while_exec_waits_is_refused_once_held(self):
        self.coordinator.hold(BOARD)
        waiting = self.start("exec", BOARD, "--", *touching(self.ran))
        assert self.reservation_for(BOARD) is not None, f"exec waits for {BOARD}"

        (self.bench.board(BOARD) / "env.yaml").unlink()
        self.coordinator.release(BOARD)
        returncode = waiting.returncode_within()

        assert returncode == 2, f"exec exits 2 on a board closed while it waited: {returncode}"
        assert len(waiting.bench_errors()) == 1, f"one BENCH ERROR line: {waiting.stderr()!r}"
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    # The place's tree, at the caller's commit.

    @pytest.mark.parametrize("place", ["build", BOARD])
    def test_the_command_runs_in_the_places_tree_made_at_the_callers_unpushed_commit(self, place):
        tree = self.trees[place]
        assert not tree.exists(), f"{tree} is missing"

        ran = self.run("exec", place, "--", *where_and_what())

        assert ran.returncode == 0, f"exec runs the command: {ran.stderr()!r}"
        expected = [str(tree.resolve()), self.unpushed]
        assert ran.stdout().splitlines() == expected, (
            f"the command runs in {tree} at the caller's commit: {ran.stdout()!r}"
        )
        assert tree.resolve() in self.bench.worktrees(), (
            f"{tree} is made as a worktree of the clone"
        )
        self.assert_nothing_left()

    def test_exec_from_a_subdirectory_of_the_callers_checkout_runs_at_its_commit(self):
        subdirectory = self.caller / "tools"
        assert subdirectory.is_dir(), f"{subdirectory} is a directory of the caller's checkout"
        command = ["sh", "-c", f"{WHERE_AND_WHAT}; exit 3"]

        ran = self.run("exec", "build", "--", *command, cwd=subdirectory)

        assert ran.returncode == 3, f"exec exits with the command's status: {ran.stderr()!r}"
        expected = [str(self.trees["build"].resolve()), self.unpushed]
        assert ran.stdout().splitlines() == expected, (
            f"the command runs in the builder at the caller's commit: {ran.stdout()!r}"
        )
        self.assert_nothing_left()

    def test_a_dirty_tree_is_refused_with_exit_2_and_the_place_released(self):
        self.bench.add_builder(self.layer)
        (self.trees["build"] / "tracked.txt").write_text("changed by hand\n")

        refused = self.run("exec", "build", "--", *touching(self.ran))

        assert refused.returncode == 2, f"exec refuses a dirty tree: {refused.stderr()!r}"
        errors = refused.bench_errors()
        assert len(errors) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        assert "tree is dirty" in errors[0], f"the line is the checkout's refusal: {errors[0]!r}"
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    def test_a_git_failure_in_the_tree_is_refused_with_gits_own_first_line(self):
        self.trees[BOARD].mkdir(parents=True)

        refused = self.run("exec", BOARD, "--", *touching(self.ran))

        assert refused.returncode == 2, f"exec refuses a tree git cannot use: {refused.stderr()!r}"
        errors = refused.bench_errors()
        assert len(errors) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        assert "fatal:" in errors[0], f"the line carries git's own first line: {errors[0]!r}"
        assert not self.bench.disabled(BOARD).exists(), (
            "a bench fault under exec writes no DISABLED"
        )
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    # The command's input, output and status.

    def test_stdin_reaches_the_command_and_stdout_carries_only_its_output(self):
        fed = self.tmp / "stdin.txt"
        fed.write_text("fed on stdin\n")

        ran = self.run("exec", "build", "--", "cat", stdin=fed)

        assert ran.returncode == 0, f"exec ends with the command's status: {ran.stderr()!r}"
        assert ran.stdout() == "fed on stdin\n", f"stdout is the command's only: {ran.stdout()!r}"
        self.assert_nothing_left()

    def test_a_failing_command_gives_exec_its_status_and_disables_nothing(self):
        ran = self.run("exec", BOARD, "--", "sh", "-c", "exit 7")

        assert ran.returncode == 7, f"exec exits with the command's status: {ran.returncode}"
        assert not self.bench.disabled(BOARD).exists(), "a failing command writes no DISABLED"
        self.assert_nothing_left()

    def test_a_release_that_fails_after_the_command_keeps_the_commands_status(self):
        go = self.tmp / "go"
        command = [
            "sh",
            "-c",
            f"touch {go}.started; while [ ! -e {go} ]; do sleep 0.1; done; exit 5",
        ]
        running = self.start("exec", "build", "--", *command)
        for attempt in eventually():
            with attempt:
                assert go.with_name("go.started").exists(), "the command runs"

        self.coordinator.stop()
        go.touch()
        returncode = running.returncode_within()

        assert returncode == 5, f"exec exits with the command's own status, not 2: {returncode}"
        assert len(running.bench_errors()) == 1, f"one BENCH ERROR line: {running.stderr()!r}"
        assert self.bench.hold_records() == [], (
            f"no hold record is left: {self.bench.hold_records()}"
        )

    # Signals.

    def test_sigterm_while_waiting_exits_2_and_runs_nothing(self):
        self.coordinator.hold(BOARD)
        waiting = self.start("exec", BOARD, "--", *touching(self.ran))
        assert self.reservation_for(BOARD) is not None, f"exec waits for {BOARD}"

        os.kill(waiting.pid, signal.SIGTERM)
        returncode = waiting.returncode_within()
        self.coordinator.release(BOARD)

        assert returncode == 2, f"exec sent SIGTERM while waiting exits 2: {returncode}"
        assert len(waiting.bench_errors()) == 1, f"one BENCH ERROR line: {waiting.stderr()!r}"
        assert not self.ran.exists(), "the command never ran"
        self.assert_nothing_left()

    def test_sigterm_while_the_command_runs_reaches_it_and_the_place_is_held_until_it_ends(self):
        got, go = self.tmp / "got-term", self.tmp / "go"
        trap = f"touch {got}; while [ ! -e {go} ]; do sleep 0.1; done; exit 9"
        command = [
            "sh",
            "-c",
            f"trap '{trap}' TERM; touch {go}.started; while :; do sleep 0.1; done",
        ]
        running = self.start("exec", "build", "--", *command)
        for attempt in eventually():
            with attempt:
                assert go.with_name("go.started").exists(), "the command runs"

        os.kill(running.pid, signal.SIGTERM)
        for attempt in eventually():
            with attempt:
                assert got.exists(), "the command receives the SIGTERM sent to exec"
        held_while_it_ran = self.coordinator.holder("build")
        go.touch()
        returncode = running.returncode_within()

        assert held_while_it_ran is not None, "the place stays held while the command runs on"
        assert returncode == 9, f"exec exits with the command's own status: {returncode}"
        self.assert_nothing_left()

    def test_a_sigterm_as_the_command_starts_reaches_it_and_exec_takes_its_status(self):
        command = ["sleep", "37"]
        env, fired = self.term_as_forked(command)

        ran = self.run("exec", "build", "--", *command, env=env)

        assert fired.exists(), "the SIGTERM reached exec as the command was forked"
        assert ran.returncode == 128 + signal.SIGTERM, (
            f"exec exits with the command's status, dead of the TERM: {ran.returncode}"
        )
        assert not ran.session_left_running(), "the command is not left running after exec ends"
        self.assert_nothing_left()

    def test_a_sigterm_as_a_command_that_cannot_start_is_forked_leaves_the_refusal(self):
        command = [str(self.tmp / "no-such-command")]
        env, fired = self.term_as_forked(command)

        refused = self.run("exec", "build", "--", *command, env=env)

        assert fired.exists(), "the SIGTERM reached exec as the command was forked"
        assert refused.returncode == 2, f"the refusal stands, exit 2: {refused.returncode}"
        assert len(refused.bench_errors()) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        self.assert_nothing_left()

    def test_sigint_to_the_foreground_group_ends_the_command_and_exec_exits_130(self):
        started = self.tmp / "started"
        command = ["sh", "-c", f"touch {started}; exec sleep 60"]
        running = self.start("exec", "build", "--", *command)
        for attempt in eventually():
            with attempt:
                assert started.exists(), "the command runs"

        os.killpg(running.pid, signal.SIGINT)
        returncode = running.returncode_within(30)

        assert returncode == 128 + signal.SIGINT, (
            f"exec exits 128+2 as the command died: {returncode}"
        )
        self.assert_nothing_left()

    # The command's environment.

    def test_exec_build_reaches_the_coordinator_bench_env_names_not_the_callers(self):
        self.bench_env.write_text(f"LG_COORDINATOR={self.coordinator.address}\n")
        caller = {**os.environ, "LG_COORDINATOR": "127.0.0.1:1"}

        ran = self.run("exec", "build", "--", *touching(self.ran), env=caller)

        assert ran.returncode == 0, (
            f"exec build holds through bench.env's coordinator: {ran.stderr()!r}"
        )
        assert self.ran.exists(), "the command ran"
        self.assert_nothing_left()

    @pytest.mark.parametrize("place", ["build", BOARD])
    def test_the_command_gets_the_callers_environment_and_build_also_gets_bench_env(self, place):
        self.bench_env.write_text("SHARED=from-bench-env\nFROM_BENCH_ENV=plain\n")
        # A set LC_ALL keeps Python from coercing the locale at exec's start-up, which would add
        # LC_CTYPE to exec's environment before any of exec's own code runs.
        caller = {**os.environ, "LC_ALL": "C.UTF-8", "SHARED": "from-the-caller"}
        bench_env = {"SHARED": "from-bench-env", "FROM_BENCH_ENV": "plain"}

        ran = self.run("exec", place, "--", "cat", "/proc/self/environ", env=caller)

        assert ran.returncode == 0, f"exec runs the command: {ran.stderr()!r}"
        seen = environment_of(ran.stdout())
        expected = {**caller, **bench_env} if place == "build" else caller
        added = {key: seen[key] for key in seen.keys() - expected.keys()}
        removed = sorted(expected.keys() - seen.keys())
        changed = {
            key: (seen[key], expected[key])
            for key in seen.keys() & expected.keys()
            if seen[key] != expected[key]
        }
        assert added == {}, f"exec adds no variable for {place}: {added}"
        assert removed == [], f"exec removes no variable for {place}: {removed}"
        assert changed == {}, f"(seen, expected) of each variable changed for {place}: {changed}"
        self.assert_nothing_left()

    # Passing straight through.

    def test_a_pass_through_opens_no_labgrid_session(self):
        unreachable = ["env", "LG_COORDINATOR=127.0.0.1:1"]
        inner = [*unreachable, str(BIN / "bench"), "exec", "build", "--", *touching(self.ran)]

        ran = self.run("exec", "build", "--", *inner)

        assert ran.returncode == 0, (
            f"the inner exec passes through with no coordinator: {ran.stderr()!r}"
        )
        assert self.ran.exists(), "the command ran"
        self.assert_nothing_left()

    def test_a_job_hook_calling_exec_for_its_own_place_runs_at_once_in_its_tree(self):
        out, err = self.tmp / "nested.out", self.tmp / "nested.err"
        bench = BIN / "bench"
        nested = f"'{bench}' exec build -- sh -c '{WHERE_AND_WHAT}' >'{out}' 2>'{err}'\n"
        (self.layer.origin / "tools" / "nested.sh").write_text(nested)
        git(self.layer.origin, "add", "tools/nested.sh")
        sha = self.layer.set_hook("build", "sh tools/nested.sh", "a build that calls bench exec")
        add_settings(run_unit_settings())

        started = self.bench.run("test", "--board", BOARD, sha)
        alive = self.bench.jobs_after_waiting()

        assert started.returncode == 0, f"bench test starts the job: {started}"
        assert alive == [], f"the job ends, its nested exec never waiting on the job: {alive}"
        expected = [str(self.trees["build"].resolve()), sha]
        assert out.read_text().splitlines() == expected, (
            f"the nested command runs in the builder at the job's commit: {out.read_text()!r}"
        )
        assert err.read_text() == "", f"a pass-through prints nothing: {err.read_text()!r}"
        self.assert_nothing_left()

    def test_exec_inside_exec_of_the_same_place_runs_at_once_with_default_pipe_signals(self):
        command = ["sh", "-c", f"{WHERE_AND_WHAT}; cat /proc/self/status"]

        ran = self.run("exec", "build", "--", str(BIN / "bench"), "exec", "build", "--", *command)

        assert ran.returncode == 0, f"the inner exec passes through: {ran.stderr()!r}"
        assert ran.stderr() == "", f"neither exec prints anything: {ran.stderr()!r}"
        lines = ran.stdout().splitlines()
        expected = [str(self.trees["build"].resolve()), self.unpushed]
        assert lines[:2] == expected, f"it runs in the held tree at its commit: {lines[:2]}"
        (ignored,) = [line.split()[1] for line in lines if line.startswith("SigIgn:")]
        assert not int(ignored, 16) & SIGPIPE_BIT, f"SIGPIPE is not ignored: SigIgn {ignored}"
        assert not int(ignored, 16) & SIGXFSZ_BIT, f"SIGXFSZ is not ignored: SigIgn {ignored}"
        self.assert_nothing_left()

    def test_an_exec_outside_the_holders_process_tree_waits_even_from_inside_the_held_tree(self):
        go = self.tmp / "go"
        holding = self.start("exec", "build", "--", *waiting_on(go))
        for attempt in eventually():
            with attempt:
                assert go.with_name("go.started").exists(), "the first exec holds build"
        assert self.bench.hold_records() == ["build"], (
            f"build's hold record: {self.bench.hold_records()}"
        )

        second = self.start("exec", "build", "--", *touching(self.ran), cwd=self.trees["build"])
        lined_up = self.coordinator.reservations_once(
            lambda found: sum(each.filters.get("name") == "build" for each in found) == 2
        )
        ran_while_held = self.ran.exists()
        go.touch()
        first_returncode = holding.returncode_within()
        second_returncode = second.returncode_within()

        builds = [each for each in lined_up if each.filters.get("name") == "build"]
        assert len(builds) == 2, f"the second exec reserves build behind the first: {lined_up}"
        assert not ran_while_held, "the second exec's command waits for the place"
        assert first_returncode == 0, f"the first exec ends with its command: {first_returncode}"
        assert second_returncode == 0, f"the second exec runs its command: {second_returncode}"
        assert self.ran.exists(), "the second exec's command runs once the first releases"
        self.assert_nothing_left()

    def test_exec_of_a_board_inside_exec_of_build_reserves_the_board_at_the_callers_commit(self):
        inner = [str(BIN / "bench"), "exec", BOARD, "--", *where_and_what()]

        ran = self.run("exec", "build", "--", *inner)

        assert ran.returncode == 0, f"both execs run: {ran.stderr()!r}"
        expected = [str(self.trees[BOARD].resolve()), self.unpushed]
        assert ran.stdout().splitlines() == expected, (
            f"the inner command runs in {BOARD}'s tree at the caller's commit: {ran.stdout()!r}"
        )
        self.assert_nothing_left()
