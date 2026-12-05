"""BenchRun: the CI tick, the start of a job, one job, and `bench exec`.

A job is a plain detached process (`python -m` this module, given the job as JSON). It waits in
labgrid's line for the builder unless its image is kept, builds in `builder/`, then waits in its
board's line and tests in the board's checkout. Its labgrid name says what it is and is its labgrid
user.

`bench exec` holds the builder or a board for one command's whole life, in that place's tree at the
caller's commit; a process its holder started passes straight through.
"""

import contextlib
import functools
import json
import os
import signal
import subprocess
import sys
import tempfile
from collections.abc import Callable, Generator, Iterator, Sequence
from contextlib import contextmanager
from datetime import UTC, datetime
from pathlib import Path
from types import FrameType
from typing import Any, BinaryIO, NoReturn

from wisebench.lab import bench_state, bench_test, labgrid_adapter, state
from wisebench.lab.bench_test import BenchFailure, BenchTest, CandidateFailure
from wisebench.lab.check import Check
from wisebench.lab.config import host_settings, settings_path
from wisebench.lab.labgrid_adapter import Cancelled, LabgridError

HOLD_LIMIT = 6 * 3600
PRIORITY = {"test": -1, "run": -2}
PREFIX = {"test": "hand", "run": "ci"}
BUILDER_PLACE = "build"
STOPS = (signal.SIGTERM, signal.SIGHUP, signal.SIGINT, signal.SIGQUIT)


def job_name(kind: str, board: str, sha: str) -> str:
    """A job's labgrid name, which says what it is: `hand-prod-5585caf` or `ci-prod-5585caf`.

    Args:
        kind: `"test"` for a job started by hand, `"run"` for a CI job.
        board: The board's name.
        sha: The commit the job tests.

    Returns:
        The name.
    """
    return f"{PREFIX[kind]}-{board}-{sha[:7]}"


def parse_name(name: str) -> tuple[str, str]:
    """The kind and the sha7 a job's labgrid name carries; the inverse of `job_name`.

    Args:
        name: A labgrid user name.

    Returns:
        `"test"` for a hand job, `"run"` for a CI job, and the name's sha7; a
        name that is neither, a person's, gives `"test"` and a blank sha.
    """
    prefix, _, rest = name.partition("-")
    kinds = {value: key for key, value in PREFIX.items()}
    if prefix not in kinds or "-" not in rest:
        return "test", ""
    return kinds[prefix], rest.rpartition("-")[2]


