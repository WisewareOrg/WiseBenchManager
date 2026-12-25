"""`bench_run`: job names, `bench test` starting a job, the CI tick, one job's steps, `bench exec`.

labgrid answers from `labgrid_mock`, GitHub from `helpers.GitHub`, and git is real, on
repositories of the test's own. No job is started: `bench_run.launch` is a recorder.
"""

import contextlib
import inspect
import os
import re
import runpy
import signal
import subprocess
import sys
import threading
import time
from collections.abc import Callable, Iterator
from concurrent.futures import Future, ThreadPoolExecutor
from pathlib import Path
from types import SimpleNamespace
from typing import Any, NamedTuple
from unittest import mock

import pytest

from tests.helpers import (
    A_SHA,
    GITHUB_REPO,
    MACHINE,
    OTHER_MACHINE,
    GitHub,
    clone_into_state,
    commit_work,
    git,
    github_app,
    has_commit,
    head_sha,
    repo_with_one_commit,
    serve_as_github,
    settings_file,
    source_repo,
    touching,
    worktrees,
)
from tests.labgrid_mock import install
from wisebench.lab import bench_run, candidate, labgrid_adapter, state
from wisebench.lab.candidate import BenchFailureError, CandidateFailureError
from wisebench.lab.labgrid_adapter import LabgridError, ReservationCancelledError

LAUNCH = bench_run.launch


class Start(NamedTuple):
    """What `bench test` is given, and its refusal as a pattern.

    Attributes:
        ref: The ref `bench test` is given.
        says: The refusal, as a pattern.
        source: The directory `-C` names, if any.
    """

    ref: str
    says: str
    source: str | None = None


SLEEP_FIVE_SECONDS = "import pathlib, sys, time; pathlib.Path(sys.argv[1]).write_text('up'); time.sleep(5)"
SIGNALS = (signal.SIGTERM, signal.SIGHUP, signal.SIGINT, signal.SIGQUIT, signal.SIGALRM)


class BenchRunCase:
    """The test's own state folder and HOME, labgrid's mock, and `launch` recorded.

    The signal handlers a job or an exec sets are put back when the test ends.
    """

    @pytest.fixture(autouse=True)
    def _bench_run(
        self, bench_clone: SimpleNamespace, monkeypatch: pytest.MonkeyPatch, tmp_path: Path
    ) -> Iterator[None]:
        """Install labgrid's mock, record `launch`, and restore the signal handlers at the end.

        Args:
            bench_clone: The mock state folder and settings file.
            monkeypatch: pytest's monkeypatch fixture.
            tmp_path: The test's temporary folder.

        Yields:
            None: While the test runs.
        """
        self.root, self.tmp, self.monkeypatch = bench_clone.root, tmp_path, monkeypatch
        self.bench_env, self.elsewhere = bench_clone.bench_env, bench_clone.elsewhere
        self.labgrid = install(monkeypatch)
        self.launch = mock.create_autospec(LAUNCH, return_value="launched")
        monkeypatch.setattr(bench_run, "launch", self.launch)
        saved = {each: signal.getsignal(each) for each in SIGNALS}
        with contextlib.ExitStack() as self.cleanup:
            for each, handler in saved.items():
                self.cleanup.callback(signal.signal, each, handler)
            yield

    def board(self, name: str, machine: str | None = MACHINE, closed: bool = False, **tags: str) -> Path:
        """Make board `name`'s folder, its `env.yaml` unless `closed`, and its place, tagged.

        `machine=None` leaves the place with no `machine` tag.

        Args:
            name: The board's name.
            machine: The place's `machine` tag, or None for none.
            closed: Leave the board's `env.yaml` out.
            **tags: More tags for the place.

        Returns:
            The board's folder.
        """
        folder = state.board(self.root, name)
        (folder / "records").mkdir(parents=True)
        if not closed:
            (folder / "env.yaml").write_text("targets: {}\n")
        if machine is not None:
            tags["machine"] = machine
        self.labgrid.create_place(name, **tags)
        return folder

    def origin(self) -> str:
        """Make a local origin with one commit, served as the configured GitHub repo; its sha.

        Returns:
            The commit's sha.
        """
        self.origin_repo = self.tmp / "origin"
        self.origin_repo.mkdir()
        repo_with_one_commit(self.origin_repo)
        serve_as_github(self.origin_repo)
        return head_sha(self.origin_repo)

    def make_the_clone(self) -> Path:
        """Clone origin into the state folder as the bench does, before the test's stimulus.

        Returns:
            The clone's folder.
        """
        return clone_into_state(self.root, self.origin_repo)

    def cannot_clone(self) -> None:
        """Name a repo that ssh cannot reach in the settings, and keep ssh from asking anyone."""
        settings_file().write_text(settings_file().read_text().replace(GITHUB_REPO, "acme/unreachable"))
        self.monkeypatch.setenv("GIT_SSH_COMMAND", "false")

    def a_job(
        self, board: str = "prod", kind: str = "test", pr: int | None = None, check_id: int | None = None
    ) -> bench_run.Job:
        """A job of `A_SHA` on `board`, as `bench_run.main` builds one.

        Args:
            board: The board's name.
            kind: `"test"` for a job started by hand, `"run"` for a CI job.
            pr: The PR a CI job's merge-queue entry names.
            check_id: The check run a CI job completes.

        Returns:
            The job.
        """
        return bench_run.Job(
            root=str(self.root),
            board=board,
            machine=MACHINE,
            sha=A_SHA,
            ref=A_SHA,
            kind=kind,
            pr=pr,
            set_name=None,
            skip_build=False,
            check_id=check_id,
            pytest_args=[],
        )

    def launched(self) -> list[dict[str, Any]]:
        """The arguments of each `launch` call, by name.

        Returns:
            One dict of arguments per call.
        """
        signature = inspect.signature(LAUNCH)
        return [signature.bind(*each.args, **each.kwargs).arguments for each in self.launch.call_args_list]

    def meanwhile(self, act: Callable[[], Any]) -> Future[Any]:
        """Run `act` on a thread of its own; its future, waited for when the test ends.

        Args:
            act: What to run.

        Returns:
            The future of `act`.
        """
        pool = self.cleanup.enter_context(ThreadPoolExecutor(max_workers=1))
        return pool.submit(act)


