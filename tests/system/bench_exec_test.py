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
from pathlib import Path

import pytest

from tests.bench_host import BIN, HostCase, Reservation
from tests.helpers import (
    MACHINE,
    add_settings,
    commit_work,
    git,
    run_unit_settings,
    serve_as_github,
    touching,
    until,
)

BOARD = "zero"
BENCH_ENV = {"SHARED": "from-bench-env", "FROM_BENCH_ENV": "plain"}
SIGPIPE_BIT = 1 << (signal.SIGPIPE - 1)
SIGXFSZ_BIT = 1 << (signal.SIGXFSZ - 1)


WHERE_AND_WHAT = "pwd -P; git rev-parse HEAD"


def where_and_what() -> list[str]:
    """A command that prints its working directory, physically, then the `HEAD` there.

    Returns:
        The argv.
    """
    return ["sh", "-c", WHERE_AND_WHAT]


def environment_of(printed: str) -> dict[str, str]:
    """The variables of a `/proc/<pid>/environ` dump, as a dict.

    Args:
        printed: The dump's text.

    Returns:
        The variables by name.
    """
    pairs = [each.partition("=") for each in printed.split("\0") if each]
    return {key: value for key, _, value in pairs}


class Exec:
    """One `bench <argv>` process, started in a session of its own, its output in two files."""

    def __init__(
        self, folder: Path, argv: list[str], cwd: Path, stdin: Path | None = None, env: dict[str, str] | None = None
    ) -> None:
        """Start the process.

        Args:
            folder: Where its `stdout` and `stderr` files go.
            argv: The arguments after `bench`.
            cwd: The directory it is started in.
            stdin: A file read as its standard input; None reads nothing.
            env: Its environment; None inherits this process's.
        """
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

    def returncode_within(self, seconds: float = 60) -> int | None:
        """Wait up to `seconds` for it to end; its exit status, or None if it is still running.

        Args:
            seconds: The longest wait.

        Returns:
            The exit status, or None while it runs.
        """
        try:
            return self.process.wait(seconds)
        except subprocess.TimeoutExpired:
            return None

    @property
    def returncode(self) -> int | None:
        """Its exit status once it has ended; None while it runs."""
        return self.process.poll()

    def stdout(self) -> str:
        """Everything it wrote on stdout so far.

        Returns:
            The text.
        """
        return self.stdout_file.read_text()

    def stderr(self) -> str:
        """Everything it wrote on stderr so far.

        Returns:
            The text.
        """
        return self.stderr_file.read_text()

    def bench_errors(self) -> list[str]:
        """Its stderr lines that are the bench's own refusals, `BENCH ERROR: ...`.

        Returns:
            The lines.
        """
        return [line for line in self.stderr().splitlines() if line.startswith("BENCH ERROR: ")]

    def session_left_running(self) -> bool:
        """Whether any process of its session is still alive once it has ended and been reaped.

        Returns:
            Whether one is alive.
        """
        try:
            os.killpg(self.pid, 0)
        except ProcessLookupError:
            return False
        return True

    def kill(self) -> None:
        """Kill it and everything in its session, if any of them is still alive."""
        with contextlib.suppress(ProcessLookupError):
            os.killpg(self.pid, signal.SIGKILL)
        self.process.wait()