def launch(
    root: Path,
    board: str,
    machine: str,
    sha: str,
    ref: str,
    kind: str,
    pr: int | None = None,
    set_name: str | None = None,
    skip_build: bool = False,
    check_id: int | None = None,
    pytest_args: Sequence[str] = (),
) -> str:
    """Start a job as a detached background process and return at once.

    Args:
        root: The bench's state folder.
        board: The board's name.
        machine: The board's `machine=` tag.
        sha: The commit to build and test.
        ref: The name the record shows for the commit.
        kind: `"test"` for a job started by hand, `"run"` for a CI job.
        pr: The PR a CI job's merge-queue entry names.
        set_name: The replay set name.
        skip_build: Test the board as it is, with no build.
        check_id: The check run a CI job completes.
        pytest_args: Arguments for the target suite.

    Returns:
        The job's labgrid name.

    Raises:
        ValueError: The settings file has no `[run] unit`, which a job stops on a bench fault.
    """
    if bench_state.read_run_unit() is None:
        raise ValueError(f"{settings_path()} is missing [run] unit, required for bench run")
    assert __spec__ is not None, "a job is started from an imported module"
    job = {
        "root": str(root),
        "board": board,
        "machine": machine,
        "sha": sha,
        "ref": ref,
        "kind": kind,
        "pr": pr,
        "set_name": set_name,
        "skip_build": skip_build,
        "check_id": check_id,
        "pytest_args": list(pytest_args),
    }
    subprocess.Popen(
        [sys.executable, "-m", __spec__.name, json.dumps(job)],
        start_new_session=True,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    return job_name(kind, board, sha)


def start_by_hand(
    root: Path,
    board: str,
    ref: str,
    source: str | None = None,
    set_name: str | None = None,
    skip_build: bool = False,
    pytest_args: Sequence[str] = (),
) -> tuple[str, str]:
    """Start a job of `ref` on a board, as `bench test` and the watch view's `:run` do.

    A `ref` that does not resolve to a commit raises `subprocess.CalledProcessError`; making the
    clone, fetching `origin`, or fetching the commit from `source` failing or timing out raises
    `BenchFailure`; a settings file with no `[run] unit` raises `ValueError`.

    Args:
        root: The bench's state folder.
        board: The board's name.
        ref: The git ref, as typed.
        source: A directory to resolve `ref` in, as typed; its commit is fetched into
            the clone. Without it, `origin` is fetched into the clone and `ref` is resolved there.
        set_name: The replay set name.
        skip_build: Test the board as it is, with no build.
        pytest_args: Arguments for the target suite.

    Returns:
        The job's labgrid name and the full commit.

    Raises:
        RuntimeError: The board is closed (no `env.yaml`, or `DISABLED`), labgrid has no place of
            that name, or the place has no `machine` tag.
    """
    folder = state.board(root, board)
    if reason := bench_state.closed(folder):
        raise RuntimeError(reason)
    clone = state.clone(root)
    bench_test.make_clone(clone, host_settings(settings_path())["github_repo"])
    if source is None:
        bench_test.fetch_origin(clone)
    sha = bench_test.resolve(clone, ref, source)
    if source is not None:
        bench_test.fetch_from(clone, source, sha)
    place = labgrid_adapter.tags().get(board)
    if place is None or "machine" not in place:
        raise RuntimeError(f"labgrid has no place {board} with a machine tag")
    name = launch(
        root,
        board,
        place["machine"],
        sha,
        ref,
        "test",
        set_name=set_name,
        skip_build=skip_build,
        pytest_args=pytest_args,
    )
    return name, sha


def tick(root: Path) -> None:
    """The CI tick: a job for every CI board and every built merge-queue entry without its check.

    Reads the merge queue once, then fetches `origin` into the clone once, making the clone first
    if it is missing. A CI board is a labgrid place tagged `ci=yes`; one with no
    `env.yaml`, or with `DISABLED`, is skipped; one with no `machine` tag is an error. The entries
    go in GitHub's order and the boards in name order. A board takes at most one entry per tick,
    the first without its type's check on the commit. A settings file with no complete `[github]`
    table, a failure to make the clone or fetch `origin` (`BenchFailure`), and whatever the read of
    labgrid or GitHub raises, propagate.

    Args:
        root: The bench's state folder.

    Raises:
        ValueError: The settings file has no `[run] unit`.
        RuntimeError: A CI board's place has no `machine` tag.
    """
    settings = host_settings(settings_path())
    if settings["run_unit"] is None:
        raise ValueError(f"{settings_path()} is missing [run] unit, required for bench run")
    tags = labgrid_adapter.tags()
    machines: dict[str, str] = {}
    for name, place in sorted(tags.items()):
        if place.get("ci") == "yes" and not bench_state.closed(state.board(root, name)):
            if "machine" not in place:
                raise RuntimeError(f"labgrid has no place {name} with a machine tag")
            machines[name] = place["machine"]
    if not machines:
        return
    checks = {
        board: Check(
            settings["github_repo"],
            settings["github_app_id"],
            settings["github_private_key"],
            settings["github_check"],
            machine,
        )
        for board, machine in machines.items()
    }
    entries = next(iter(checks.values())).merge_queue()
    clone = state.clone(root)
    bench_test.make_clone(clone, settings["github_repo"])
    bench_test.fetch_origin(clone)
    started: set[str] = set()
    for entry in entries:
        sha = entry["sha"]
        if sha is None:
            continue
        for board, machine in machines.items():
            if board in started or checks[board].posted(sha):
                continue
            check_id = checks[board].start(sha)
            launch(root, board, machine, sha, sha, "run", pr=entry["pr"], check_id=check_id)
            started.add(board)


def _load_bench_env() -> None:
    """Read `~/.config/wisebench/bench.env` into `os.environ`, its values over the caller's.

    Blank lines and `#` lines are skipped; every other line splits at its first `=`, and one pair
    of double quotes around the value is removed.

    Raises:
        BenchFailure: The file cannot be read.
    """
    path = Path.home() / ".config" / "wisebench" / "bench.env"
    try:
        lines = path.read_text().splitlines()
    except OSError as exc:
        raise BenchFailure(f"cannot read {path}: {exc}") from exc
    for line in lines:
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        key, _, value = line.strip().partition("=")
        if len(value) >= 2 and value[0] == value[-1] == '"':
            value = value[1:-1]
        os.environ[key.strip()] = value


def _raising(exception: BaseException) -> Callable[[int, FrameType | None], NoReturn]:
    """A signal handler that raises `exception`.

    Args:
        exception: What the handler raises.

    Returns:
        The handler.
    """

    def handler(signum: int, frame: FrameType | None) -> NoReturn:
        """Raise the exception `_raising` was given.

        Args:
            signum: The signal's number.
            frame: The interrupted frame.

        Raises:
            exception: The exception `_raising` was given.
        """
        raise exception

    return handler


@contextmanager
def hold(root: Path, place: str, prio: float, on_wait: Callable[[], None] | None = None) -> Generator[None]:
    """Wait in `place`'s line at `prio` and hold it, with the holder's record written.

    Whoever takes a place through the bench writes its process id to `<root>/holds/<place>` before
    anything runs under the hold, and the record is removed before the place is released. labgrid
    has no reentrant hold, so the record is how a command run under a hold is known to be under it.
    A reservation cancelled, or a coordinator that went away, while waiting raises `Cancelled`.

    Args:
        root: The bench's state folder.
        place: The place's name.
        prio: The reservation's priority.
        on_wait: Called once when the place is taken by another;
            see `labgrid_adapter.line`.

    Yields:
        None: While the place is held and recorded.
    """
    record = state.hold_record(root, place)
    with labgrid_adapter.line(place, prio, on_wait):
        try:
            record.parent.mkdir(parents=True, exist_ok=True)
            record.write_text(f"{os.getpid()}\n")
            yield
        finally:
            record.unlink(missing_ok=True)


def exec_command(root: Path, place: str, command: list[str]) -> int:
    """Run `command` holding `place`, in the place's tree at the caller's commit: `bench exec`.

    A process whose ancestor holds `place` through the bench is replaced by the command, in the
    place's tree, reserving nothing. Otherwise the committed `HEAD` of the checkout the caller is in
    is fetched into the clone from that checkout's top level, `build`'s command gets `bench.env`,
    and the place is reserved at priority 0 and held until the command ends, with the tree made if
    missing and checked out at that commit. Before the command starts, `SIGTERM`, `SIGHUP`, `SIGINT`
    and `SIGQUIT` cancel; while it runs, `SIGTERM` and `SIGHUP` are passed on to it and `SIGINT` and
    `SIGQUIT` are left to it. Anything that ends exec before the command starts raises, with the
    place released.

    Args:
        root: The bench's state folder.
        place: `"build"`, or a board with an `env.yaml`.
        command: The command and its arguments.

    Returns:
        The command's status, 128+N if signal N ended it. A release that fails after the
        command ends prints one `BENCH ERROR` line and still returns it.

    Raises:
        RuntimeError: `place` is neither the builder nor a board with an `env.yaml`, or `command` is
            empty.
    """
    if not _open_place(root, place):
        raise RuntimeError(f"{place} is neither {BUILDER_PLACE} nor a board with an env.yaml")
    if not command:
        raise RuntimeError("no command after --")
    tree = state.builder(root) if place == BUILDER_PLACE else state.checkout(root, place)
    if _held_by_an_ancestor(root, place):
        _pass_through(tree, command)
    else:
        return _hold_and_run(root, place, tree, command)


def _open_place(root: Path, place: str) -> bool:
    """Whether exec takes `place`: the builder, or a board whose folder holds an `env.yaml`.

    Args:
        root: The bench's state folder.
        place: The place's name.

    Returns:
        True if exec takes it.
    """
    return place == BUILDER_PLACE or place in state.boards(root)


def _held_by_an_ancestor(root: Path, place: str) -> bool:
    """Whether `place`'s hold record names a process this one descends from.

    A missing record, or one that is not a process id, is no record.

    Args:
        root: The bench's state folder.
        place: The place's name.

    Returns:
        True if an ancestor holds it.
    """
    try:
        holder = int(state.hold_record(root, place).read_text())
    except (FileNotFoundError, ValueError):
        return False
    return holder in _ancestors()


def _ancestors() -> Iterator[int]:
    """The process ids above this process, its parent first, from `/proc/<pid>/stat`.

    Yields:
        int: One ancestor's process id.
    """
    pid = os.getppid()
    while pid > 0:
        yield pid
        try:
            stat = Path(f"/proc/{pid}/stat").read_text()
        except OSError:
            return
        pid = int(stat.rpartition(")")[2].split()[1])


def _pass_through(tree: Path, command: list[str]) -> NoReturn:
    """Replace this process with `command` in `tree`, already checked out by its holder.

    It does not return. The signals Python ignores at start-up go back to their defaults, as `Popen`
    sets them. A command that cannot be started, as when there is no such file, raises `OSError`.

    Args:
        tree: The place's tree.
        command: The command and its arguments.
    """
    os.chdir(tree)
    for name in ("SIGPIPE", "SIGXFZ", "SIGXFSZ"):
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), signal.SIG_DFL)
    os.execvp(command[0], command)