class TestJobNames:
    """README "Commands": a job's labgrid name says what it is."""

    @pytest.mark.parametrize(("kind", "board"), [("test", "prod"), ("run", "zero"), ("run", "my-board")])
    def test_a_jobs_name_gives_back_its_kind_and_sha7(self, kind: str, board: str) -> None:
        """A job's name gives back its kind and sha7.

        Args:
            kind: The job's kind.
            board: The board's name.
        """
        parsed = bench_run.parse_name(bench_run.job_name(kind, board, A_SHA))

        assert parsed == (kind, "5585caf"), f"the name of a {kind} job on {board} reads {parsed}"

    @pytest.mark.parametrize("name", ["alice", "hand-zero", "ci-zero", "nightly-zero-5585caf"])
    def test_a_name_no_job_gave_reads_as_by_hand_with_no_sha(self, name: str) -> None:
        """A name no job gave reads as by hand, with no sha.

        Args:
            name: A labgrid user name.
        """
        parsed = bench_run.parse_name(name)

        assert parsed == ("test", ""), f"{name!r} reads {parsed}"


class TestBenchEnv(BenchRunCase):
    """README "Running it" and "Commands": `bench.env`'s values, over the caller's."""

    @pytest.mark.parametrize(
        "written",
        ['# the timer\'s environment\nBENCH_FROM_FILE="from it"\n', "BENCH_FROM_FILE=from it\n"],
        ids=["a quoted value", "an unquoted value"],
    )
    def test_a_value_is_read_over_the_callers_with_its_quotes_removed(self, written: str) -> None:
        """A `bench.env` value is read over the caller's, with its quotes removed.

        Args:
            written: The `bench.env` text.
        """
        self.bench_env.write_text(written)
        self.monkeypatch.setenv("BENCH_FROM_FILE", "the caller's")

        bench_run._load_bench_env()

        read = os.environ["BENCH_FROM_FILE"]
        assert read == "from it", f"bench.env's value, unquoted, over the caller's: {read!r}"

    def test_a_missing_file_is_a_bench_failure_naming_it(self) -> None:
        """A missing `bench.env` is a `BenchFailureError` naming the file."""
        self.bench_env.unlink()

        with pytest.raises(BenchFailureError) as raised:
            bench_run._load_bench_env()

        said = str(raised.value)
        assert said.startswith(f"cannot read {self.bench_env}"), f"it names the file: {said!r}"