class TestBenchExec(HostCase):
    """README "Commands", `bench exec`."""

    @pytest.fixture(autouse=True)
    def _bench(self, _host: None) -> None:
        """Make the board's place, the caller's working copy with an unpushed commit, and the trees exec holds.

        Args:
            _host: Orders this fixture after the host is made.
        """
        self.coordinator.create_place(BOARD, machine=MACHINE)
        self.bench.open_board(BOARD)
        serve_as_github(self.layer.origin)
        self.caller = self.tmp / "work"
        self.layer.clone_to(self.caller)
        self.unpushed = commit_work(self.caller)
        self.trees = {"build": self.root / "builder", BOARD: self.bench.board(BOARD) / "checkout"}
        self.ran = self.tmp / "ran"
        self.numbers = itertools.count(1)

    def start(
        self, *argv: str, cwd: Path | None = None, stdin: Path | None = None, env: dict[str, str] | None = None
    ) -> Exec:
        """Start `bench <argv>` from the caller's working copy, or `cwd`; it keeps running.

        Args:
            *argv: The arguments after `bench`.
            cwd: The directory to start in; None takes the caller's working copy.
            stdin: A file read as its standard input; None reads nothing.
            env: Its environment; None inherits this process's.

        Returns:
            The running process.
        """
        started = Exec(self.tmp / f"exec-{next(self.numbers)}", list(argv), cwd or self.caller, stdin, env)
        self.cleanup.callback(started.kill)
        return started

    def run(
        self, *argv: str, cwd: Path | None = None, stdin: Path | None = None, env: dict[str, str] | None = None
    ) -> Exec:
        """Run `bench <argv>` from the caller's working copy, or `cwd`, to its end; the `Exec`.

        Args:
            *argv: The arguments after `bench`.
            cwd: The directory to start in; None takes the caller's working copy.
            stdin: A file read as its standard input; None reads nothing.
            env: Its environment; None inherits this process's.

        Returns:
            The process, ended or timed out.
        """
        finished = self.start(*argv, cwd=cwd, stdin=stdin, env=env)
        finished.returncode_within()
        return finished

    def reservation_for(self, place: str) -> Reservation | None:
        """Wait for a reservation whose filter names `place`; it, or None.

        Args:
            place: The place named.

        Returns:
            The reservation, or None.
        """
        found = self.coordinator.reservations_once(
            lambda found: any(each.filters.get("name") == place for each in found)
        )
        return next((each for each in found if each.filters.get("name") == place), None)

    def term_as_forked(self, command: list[str]) -> tuple[dict[str, str], Path]:
        """An environment in which exec sends itself SIGTERM as `command` is forked.

        The signal comes before `Popen` returns (tests/job_process/sitecustomize.py).

        Args:
            command: The command whose fork triggers the signal.

        Returns:
            The environment and the file the seam touches.
        """
        fired = self.tmp / "term-as-forked"
        seam = json.dumps({"argv": command, "fired": str(fired)})
        return {**os.environ, "WISEBENCH_TERM_AS_FORKED": seam}, fired

    def test_a_command_that_does_not_exist_exits_2_and_releases_the_place(self) -> None:
        """(ii) a command that cannot be started: exec's exit and release."""
        refused = self.run("exec", "build", "--", str(self.tmp / "no-such-command"))

        assert refused.returncode == 2, f"exec refuses with exit 2: {refused.stderr()!r}"
        assert len(refused.bench_errors()) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        self.assert_nothing_left(BOARD)

    def test_exec_waits_at_priority_0_saying_so_and_runs_once_the_place_is_free(self) -> None:
        """(iii) exec and another owner meet on the place's line."""
        self.coordinator.hold(BOARD)
        inside_a_ci_job = {**os.environ, "BENCH_PRIORITY": "-2"}
        waiting = self.start("exec", BOARD, "--", *touching(self.ran), env=inside_a_ci_job)
        reservation = self.reservation_for(BOARD)
        notice = until(waiting.stderr, bool, 30)
        assert notice, f"exec says it is waiting: {notice!r}"
        ran_while_held = self.ran.exists()

        self.coordinator.release(BOARD)
        returncode = waiting.returncode_within()

        assert reservation is not None, f"exec reserves {BOARD}"
        assert reservation.prio == 0, f"exec ignores the inherited BENCH_PRIORITY, reserving at 0: {reservation.prio}"
        assert BOARD in notice, f"the notice names the place: {notice!r}"
        assert not ran_while_held, f"the command waits for the place: ran={ran_while_held}"
        assert returncode == 0, f"exec ends with the command's status: {waiting.stderr()!r}"
        ran_once_free = self.ran.exists()
        assert ran_once_free, f"the command runs once the place is free: ran={ran_once_free}"
        self.assert_nothing_left(BOARD)

    def test_the_command_runs_in_the_places_tree_made_at_the_callers_unpushed_commit(self) -> None:
        """(i) `bench exec build`: the tree made, at a commit only the caller has."""
        tree = self.trees["build"]
        assert not tree.exists(), f"{tree} is missing"

        ran = self.run("exec", "build", "--", *where_and_what())

        assert ran.returncode == 0, f"exec runs the command: {ran.stderr()!r}"
        expected = [str(tree.resolve()), self.unpushed]
        printed = ran.stdout().splitlines()
        assert printed == expected, f"the command runs in {tree} at the caller's commit: {printed}"
        assert tree.resolve() in self.bench.worktrees(), f"{tree} is made as a worktree of the clone"
        self.assert_nothing_left(BOARD)

    def test_stdin_reaches_the_command_and_stdout_carries_only_its_output(self) -> None:
        """(ii) the command's stdin and stdout through the `bench` process."""
        fed = self.tmp / "stdin.txt"
        fed.write_text("fed on stdin\n")

        ran = self.run("exec", "build", "--", "cat", stdin=fed)

        assert ran.returncode == 0, f"exec ends with the command's status: {ran.stderr()!r}"
        out = ran.stdout()
        assert out == "fed on stdin\n", f"stdout is the command's only: {out!r}"
        self.assert_nothing_left(BOARD)

    def test_sigterm_while_waiting_exits_2_and_runs_nothing(self) -> None:
        """(ii) a signal to exec while it waits."""
        self.coordinator.hold(BOARD)
        waiting = self.start("exec", BOARD, "--", *touching(self.ran))
        assert self.reservation_for(BOARD) is not None, f"exec waits for {BOARD}"

        os.kill(waiting.pid, signal.SIGTERM)
        returncode = waiting.returncode_within()
        self.coordinator.release(BOARD)

        assert returncode == 2, f"exec sent SIGTERM while waiting exits 2: {returncode}"
        assert len(waiting.bench_errors()) == 1, f"one BENCH ERROR line: {waiting.stderr()!r}"
        ran_at_all = self.ran.exists()
        assert not ran_at_all, f"the command never ran: ran={ran_at_all}"
        self.assert_nothing_left(BOARD)

    def test_sigterm_while_the_command_runs_reaches_it_and_the_place_is_held_until_it_ends(self) -> None:
        """(ii) a signal to exec while its command runs."""
        got, go = self.tmp / "got-term", self.tmp / "go"
        trap = f"touch {got}; for _ in $(seq 300); do [ -e {go} ] && exit 9; sleep 0.1; done; exit 7"
        command = [
            "sh",
            "-c",
            f"trap '{trap}' TERM; touch {go}.started; for _ in $(seq 600); do sleep 0.1; done",
        ]
        running = self.start("exec", "build", "--", *command)
        started = go.with_name("go.started")
        running_now = until(started.exists, bool, 30)
        assert running_now, f"the command runs: no {started}"

        os.kill(running.pid, signal.SIGTERM)
        received = until(got.exists, bool, 30)
        assert received, f"the command receives the SIGTERM sent to exec: no {got}"
        held_while_it_ran = self.coordinator.holder("build")
        go.touch()
        returncode = running.returncode_within()

        assert held_while_it_ran is not None, (
            f"the place stays held while the command runs on, not held by {held_while_it_ran}"
        )
        assert returncode == 9, f"exec exits with the command's own status: {returncode}"
        self.assert_nothing_left(BOARD)

    def test_a_sigterm_as_the_command_starts_reaches_it_and_exec_takes_its_status(self) -> None:
        """(ii) a signal to exec as its command is forked."""
        command = ["sleep", "37"]
        env, fired = self.term_as_forked(command)

        ran = self.run("exec", "build", "--", *command, env=env)

        assert fired.exists(), f"the SIGTERM reached exec as the command was forked: no {fired}"
        assert ran.returncode == 128 + signal.SIGTERM, (
            f"exec exits with the command's status, dead of the TERM: {ran.returncode}"
        )
        left_running = ran.session_left_running()
        assert not left_running, f"the command is not left running after exec ends: {left_running}"
        self.assert_nothing_left(BOARD)

    def test_a_sigterm_as_a_command_that_cannot_start_is_forked_leaves_the_refusal(self) -> None:
        """(ii) a signal to exec as a command that cannot start is forked."""
        command = [str(self.tmp / "no-such-command")]
        env, fired = self.term_as_forked(command)

        refused = self.run("exec", "build", "--", *command, env=env)

        assert fired.exists(), f"the SIGTERM reached exec as the command was forked: no {fired}"
        assert refused.returncode == 2, f"the refusal stands, exit 2: {refused.returncode}"
        assert len(refused.bench_errors()) == 1, f"one BENCH ERROR line: {refused.stderr()!r}"
        self.assert_nothing_left(BOARD)

    def test_sigint_to_the_foreground_group_ends_the_command_and_exec_exits_130(self) -> None:
        """(ii) a terminal's Ctrl-C to exec's process group."""
        started = self.tmp / "started"
        command = ["sh", "-c", f"touch {started}; exec sleep 60"]
        running = self.start("exec", "build", "--", *command)
        running_now = until(started.exists, bool, 30)
        assert running_now, f"the command runs: no {started}"

        os.killpg(running.pid, signal.SIGINT)
        returncode = running.returncode_within(30)

        assert returncode == 128 + signal.SIGINT, f"exec exits 128+2 as the command died: {returncode}"
        self.assert_nothing_left(BOARD)

    def test_exec_build_reaches_the_coordinator_bench_env_names_not_the_callers(self) -> None:
        """(ii) `bench.env` read before the process's first labgrid call."""
        self.bench_env.write_text(f"LG_COORDINATOR={self.coordinator.address}\n")
        caller = {**os.environ, "LG_COORDINATOR": "127.0.0.1:1"}

        ran = self.run("exec", "build", "--", *touching(self.ran), env=caller)

        assert ran.returncode == 0, f"exec build holds through bench.env's coordinator: {ran.stderr()!r}"
        ran_at_all = self.ran.exists()
        assert ran_at_all, f"the command ran: ran={ran_at_all}"
        self.assert_nothing_left(BOARD)

    @pytest.mark.parametrize(("place", "added"), [("build", BENCH_ENV), (BOARD, {})], ids=["build", "a board"])
    def test_the_command_gets_the_callers_environment_and_build_also_gets_bench_env(
        self, place: str, added: dict[str, str]
    ) -> None:
        """(ii) the command's environment, as a child process sees it.

        Args:
            place: The place exec holds.
            added: The variables `bench.env` adds for that place.
        """
        self.bench_env.write_text("".join(f"{key}={value}\n" for key, value in BENCH_ENV.items()))
        # A set LC_ALL keeps Python from coercing the locale at exec's start-up, which would add
        # LC_CTYPE to exec's environment before any of exec's own code runs.
        caller = {**os.environ, "LC_ALL": "C.UTF-8", "SHARED": "from-the-caller"}

        ran = self.run("exec", place, "--", "cat", "/proc/self/environ", env=caller)

        assert ran.returncode == 0, f"exec runs the command: {ran.stderr()!r}"
        seen = environment_of(ran.stdout())
        expected = {**caller, **added}
        extra = {key: seen[key] for key in seen.keys() - expected.keys()}
        removed = sorted(expected.keys() - seen.keys())
        changed = {
            key: (seen[key], expected[key]) for key in seen.keys() & expected.keys() if seen[key] != expected[key]
        }
        assert extra == {}, f"exec adds no other variable for {place}: {extra}"
        assert removed == [], f"exec removes no variable for {place}: {removed}"
        assert changed == {}, f"(seen, expected) of each variable changed for {place}: {changed}"
        self.assert_nothing_left(BOARD)

    def test_a_job_hook_calling_exec_for_its_own_place_runs_at_once_in_its_tree(self) -> None:
        """(iii) a job and an exec meet on the builder's hold record."""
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
        printed, said = out.read_text().splitlines(), err.read_text()
        assert printed == expected, f"the nested command runs in the builder at its commit: {printed}"
        assert said == "", f"a pass-through prints nothing: {said!r}"
        self.assert_nothing_left(BOARD)

    def test_exec_inside_exec_of_the_same_place_runs_at_once_with_default_pipe_signals(self) -> None:
        """(ii) a pass-through: the process replaced, its signal dispositions reset.

        No labgrid session is opened: the inner exec has no coordinator it could reach.
        """
        command = ["sh", "-c", f"{WHERE_AND_WHAT}; cat /proc/self/status"]
        inner = ["env", "LG_COORDINATOR=127.0.0.1:1", str(BIN / "bench"), "exec", "build", "--"]

        ran = self.run("exec", "build", "--", *inner, *command)

        assert ran.returncode == 0, f"the inner exec passes through: {ran.stderr()!r}"
        said = ran.stderr()
        assert said == "", f"neither exec prints anything: {said!r}"
        lines = ran.stdout().splitlines()
        expected = [str(self.trees["build"].resolve()), self.unpushed]
        assert lines[:2] == expected, f"it runs in the held tree at its commit: {lines[:2]}"
        ignores = [line.split()[1] for line in lines if line.startswith("SigIgn:")]
        assert len(ignores) == 1, f"the status has one SigIgn line: {ignores}"
        (ignored,) = ignores
        assert not int(ignored, 16) & SIGPIPE_BIT, f"SIGPIPE is not ignored: SigIgn {ignored}"
        assert not int(ignored, 16) & SIGXFSZ_BIT, f"SIGXFSZ is not ignored: SigIgn {ignored}"
        self.assert_nothing_left(BOARD)