def _hold_and_run(root: Path, place: str, tree: Path, command: list[str]) -> int:
    """Fetch the caller's commit, then hold `place` and run `command` in `tree` at it.

    `STOPS` cancel until the command starts. The handlers `_run` then installs stay through the
    release, and the ones saved on entry are restored only after it.

    Args:
        root: The bench's state folder.
        place: The place's name.
        tree: The place's tree.
        command: The command and its arguments.

    Returns:
        The command's status, 128+N if signal N ended it.

    Raises:
        RuntimeError: `HEAD` does not resolve to a commit in the caller's directory, labgrid has no
            such place, or the board has no `env.yaml` once held.
        LabgridError: The hold failed before the command had a status.
    """
    saved = {each: signal.getsignal(each) for each in STOPS}
    for each in STOPS:
        signal.signal(each, _raising(Cancelled(f"{each.name} before the command started")))
    try:
        clone = state.clone(root)
        cwd = os.getcwd()
        try:
            top = bench_test.top_level(cwd)
            sha = bench_test.resolve(clone, "HEAD", top)
        except subprocess.CalledProcessError as exc:
            raise RuntimeError(f"HEAD does not resolve to a commit in {cwd}") from exc
        bench_test.make_clone(clone, host_settings(settings_path())["github_repo"])
        bench_test.fetch_from(clone, top, sha)
        if place == BUILDER_PLACE:
            _load_bench_env()
        if place not in labgrid_adapter.tags():
            raise RuntimeError(f"labgrid has no place {place}")
        waiting = functools.partial(print, f"waiting for {place}", file=sys.stderr)
        status: int | None = None
        try:
            with hold(root, place, 0, on_wait=waiting):
                if not _open_place(root, place):
                    raise RuntimeError(f"{place} has no env.yaml")
                _git_quietly(bench_test.make_worktree, clone, tree)
                _git_quietly(bench_test.checkout_commit, tree, sha)
                status = _run(tree, command)
        except LabgridError as exc:
            if status is None:
                raise
            print(f"BENCH ERROR: {place} not released, it may need --kick: {exc}", file=sys.stderr)
        assert status is not None, "a command that ran left a status"
        return status
    finally:
        for each, handler in saved.items():
            signal.signal(each, handler)