class TestPost(BenchRunCase):
    """README "The job": a CI job completes its check with the verdict and record path.

    Attributes:
        RUN_DIR: The run folder the verdict is posted for.
    """

    RUN_DIR = Path("/anywhere/20261130T000000Z")

    @pytest.fixture(autouse=True)
    def _github(self) -> None:
        """Set up the GitHub App's settings, GitHub's mock and a CI job."""
        github_app(self.tmp)
        self.github = GitHub(self.monkeypatch)
        self.job = self.a_job("zero", "run", pr=1, check_id=42)

    def completed(self, conclusion: str, title: str) -> list[tuple[str, int, str, str, str]]:
        """What completing check 42 of zero's run folder with `conclusion` and `title` records.

        Args:
            conclusion: The conclusion.
            title: The title.

        Returns:
            The one completion expected.
        """
        record = "boards/zero/records/20261130T000000Z"
        return [(f"bench ({MACHINE})", 42, conclusion, title, record)]

    @pytest.mark.parametrize(
        ("failure", "conclusion", "title"),
        [
            (None, "success", "PASS"),
            (
                CandidateFailureError("target_suite failed\nE   assert False"),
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
    def test_a_ci_jobs_verdict_completes_its_check_from_the_host_settings_alone(
        self, failure: Exception | None, conclusion: str, title: str
    ) -> None:
        """A CI job's verdict completes its check from the host settings alone, making no tree.

        Args:
            failure: The exception that ended the run, or None if it passed.
            conclusion: The conclusion expected.
            title: The title expected.
        """
        held = sorted(self.root.iterdir())
        assert held == [], f"the state folder holds no tree: {held}"

        self.job._post(failure, self.RUN_DIR)

        completed = self.github.completed
        assert completed == self.completed(conclusion, title), f"check 42 is completed with the verdict: {completed}"
        made = sorted(self.root.iterdir())
        assert made == [], f"posting reads and makes no tree: {made}"


class TestJobRun(BenchRunCase):
    """README "Commands" and "The job": what a job hands its candidate's run."""

    @pytest.fixture(autouse=True)
    def _candidate(self) -> None:
        """Replace `Candidate` with an autospecced mock."""
        self.candidate = mock.create_autospec(candidate.Candidate)
        self.monkeypatch.setattr(bench_run, "Candidate", self.candidate)

    def handed(self) -> tuple[dict[str, Any], dict[str, Any]]:
        """The arguments the candidate's run was made with and run with, each by name.

        Returns:
            The arguments the candidate was made with, then those its run was given.
        """
        made = self.candidate.call_args
        ran = self.candidate.return_value.run.call_args
        return (
            inspect.signature(candidate.Candidate).bind(*made.args, **made.kwargs).arguments,
            inspect.signature(candidate.Candidate.run).bind(None, *ran.args, **ran.kwargs).arguments,
        )

    @pytest.mark.parametrize(
        ("kind", "priority", "post_of"),
        [("test", -1, lambda job: None), ("run", -2, lambda job: job._post)],
        ids=["by hand", "CI"],
    )
    def test_a_job_hands_its_run_its_priority_its_boards_env_and_its_post(
        self, kind: str, priority: int, post_of: Callable[[bench_run.Job], Any]
    ) -> None:
        """A job hands its run its priority, its board's env and its post.

        Args:
            kind: The job's kind.
            priority: The priority expected.
            post_of: Gives the post expected for a job.
        """
        job = self.a_job(kind=kind, check_id=7)

        job.run()

        made, ran = self.handed()
        assert made["priority"] == priority, f"a {kind} job waits at {priority}: {made}"
        env = str(state.board(self.root, "prod") / "env.yaml")
        assert ran["lg_env"] == env, f"the target suite gets the board's {env}: {ran}"
        post = post_of(job)
        assert ran["post"] == post, f"a {kind} job's run posts through {post}: {ran}"

    @pytest.mark.parametrize(
        "ended",
        [ReservationCancelledError("reservation was cancelled"), CandidateFailureError("build exited 3")],
        ids=["cancelled", "the candidate's failure"],
    )
    def test_a_run_that_ends_cancelled_or_in_the_candidates_failure_ends_the_job_quietly(
        self, ended: Exception
    ) -> None:
        """A run ended by a cancel or by the candidate's own failure ends the job without raising.

        Args:
            ended: What the candidate's run raises.
        """
        self.candidate.return_value.run.side_effect = ended

        job_ended = self.a_job().run()

        assert job_ended is None, f"the job ends quietly after {ended!r}: {job_ended!r}"

    def test_a_sigterm_while_the_job_waits_cancels_it_quietly(self) -> None:
        """`SIGTERM` that arrives before the place is held ends the job as a cancel, without raising."""
        self.candidate.return_value.run.side_effect = lambda *args, **kwargs: signal.raise_signal(signal.SIGTERM)

        job_ended = self.a_job().run()

        assert job_ended is None, f"the job ends quietly after SIGTERM: {job_ended!r}"

    def test_the_record_begins_by_pointing_stdout_and_stderr_at_the_log_and_reading_bench_env(
        self, tmp_path: Path
    ) -> None:
        """The job's begin points stdout and stderr at the record's log, then reads `bench.env`.

        Args:
            tmp_path: The test's temporary folder.
        """
        self.bench_env.write_text("BENCH_FROM_FILE=read\n")
        kept = os.dup(1), os.dup(2)
        try:
            with (tmp_path / "bench.log").open("ab+") as log:
                self.a_job()._begin(log)
                os.write(1, b"out;")
                os.write(2, b"err;")
                log.seek(0)
                written = log.read()
        finally:
            os.dup2(kept[0], 1)
            os.dup2(kept[1], 2)
            os.close(kept[0])
            os.close(kept[1])

        assert written == b"out;err;", f"stdout and stderr go to the log: {written!r}"
        read = os.environ["BENCH_FROM_FILE"]
        assert read == "read", f"bench.env is read: {read!r}"

    def test_the_set_skip_build_and_pytest_arguments_launched_reach_the_run(self) -> None:
        """The set, skip-build and pytest arguments given to `launch` reach the candidate's run."""
        with mock.patch.object(subprocess, "Popen", autospec=True) as popen:
            LAUNCH(
                root=self.root,
                board="prod",
                machine=MACHINE,
                sha=A_SHA,
                ref=A_SHA,
                kind="test",
                set_name="replay",
                skip_build=True,
                pytest_args=["-x"],
            )
        command = popen.call_args.args[0]
        given = command[command.index(bench_run.__name__) + 1 :]

        bench_run.main(given)

        made, ran = self.handed()
        assert made["set_name"] == "replay", f"--set reaches the run: {made}"
        assert made["skip_build"] is True, f"--skip-build reaches the run: {made}"
        assert ran["pytest_args"] == ["-x"], f"the pytest arguments reach the run: {ran}"


class TestHold(BenchRunCase):
    """README "Commands": whoever takes a place writes its process id before anything runs."""

    def test_holding_a_place_writes_the_holders_pid_to_its_hold_record(self) -> None:
        """Holding a place writes the holder's pid to its hold record."""
        self.labgrid.create_place("build")

        with bench_run.hold(self.root, "build", 0):
            record = state.hold_record(self.root, "build").read_text()

        assert record == f"{os.getpid()}\n", f"build's record is this process's pid: {record!r}"


class TestHeldByAnAncestor(BenchRunCase):
    """README "Commands": an exec passes straight through only from a descendant of the holder."""

    def live_child(self) -> int:
        """Start a child process that runs until the test ends; its pid.

        Returns:
            The child's process id.
        """
        child = subprocess.Popen(["sleep", "60"])
        self.cleanup.callback(child.wait)
        self.cleanup.callback(child.kill)
        return child.pid

    @pytest.mark.parametrize(
        ("recorded", "holder", "through"),
        [
            ("build", lambda case: f"{os.getppid()}\n", True),
            ("build", lambda case: f"{os.getpid()}\n", False),
            ("build", lambda case: "", False),
            ("build", lambda case: f"{case.live_child()}\n", False),
            ("zero", lambda case: f"{os.getppid()}\n", False),
        ],
        ids=[
            "this process's parent",
            "this process",
            "an empty record",
            "a live child of this process",
            "another place's record",
        ],
    )
    def test_an_exec_of_build_passes_through_only_under_its_holder(
        self, recorded: str, holder: Callable[[Any], str], through: bool
    ) -> None:
        """An exec of build passes through only under its holder.

        Args:
            recorded: The place whose hold record is written.
            holder: Gives the record's text for the test case.
            through: Whether an ancestor is expected to hold build.
        """
        record = state.hold_record(self.root, recorded)
        record.parent.mkdir(parents=True)
        record.write_text(holder(self))

        held = bench_run._held_by_an_ancestor(self.root, "build")

        assert held is through, f"{record.read_text()!r} in {recorded}'s record: {held}"


class TestAncestors(BenchRunCase):
    """README "Commands": the process ids above this process, read from `/proc`."""

    def test_the_walk_ends_at_an_ancestor_whose_stat_cannot_be_read(self) -> None:
        """The walk gives an ancestor whose `/proc/<pid>/stat` is unreadable, then ends.

        Guards against `bench exec` raising when an ancestor's `/proc/<pid>/stat` has gone while the walk is
        on it (`_ancestors`).
        """
        no_such_process = 2_000_000_000
        self.monkeypatch.setattr(os, "getppid", lambda: no_such_process)

        ancestors = list(bench_run._ancestors())

        assert ancestors == [no_such_process], f"the unreadable parent is the last ancestor: {ancestors}"


class Alarm(NamedTuple):
    """One `signal.alarm` call: the seconds asked for, and who held the builder then.

    Attributes:
        seconds: The seconds asked for.
        holder: Who held the builder then.
    """

    seconds: int
    holder: str | None


class TestTheHoldLimit(BenchRunCase):
    """README "The job", the limit on how long a job holds a place.

    The alarm is set once the place is held, never while the job waits in its line, and cleared
    before the place is released.
    """

    @pytest.fixture(autouse=True)
    def _job(self) -> None:
        """Make the builder place, a job and a recorded `signal.alarm`."""
        self.labgrid.create_place("build")
        self.job = self.a_job()
        self.monkeypatch.setenv("LG_USERNAME", self.job.name)
        self.alarms = []
        self.monkeypatch.setattr(signal, "alarm", self.record_alarm)

    def record_alarm(self, seconds: int) -> int:
        """Record an alarm set to `seconds`, with who held the builder then; no alarm is set.

        Args:
            seconds: The alarm's seconds.

        Returns:
            0, the seconds left on a previous alarm.
        """
        self.alarms.append(Alarm(seconds, self.labgrid.holder("build")))
        return 0

    def test_the_alarm_is_set_to_six_hours_once_the_place_is_held(self) -> None:
        """The alarm is set to six hours once the place is held."""
        with self.job._holding("builder"):
            pass

        first = self.alarms[0]
        assert first.seconds == 6 * 3600, f"the first alarm is six hours: {first}"
        assert first.holder == self.job.name, f"it is set holding the place: {first}"

    def test_waiting_in_the_line_sets_no_alarm(self) -> None:
        """Waiting in the line sets no alarm."""
        self.labgrid.hold("build")

        def while_it_waits() -> list[Alarm]:
            """Release the place once the job waits for it.

            Returns:
                The alarms set so far.
            """
            self.labgrid.wait_for(lambda: self.labgrid.waiting("build"))
            alarms = list(self.alarms)
            self.labgrid.release("build")
            return alarms

        seen = self.meanwhile(while_it_waits)
        with self.job._holding("builder"):
            pass

        alarms = seen.result()
        assert alarms == [], f"no alarm while the job waits in the line: {alarms}"

    def test_the_alarm_is_cleared_before_the_place_is_released(self) -> None:
        """The alarm is cleared before the place is released."""
        with self.job._holding("builder"):
            pass

        last = self.alarms[-1]
        assert last.seconds == 0, f"the last alarm clears it: {last}"
        assert last.holder == self.job.name, f"it is cleared while the place is still held: {last}"

    def test_a_board_closed_when_the_job_gets_it_is_cancelled_with_its_reason_and_the_alarm_cleared(self) -> None:
        """A board closed by the time the job holds it is a cancel giving the reason, with the alarm cleared.

        Guards against a job running on a board closed while it waited its turn (`Job._holding`).
        """
        self.board("prod", closed=True)

        with pytest.raises(ReservationCancelledError) as cancelled, self.job._holding("board"):
            pytest.fail("a closed board is held for the job")

        said = str(cancelled.value)
        assert said == "prod has no env.yaml", f"the cancel gives the reason: {said!r}"
        last = self.alarms[-1]
        assert last.seconds == 0, f"the alarm is cleared on the way out: {last}"


class TestGitQuietly(BenchRunCase):
    """README "Commands": a git failure in exec's tree is refused with git's own first line."""

    def test_a_failing_git_command_raises_its_name_and_gits_first_line(self) -> None:
        """A failing git command raises its name and git's first line."""
        tree = self.tmp / "tree"
        tree.mkdir()
        repo_with_one_commit(tree)
        first = head_sha(tree)
        (tree / "added.txt").write_text("tracked in the second commit\n")
        git(tree, "add", "added.txt")
        git(tree, "commit", "-q", "-m", "second")
        second = head_sha(tree)
        git(tree, "checkout", "-q", first)
        (tree / "added.txt").write_text("untracked here\n")
        refused = subprocess.run(["git", "checkout", second], cwd=tree, capture_output=True, text=True)
        lines = refused.stderr.splitlines()
        assert refused.returncode != 0, f"git refuses the checkout: {refused}"
        assert len(lines) > 1, f"git's refusal runs to more than one line: {lines}"

        with pytest.raises(BenchFailureError) as raised:
            bench_run._git_quietly(candidate.checkout_commit, tree, second)

        said = str(raised.value)
        assert said == f"git checkout: {lines[0]}", f"git's first line, named: {said!r}"


class TestStartByHand(BenchRunCase):
    """README "Commands", `bench test`: a job of a ref on a board, fetched when it is queued."""

    @pytest.fixture(autouse=True)
    def _origin(self) -> None:
        """Make the origin and keep its commit."""
        self.sha = self.origin()

    def labgrid_is_down(self) -> Start:
        """Labgrid is down; the refusal is the error labgrid's own read gives, unwrapped.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod")
        self.labgrid.stop()
        with pytest.raises(LabgridError) as down:
            labgrid_adapter.tags()
        return Start(self.sha, re.escape(str(down.value)))

    def the_place_has_no_machine_tag(self) -> Start:
        """The place has no `machine` tag; the refusal names the board.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod", machine=None)
        return Start(self.sha, re.escape("labgrid has no place prod with a machine tag"))

    def the_board_is_closed(self) -> Start:
        """The board has no `env.yaml`; the refusal names the board.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod", closed=True)
        return Start(self.sha, re.escape("prod has no env.yaml"))

    def the_ref_is_not_a_commit(self) -> Start:
        """The ref names no commit; the refusal is git's failed command, naming the ref.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod")
        return Start("no-such-ref", r"Command .*no-such-ref.* returned non-zero exit status \d+\.")

    def the_clone_cannot_be_made(self) -> Start:
        """No clone can be made; the refusal names git's command and gives its first line.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod")
        self.cannot_clone()
        return Start(self.sha, r"git clone: \S.*")

    def origin_cannot_be_fetched(self) -> Start:
        """The clone's origin is gone; the refusal names git's fetch and gives its first line.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod")
        clone = self.make_the_clone()
        git(clone, "remote", "set-url", "origin", str(self.tmp / "gone.git"))
        return Start(self.sha, r"git fetch: \S.*")

    def the_source_cannot_be_fetched_from(self) -> Start:
        """`-C` names a directory the clone may not fetch from; the refusal is git's fetch.

        Returns:
            The ref and the refusal expected.
        """
        self.board("prod")
        clone = self.make_the_clone()
        git(clone, "config", "protocol.file.allow", "never")
        source = self.tmp / "src"
        source_repo(source)
        return Start("HEAD", r"git fetch: \S.*", source=str(source))

    @pytest.mark.parametrize(
        ("refusal", "raised"),
        [
            pytest.param(labgrid_is_down, LabgridError, id="labgrid cannot be reached"),
            pytest.param(the_place_has_no_machine_tag, RuntimeError, id="no machine tag"),
            pytest.param(the_board_is_closed, RuntimeError, id="the board is closed"),
            pytest.param(the_ref_is_not_a_commit, subprocess.CalledProcessError, id="the ref is not a commit"),
            pytest.param(the_clone_cannot_be_made, BenchFailureError, id="no clone can be made"),
            pytest.param(origin_cannot_be_fetched, BenchFailureError, id="origin cannot be fetched"),
            pytest.param(the_source_cannot_be_fetched_from, BenchFailureError, id="-C cannot be fetched from"),
        ],
    )
    def test_a_job_that_cannot_be_started_is_refused_and_nothing_is_launched(
        self, refusal: Callable[[Any], Start], raised: type[Exception]
    ) -> None:
        """A job that cannot be started is refused, and nothing is launched.

        Args:
            refusal: Arranges the refusal and gives the ref and the refusal expected.
            raised: The exception type the refusal raises.
        """
        start = refusal(self)

        with pytest.raises(raised) as refused:
            bench_run.start_by_hand(self.root, "prod", start.ref, source=start.source)

        said = str(refused.value)
        assert re.fullmatch(start.says, said), f"the refusal says {start.says!r}: {said!r}"
        launched = self.launched()
        assert launched == [], f"no job is launched: {launched}"

    def test_the_set_skip_build_and_pytest_arguments_given_reach_launch(self) -> None:
        """The set, skip-build and pytest arguments given reach `launch`."""
        self.board("prod")

        bench_run.start_by_hand(self.root, "prod", self.sha, set_name="replay", skip_build=True, pytest_args=["-x"])

        launches = self.launched()
        assert len(launches) == 1, f"one job is launched: {launches}"
        (launched,) = launches
        assert launched["set_name"] == "replay", f"--set reaches the job: {launched}"
        assert launched["skip_build"] is True, f"--skip-build reaches the job: {launched}"
        assert launched["pytest_args"] == ["-x"], f"the pytest arguments reach it: {launched}"

    def test_a_commit_pushed_after_the_clone_is_fetched_when_the_job_is_queued(self) -> None:
        """A commit pushed after the clone is fetched when the job is queued."""
        self.board("prod")
        self.make_the_clone()
        later = commit_work(self.origin_repo, "later")

        bench_run.start_by_hand(self.root, "prod", later)

        launches = self.launched()
        assert len(launches) == 1, f"one job is launched: {launches}"
        (launched,) = launches
        assert launched["sha"] == later, f"the job is of {later}, fetched when queued: {launched}"

    def test_the_clone_is_made_when_the_job_is_queued_and_holds_no_tree(self) -> None:
        """The clone is made when the job is queued, and holds no tree."""
        self.board("prod")

        bench_run.start_by_hand(self.root, "prod", self.sha)

        clone = state.clone(self.root)
        held = has_commit(clone, self.sha)
        assert held, f"the clone is made, holding the head commit: {held}"
        trees = worktrees(clone)
        assert trees == {clone.resolve()}, f"no tree is made: {trees}"
        builder = state.builder(self.root)
        assert not builder.exists(), f"no builder tree before its phase: {builder} exists"
        checkout = state.checkout(self.root, "prod")
        assert not checkout.exists(), f"no checkout before its phase: {checkout} exists"

    def test_with_a_source_directory_the_ref_resolves_and_is_fetched_there_not_from_origin(self) -> None:
        """With a source directory the ref resolves and is fetched there, not from origin."""
        self.board("prod")
        clone = self.make_the_clone()
        pushed_since = commit_work(self.origin_repo, "pushed after the clone")
        source = self.tmp / "src"
        unpushed = source_repo(source)

        bench_run.start_by_hand(self.root, "prod", "HEAD", source=str(source))

        launches = self.launched()
        assert len(launches) == 1, f"one job is launched: {launches}"
        (launched,) = launches
        assert launched["sha"] == unpushed, f"HEAD resolves in {source}: {launched}"
        assert has_commit(clone, unpushed), f"{unpushed} is fetched from {source}"
        assert not has_commit(clone, pushed_since), f"origin is not fetched for -C: {pushed_since} is"


class TestTick(BenchRunCase):
    """README "Commands", `bench run`: a job per CI board for the first entry without its check."""

    @pytest.fixture(autouse=True)
    def _merge_queue(self) -> None:
        """Make the origin, three boards and a merge queue of three entries."""
        github_app(self.tmp)
        self.origin()
        self.first = commit_work(self.origin_repo, "first")
        self.second = commit_work(self.origin_repo, "second")
        self.board("zero", MACHINE, ci="yes")
        self.board("three", OTHER_MACHINE, ci="yes")
        self.board("prod", MACHINE)
        self.github = GitHub(self.monkeypatch)
        self.github.entries = [
            {"pr": 1, "title": "first", "sha": self.first},
            {"pr": 2, "title": "second", "sha": self.second},
            {"pr": 3, "title": "not built yet", "sha": None},
        ]

    def jobs(self) -> list[tuple[str, str]]:
        """`(board, sha)` of each job launched, in order.

        Returns:
            One `(board, sha)` per launch.
        """
        return [(each["board"], each["sha"]) for each in self.launched()]

    def test_each_types_check_is_started_once_per_entry_across_three_ticks(self) -> None:
        """Each type's check is started once per entry across three ticks."""
        for _ in range(3):
            bench_run.tick(self.root)

        started = sorted(self.github.started)
        assert started == sorted(
            [
                (self.first, f"bench ({MACHINE})"),
                (self.first, f"bench ({OTHER_MACHINE})"),
                (self.second, f"bench ({MACHINE})"),
                (self.second, f"bench ({OTHER_MACHINE})"),
            ]
        ), f"each type's check is started on each built entry once: {started}"

    def test_an_entry_that_carries_a_types_check_gets_no_job_of_that_type(self) -> None:
        """An entry that carries a type's check gets no job of that type."""
        self.github.runs.append((self.first, f"bench ({MACHINE})"))

        bench_run.tick(self.root)

        started = self.github.started
        assert (self.first, f"bench ({MACHINE})") not in started, (
            f"an answered entry is not started again for its type: {started}"
        )
        jobs = self.jobs()
        assert ("zero", self.first) not in jobs, f"no job of that type: {jobs}"
        assert ("three", self.first) in jobs, f"the other type's job: {jobs}"

    def test_a_closed_ci_board_is_skipped_and_the_tick_goes_on(self) -> None:
        """A closed CI board is skipped and the tick goes on."""
        (state.board(self.root, "zero") / "env.yaml").unlink()

        bench_run.tick(self.root)

        names = [name for _, name in self.github.started]
        assert f"bench ({MACHINE})" not in names, f"nothing is started for the closed board: {names}"
        jobs = self.jobs()
        assert jobs == [("three", self.first)], f"only the open board's job: {jobs}"

    def test_each_job_carries_the_id_of_the_check_its_tick_started(self) -> None:
        """Each job carries the id of the check its tick started."""
        bench_run.tick(self.root)

        carried = {(each["sha"], each["board"], each["check_id"]) for each in self.launched()}
        started = {
            (self.first, board, self.github.started.index((self.first, f"bench ({machine})")) + 1)
            for board, machine in (("zero", MACHINE), ("three", OTHER_MACHINE))
        }
        assert carried == started, f"each job carries its type's check id: {carried}"

    def test_a_board_takes_the_merge_queues_entries_in_githubs_order(self) -> None:
        """A board takes the merge queue's entries in GitHub's order."""
        bench_run.tick(self.root)
        bench_run.tick(self.root)

        for board in ("zero", "three"):
            taken = [sha for name, sha in self.jobs() if name == board]
            assert taken == [self.first, self.second], f"{board} takes the first entry first"

    def test_a_ci_place_with_no_machine_tag_stops_the_tick_before_it_starts_anything(self) -> None:
        """A CI place with no `machine` tag stops the tick before it starts anything."""
        self.board("bare", machine=None, ci="yes")

        with pytest.raises(RuntimeError) as raised:
            bench_run.tick(self.root)

        said = str(raised.value)
        assert said == "labgrid has no place bare with a machine tag", f"it says why: {said!r}"
        started = self.github.started
        assert started == [], f"no check is started: {started}"
        launched = self.launched()
        assert launched == [], f"no job is launched: {launched}"

    def test_the_tick_fetches_origin_into_the_clone_before_it_starts_a_check(self) -> None:
        """The tick fetches origin into the clone before it starts a check."""
        clone = self.make_the_clone()
        pushed_since = commit_work(self.origin_repo, "pushed after the clone")
        self.github.entries = [{"pr": 4, "title": "pushed since", "sha": pushed_since}]

        bench_run.tick(self.root)

        assert has_commit(clone, pushed_since), f"the merge-queue commit {pushed_since} is fetched"
        jobs = set(self.jobs())
        assert jobs == {("zero", pushed_since), ("three", pushed_since)}, (
            f"the jobs of the fetched commit are launched: {jobs}"
        )

    def test_a_tick_whose_fetch_fails_starts_no_check(self) -> None:
        """A tick whose fetch fails starts no check."""
        clone = self.make_the_clone()
        git(clone, "remote", "set-url", "origin", str(self.tmp / "gone.git"))

        with pytest.raises(BenchFailureError) as raised:
            bench_run.tick(self.root)

        said = str(raised.value)
        assert said.startswith("git fetch: "), f"it gives the fetch's failure: {said!r}"
        started = self.github.started
        assert started == [], f"no check is started: {started}"
        launched = self.launched()
        assert launched == [], f"no job is launched: {launched}"

    def test_a_tick_makes_a_missing_clone(self) -> None:
        """A tick makes a missing clone."""
        bench_run.tick(self.root)

        clone = state.clone(self.root)
        held = has_commit(clone, self.first)
        assert held, f"the tick made {clone}, holding the head entry: {held}"
        jobs = set(self.jobs())
        assert jobs == {("zero", self.first), ("three", self.first)}, f"and launched the head entry's jobs: {jobs}"

    def test_a_tick_whose_clone_cannot_be_made_starts_no_check(self) -> None:
        """A tick whose clone cannot be made starts no check."""
        self.cannot_clone()

        with pytest.raises(BenchFailureError) as raised:
            bench_run.tick(self.root)

        said = str(raised.value)
        assert said.startswith("git clone: "), f"it gives the clone's failure: {said!r}"
        started = self.github.started
        assert started == [], f"no check is started: {started}"
        launched = self.launched()
        assert launched == [], f"no job is launched: {launched}"

    def test_a_tick_with_no_open_ci_board_starts_no_check_and_no_job(self) -> None:
        """A tick with no open CI board starts no check and no job.

        Guards against a tick creating check runs on GitHub when no board is open to run them (`tick`).
        """
        for board in ("zero", "three"):
            (state.board(self.root, board) / "env.yaml").unlink()

        bench_run.tick(self.root)

        started = self.github.started
        assert started == [], f"no check is started: {started}"
        jobs = self.jobs()
        assert jobs == [], f"no job is launched: {jobs}"


class TestExec(BenchRunCase):
    """README "Commands", `bench exec`: a command run holding a place, at the caller's commit."""

    @pytest.fixture(autouse=True)
    def _caller(self, capsys: pytest.CaptureFixture[str]) -> None:
        """Make the origin, a board, the builder place and a caller checkout with an unpushed commit.

        Args:
            capsys: pytest's output capture.
        """
        self.capsys = capsys
        self.origin()
        self.board("zero")
        self.labgrid.create_place("build")
        self.caller = self.tmp / "work"
        git(self.tmp, "clone", "-q", str(self.origin_repo), str(self.caller))
        self.unpushed = commit_work(self.caller)
        self.monkeypatch.chdir(self.caller)
        self.ran = self.tmp / "ran"

    def neither_build_nor_a_board(self) -> tuple[str, list[str], str]:
        """A place, the command, and the refusal as a pattern.

        Returns:
            The place, the command and the refusal pattern.
        """
        self.labgrid.create_place("nowhere")
        refusal = "nowhere is neither build nor a board with an env.yaml"
        return "nowhere", touching(self.ran), re.escape(refusal)

    def no_command(self) -> tuple[str, list[str], str]:
        """No command is given; the refusal says so.

        Returns:
            The place, the command and the refusal pattern.
        """
        return "build", [], re.escape("no command after --")

    def a_caller_outside_any_checkout(self) -> tuple[str, list[str], str]:
        """The caller is outside any checkout; the refusal names the directory.

        Returns:
            The place, the command and the refusal pattern.
        """
        self.monkeypatch.chdir(self.elsewhere)
        refusal = f"HEAD does not resolve to a commit in {self.elsewhere}"
        return "build", touching(self.ran), re.escape(refusal)

    def an_unreadable_bench_env_for_build(self) -> tuple[str, list[str], str]:
        """The refusal names the file, then the reason it cannot be read.

        Returns:
            The place, the command and the refusal pattern.
        """
        self.bench_env.unlink()
        return "build", touching(self.ran), re.escape(f"cannot read {self.bench_env}: ") + ".+"

    def a_place_labgrid_does_not_have(self) -> tuple[str, list[str], str]:
        """The board has an `env.yaml` but labgrid has no such place; the refusal names it.

        Returns:
            The place, the command and the refusal pattern.
        """
        folder = state.board(self.root, "unlisted")
        folder.mkdir(parents=True)
        (folder / "env.yaml").write_text("targets: {}\n")
        return "unlisted", touching(self.ran), re.escape("labgrid has no place unlisted")

    @pytest.mark.parametrize(
        ("refusal", "raised"),
        [
            pytest.param(neither_build_nor_a_board, RuntimeError, id="neither build nor a board"),
            pytest.param(no_command, RuntimeError, id="no command"),
            pytest.param(a_caller_outside_any_checkout, RuntimeError, id="outside a checkout"),
            pytest.param(an_unreadable_bench_env_for_build, BenchFailureError, id="no bench.env"),
            pytest.param(a_place_labgrid_does_not_have, RuntimeError, id="unlisted"),
        ],
    )
    def test_a_refused_exec_runs_nothing_and_never_joins_a_line(
        self, refusal: Callable[[Any], tuple[str, list[str], str]], raised: type[Exception]
    ) -> None:
        """A refused exec runs nothing and never joins a line.

        Args:
            refusal: Arranges the refusal and gives the place, the command and the refusal pattern.
            raised: The exception type the refusal raises.
        """
        place, command, says = refusal(self)

        with pytest.raises(raised) as refused:
            bench_run.exec_command(self.root, place, command)

        said = str(refused.value)
        assert re.fullmatch(says, said), f"the refusal says {says!r}: {said!r}"
        entries, tokens, ran = self.labgrid.entries, self.labgrid.tokens(), self.ran.exists()
        assert entries == [], f"no place is held: {entries}"
        assert tokens == [], f"nothing waits: {tokens}"
        assert not ran, f"the command never ran: ran={ran}"

    def test_a_board_whose_env_yaml_goes_while_exec_waits_is_refused_once_held(self) -> None:
        """A board whose `env.yaml` goes while exec waits is refused once held."""
        self.labgrid.hold("zero")

        def while_it_waits() -> None:
            """Close the board, then release the place, once exec waits for it."""
            self.labgrid.wait_for(lambda: self.labgrid.waiting("zero"))
            (state.board(self.root, "zero") / "env.yaml").unlink()
            self.labgrid.release("zero")

        closing = self.meanwhile(while_it_waits)
        with pytest.raises(RuntimeError) as refused:
            bench_run.exec_command(self.root, "zero", touching(self.ran))
        closing.result()

        said = str(refused.value)
        assert said == "zero has no env.yaml", f"the refusal says why: {said!r}"
        entries = self.labgrid.entries
        assert entries == ["zero"], f"refused once held: {entries}"
        holder = self.labgrid.holder("zero")
        assert holder is None, f"the board is released, not held by {holder}"
        ran = self.ran.exists()
        assert not ran, f"the command never ran: ran={ran}"

    @pytest.mark.parametrize(
        ("place", "tree"),
        [("build", state.builder), ("zero", lambda root: state.checkout(root, "zero"))],
        ids=["build", "a board"],
    )
    def test_exec_from_a_subdirectory_runs_in_the_places_own_tree_at_the_callers_commit(
        self, place: str, tree: Callable[[Path], Path]
    ) -> None:
        """An exec from a subdirectory runs in the place's own tree at the caller's commit.

        Args:
            place: The place to hold.
            tree: Gives the place's tree for the state folder.
        """
        subdirectory = self.caller / "sub"
        subdirectory.mkdir()
        self.monkeypatch.chdir(subdirectory)
        seen = self.tmp / "seen"
        command = ["sh", "-c", f"pwd -P > {seen}; git rev-parse HEAD >> {seen}; exit 3"]

        status = bench_run.exec_command(self.root, place, command)

        assert status == 3, f"exec gives the command's status 3, not {status}"
        where, head = seen.read_text().splitlines()
        own = str(tree(self.root).resolve())
        assert where == own, f"the command runs in {own}, not {where}"
        assert head == self.unpushed, f"at the caller's commit, not {head}"

    def test_a_git_failure_in_the_tree_is_refused_with_gits_first_line_and_the_place_released(
        self,
    ) -> None:
        """A git failure in the tree is refused with git's first line, and the place is released."""
        tree = state.checkout(self.root, "zero")
        tree.mkdir()
        refused = subprocess.run(["git", "status", "--porcelain"], cwd=tree, capture_output=True, text=True)
        assert refused.returncode != 0, f"git cannot use {tree}: {refused}"

        with pytest.raises(BenchFailureError) as raised:
            bench_run.exec_command(self.root, "zero", touching(self.ran))

        said = str(raised.value)
        first = refused.stderr.splitlines()[0]
        assert said == f"git status: {first}", f"git's first line, named: {said!r}"
        entries = self.labgrid.entries
        assert entries == ["zero"], f"refused once held: {entries}"
        holder = self.labgrid.holder("zero")
        assert holder is None, f"the board is released, not held by {holder}"
        ran = self.ran.exists()
        assert not ran, f"the command never ran: ran={ran}"

    def test_a_release_that_fails_after_the_command_keeps_its_status_and_says_so(self) -> None:
        """A release that fails after the command keeps the command's status and says so."""
        go = self.tmp / "go"
        waits_for_go = f"for _ in $(seq 300); do [ -e {go} ] && exit 5; sleep 0.1; done; exit 7"
        command = ["sh", "-c", waits_for_go]

        def once_held() -> None:
            """Stop labgrid once exec holds the place, then let the command end."""
            self.labgrid.wait_for(lambda: self.labgrid.entries)
            self.labgrid.stop()
            go.touch()

        failing = self.meanwhile(once_held)
        status = bench_run.exec_command(self.root, "build", command)
        failing.result()

        assert status == 5, f"exec gives the command's own status, not 2: {status}"
        err = self.capsys.readouterr().err
        errors = [line for line in err.splitlines() if line.startswith("BENCH ERROR: ")]
        assert len(errors) == 1, f"one BENCH ERROR line: {err!r}"
        record = state.hold_record(self.root, "build")
        assert not record.exists(), f"no hold record is left: {record}"

    def test_labgrid_failing_before_the_place_is_held_is_raised_and_the_signals_are_put_back(self) -> None:
        """A labgrid failure before the command starts is raised, with the caller's signal handlers put back.

        Guards against `bench exec` leaving its signal handlers installed when labgrid fails before the
        command starts (`exec_command`).
        """
        real_tags = labgrid_adapter.tags

        def tags_then_labgrid_stops() -> dict[str, dict[str, str]]:
            """The places labgrid has, and then labgrid stops.

            Returns:
                The places' tags.
            """
            tags = real_tags()
            self.labgrid.stop()
            return tags

        self.monkeypatch.setattr(labgrid_adapter, "tags", tags_then_labgrid_stops)
        before = {each: signal.getsignal(each) for each in (signal.SIGTERM, signal.SIGHUP)}

        with pytest.raises(LabgridError):
            bench_run.exec_command(self.root, "build", touching(self.ran))

        after = {each: signal.getsignal(each) for each in before}
        assert after == before, f"the caller's handlers are back: {after}"
        ran = self.ran.exists()
        assert not ran, f"the command never ran: ran={ran}"
        record = state.hold_record(self.root, "build")
        assert not record.exists(), f"no hold record is left: {record}"

    def test_an_exec_under_its_holder_replaces_the_process_with_the_command_reserving_nothing(self) -> None:
        """An exec under its holder enters the place's tree, resets SIGPIPE, then replaces the process.

        This is the one home of the lines before the replacement: `os.execvp` ends the process before coverage
        is saved, so no real run is measured there.

        Only the replacing call is mocked: the real call ends the test process, and the system test
        shows it ends the exec's own process in the place's tree.
        """
        record = state.hold_record(self.root, "build")
        record.parent.mkdir(parents=True)
        record.write_text(f"{os.getppid()}\n")
        tree = state.builder(self.root)
        tree.mkdir(parents=True, exist_ok=True)
        seen: list[tuple[str, list[str], Path, object]] = []

        def execvp(file: str, args: list[str]) -> None:
            """Record the state the process is in when it would be replaced.

            Args:
                file: The program.
                args: Its arguments.
            """
            seen.append((file, args, Path.cwd(), signal.getsignal(signal.SIGPIPE)))

        before = signal.signal(signal.SIGPIPE, signal.SIG_IGN)
        try:
            with mock.patch.object(os, "execvp", side_effect=execvp):
                bench_run.exec_command(self.root, "build", ["make", "-j2"])
        finally:
            signal.signal(signal.SIGPIPE, before)

        assert seen == [("make", ["make", "-j2"], tree.resolve(), signal.SIG_DFL)], (
            f"the command, replacing a process in the place's tree with SIGPIPE reset: {seen}"
        )
        entries = self.labgrid.entries
        assert entries == [], f"nothing is reserved: {entries}"


class TestRunningTheCommand(BenchRunCase):
    """README "Commands": `SIGTERM` and `SIGHUP` reach the command, from before it exists or while it runs.

    The command is a real child process that would sleep for five seconds, so a signal that is not
    passed on shows as a status of 0, not as a hang.
    """

    @pytest.mark.parametrize("sent", [signal.SIGTERM, signal.SIGHUP], ids=["SIGTERM", "SIGHUP"])
    def test_a_signal_that_arrives_while_the_command_starts_is_passed_on_once_it_exists(self, sent: int) -> None:
        """A signal that arrives before the command exists is passed on to it once it does.

        Args:
            sent: The signal sent to this process while the command is being started.
        """
        real = subprocess.Popen

        def start(command: list[str], cwd: Path) -> subprocess.Popen[bytes]:
            """Receive the signal as the command is being started, then start it.

            Args:
                command: The command.
                cwd: Where it runs.

            Returns:
                The child.
            """
            signal.raise_signal(sent)
            return real(command, cwd=cwd)

        with mock.patch.object(subprocess, "Popen", side_effect=start):
            status = bench_run._run(self.tmp, [sys.executable, "-c", SLEEP_FIVE_SECONDS, str(self.tmp / "up")])

        assert status == 128 + sent, f"the command is ended by the signal: {status}"

    @pytest.mark.parametrize("sent", [signal.SIGTERM, signal.SIGHUP], ids=["SIGTERM", "SIGHUP"])
    def test_a_signal_that_arrives_while_the_command_runs_is_passed_on_to_it(self, sent: int) -> None:
        """A signal that arrives while the command runs is passed on to it.

        Args:
            sent: The signal sent to this process while the command runs.
        """
        up = self.tmp / "up"
        main = threading.main_thread().ident
        assert main is not None, "the main thread has an id"

        def send_when_up() -> None:
            """Signal this process's main thread once the command has said it is running."""
            deadline = time.monotonic() + 10
            while not up.exists() and time.monotonic() < deadline:
                time.sleep(0.01)
            signal.pthread_kill(main, sent)

        sender = self.meanwhile(send_when_up)

        status = bench_run._run(self.tmp, [sys.executable, "-c", SLEEP_FIVE_SECONDS, str(up)])

        sender.result()
        assert status == 128 + sent, f"the command is ended by the signal: {status}"


class TestRunAsAProgram(BenchRunCase):
    """README "The job": `python -m wisebench.lab.bench_run '<job json>'` runs that job."""

    def test_the_program_runs_the_job_its_argument_describes(self) -> None:
        """Run as a program, it runs the job of the JSON it is given."""
        real = candidate.Candidate
        made = mock.create_autospec(real)
        self.monkeypatch.setattr(candidate, "Candidate", made)
        with mock.patch.object(subprocess, "Popen", autospec=True) as popen:
            LAUNCH(
                root=self.root,
                board="prod",
                machine=MACHINE,
                sha=A_SHA,
                ref=A_SHA,
                kind="test",
                pytest_args=["-x"],
            )
        command = popen.call_args.args[0]
        self.monkeypatch.setattr(sys, "argv", ["bench_run", *command[command.index(bench_run.__name__) + 1 :]])

        runpy.run_path(inspect.getfile(bench_run), run_name="__main__")

        call, ran_call = made.call_args, made.return_value.run.call_args
        built = inspect.signature(real).bind(*call.args, **call.kwargs).arguments
        ran = inspect.signature(real.run).bind(None, *ran_call.args, **ran_call.kwargs).arguments
        assert built["sha"] == A_SHA, f"the job of the JSON ran: {built}"
        assert ran["pytest_args"] == ["-x"], f"with its pytest arguments: {ran}"