def _git_quietly(step: Callable[..., Any], *args: object) -> None:
    """Run `step(*args, output)` with git's output in a file of its own; a git failure as its line.

    Args:
        step: The git step, taking the file its output goes to last.
        *args: The step's arguments before that file.

    Raises:
        BenchFailure: Git failed; the message is `git <command>: <git's first line>`.
    """
    with tempfile.TemporaryFile() as output:
        try:
            step(*args, output)
        except subprocess.CalledProcessError as exc:
            output.seek(0)
            lines = output.read().decode(errors="replace").splitlines()
            reason = lines[0] if lines else f"exit status {exc.returncode}"
            raise BenchFailure(f"git {exc.cmd[1]}: {reason}") from exc


def _run(tree: Path, command: list[str]) -> int:
    """Run `command` in `tree` as a plain child; its status, 128+N if signal N ended it.

    `SIGTERM` and `SIGHUP` are passed on to the command, those that arrive while it is being
    started once it exists. The handlers it installs for `STOPS` stay installed when it returns,
    through the release: `_hold_and_run` restores the saved ones.

    Args:
        tree: The tree to run in.
        command: The command and its arguments.

    Returns:
        The command's status, 128+N if signal N ended it.
    """
    child: subprocess.Popen[bytes] | None = None
    early: list[int] = []

    def forward(signum: int, frame: FrameType | None) -> None:
        """Pass a signal on to the command, or hold it until the command exists.

        Args:
            signum: The signal's number.
            frame: The interrupted frame.
        """
        if child is None:
            early.append(signum)
        else:
            child.send_signal(signum)

    signal.signal(signal.SIGTERM, forward)
    signal.signal(signal.SIGHUP, forward)
    signal.signal(signal.SIGINT, _nothing)
    signal.signal(signal.SIGQUIT, _nothing)
    child = subprocess.Popen(command, cwd=tree)
    for signum in early:
        child.send_signal(signum)
    returncode = child.wait()
    return 128 - returncode if returncode < 0 else returncode


def _nothing(signum: int, frame: FrameType | None) -> None:
    """A signal handler that does nothing, leaving the signal to the command, which also got it.

    Args:
        signum: The signal's number.
        frame: The interrupted frame.
    """


class Job:
    """One job: the builder's line unless its image is kept, then its board's.

    Attributes:
        root: The bench's state folder.
        board: The board's name.
        machine: The board's `machine=` tag.
        sha: The commit to build and test.
        ref: The name the record shows for the commit.
        kind: `"test"` for a job started by hand, `"run"` for a CI job.
        pr: The PR a CI job's merge-queue entry names.
        set_name: The replay set name.
        skip_build: Test the board as it is, with no build.
        check_id: The check run a CI job completes.
        pytest_args: Arguments for the target suite.
        name: The job's labgrid name.
        folder: The board's folder under the state folder.
    """

    root: Path
    board: str
    machine: str
    sha: str
    ref: str
    kind: str
    pr: int | None
    set_name: str | None
    skip_build: bool
    check_id: int | None
    pytest_args: list[str]
    name: str
    folder: Path

    def __init__(
        self,
        root: str | Path,
        board: str,
        machine: str,
        sha: str,
        ref: str,
        kind: str,
        pr: int | None,
        set_name: str | None,
        skip_build: bool,
        check_id: int | None,
        pytest_args: list[str],
    ) -> None:
        """Bind one job to the commit it tests and the board it tests it on.

        Args:
            root: The bench's state folder.
            board: The board's name.
            machine: The board's `machine=` tag.
            sha: The commit to build and test.
            ref: The name the record shows for the commit.
            kind: `"test"` for a job started by hand, `"run"` for a CI job.
            pr: The PR a CI job's merge-queue entry names.
            set_name: The replay set name.
            skip_build: Test the board as it is, with no build.
            check_id: The check run a CI job completes.
            pytest_args: Arguments for the target suite.
        """
        self.root = Path(root)
        self.board, self.machine, self.sha, self.ref = board, machine, sha, ref
        self.kind, self.pr, self.set_name = kind, pr, set_name
        self.skip_build, self.check_id, self.pytest_args = skip_build, check_id, pytest_args
        self.name = job_name(kind, board, sha)
        self.folder = state.board(self.root, board)

    def run(self) -> None:
        """Run the job; a bench fault writes the board's `DISABLED`, stops the timer and re-raises.

        A cancelled job, a candidate's failure and a job that reached a closed board end
        normally.

        Raises:
            Exception: The bench fault that ended the run, after the board is disabled and the timer
                stopped.
        """
        os.environ["LG_USERNAME"] = self.name
        signal.signal(signal.SIGTERM, _raising(Cancelled("terminated while waiting")))
        signal.signal(
            signal.SIGALRM,
            _raising(BenchFailure(f"terminated: held its place longer than {HOLD_LIMIT // 3600}h")),
        )
        bench = BenchTest(
            state.checkout(self.root, self.board),
            self.ref,
            self.set_name,
            result_dir=self.folder / "records",
            skip_build=self.skip_build,
            kind=self.kind,
            pr=self.pr,
            sha=self.sha,
            builder=state.builder(self.root),
            clone=state.clone(self.root),
            image_dir=state.image(self.root, self.sha, self.machine),
            machine=self.machine,
            priority=PRIORITY[self.kind],
            name=self.name,
        )
        post = self._post if self.kind == "run" else None
        try:
            bench.run(
                str(self.folder / "env.yaml"),
                self.pytest_args,
                post=post,
                holding=self._holding,
                begin=self._begin,
            )
        except (Cancelled, CandidateFailure):
            return
        except Exception as exc:
            self._disable(exc)
            failure = bench_state.stop_timer(bench_state.read_run_unit())
            if failure:
                print(f"bench run: {failure}", file=sys.stderr)
            raise

    def _begin(self, log: BinaryIO) -> None:
        """Point this process's output at the record, then read `bench.env`.

        Args:
            log: The record's log file.
        """
        os.dup2(log.fileno(), 1)
        os.dup2(log.fileno(), 2)
        _load_bench_env()

    @contextmanager
    def _holding(self, phase: str) -> Generator[None]:
        """Wait in the line of the builder or the board, and hold it; at most `HOLD_LIMIT` seconds.

        A fault writes the board's `DISABLED` before the place is released, so the job behind
        this one finds the board closed; a hold record that cannot be written is the one fault
        that writes it after. While the place is held, `SIGTERM` is a bench fault; while
        the job waits, it is a cancel.

        Args:
            phase: `"builder"` or `"board"`.

        Yields:
            None: While the place is held.

        Raises:
            Cancelled: The reservation was cancelled, or the board is closed when the job gets it.
            CandidateFailure: What the body raised, as it raised it.
            Exception: Any other fault of the body, after the board is disabled.
        """
        place = BUILDER_PLACE if phase == "builder" else self.board
        with hold(self.root, place, PRIORITY[self.kind]):
            waiting = signal.signal(signal.SIGTERM, _raising(BenchFailure("terminated")))
            signal.alarm(HOLD_LIMIT)
            try:
                if phase == "board" and (reason := bench_state.closed(self.folder)):
                    raise Cancelled(reason)
                try:
                    yield
                except (CandidateFailure, Cancelled):
                    raise
                except Exception as exc:
                    self._disable(exc)
                    raise
            finally:
                signal.alarm(0)
                signal.signal(signal.SIGTERM, waiting)

    def _disable(self, exc: Exception) -> None:
        """Write the board's `DISABLED` with the fault's first line, unless it is there.

        Args:
            exc: The fault.
        """
        disabled = self.folder / "records" / bench_state.DISABLED
        disabled.parent.mkdir(parents=True, exist_ok=True)
        reason = str(exc).splitlines()[0] if str(exc) else ""
        with contextlib.suppress(FileExistsError), disabled.open("x") as marker:
            marker.write(f"{datetime.now(UTC).isoformat()}\n{reason}\n")

    def _post(self, failure: CandidateFailure | None, run_dir: Path) -> None:
        """Complete the check run with the verdict: success without a failure, else failure.

        Args:
            failure: What failed the candidate; None if it passed.
            run_dir: The run's folder, whose path under the state folder is posted.
        """
        settings = host_settings(settings_path())
        check = Check(
            settings["github_repo"],
            settings["github_app_id"],
            settings["github_private_key"],
            settings["github_check"],
            self.machine,
        )
        summary = f"boards/{self.board}/records/{run_dir.name}"
        assert self.check_id is not None, "a CI job carries the check run it completes"
        if failure is None:
            check.complete(self.check_id, "success", "PASS", summary)
        else:
            check.complete(self.check_id, "failure", str(failure).splitlines()[0], summary)


def main(argv: list[str] | None = None) -> None:
    """Run the job `argv[0]` describes: the JSON of `Job`'s arguments.

    Args:
        argv: The arguments, defaulting to `sys.argv[1:]`.
    """
    argv = sys.argv[1:] if argv is None else argv
    Job(**json.loads(argv[0])).run()


if __name__ == "__main__":
    main()
