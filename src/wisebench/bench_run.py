"""A run: one commit tested on one board, waiting in labgrid's lines for the builder then the board.

`start_run` starts a run as a detached process of its own; `execute_run` is what that process does.
"""

import os
import re
import subprocess
import sys
from datetime import UTC, datetime

from wisebench import clone, git_adapter
from wisebench.bench_state import DISABLED
from wisebench.bench_test import BenchTest
from wisebench.check import Check
from wisebench.config import Config, load_bench_env, settings_path
from wisebench.errors import BenchFailure, CandidateFailure
from wisebench.labgrid_adapter import Cancelled, Place

# The labgrid priority of a run, by kind; labgrid's default 0 is an interactive caller's.
PRIORITY = {"test": -1, "run": -2}
NAME = {"test": "hand", "run": "ci"}
KIND = {name: kind for kind, name in NAME.items()}
_RUN_NAME = re.compile(r"(hand|ci)-.+-([0-9a-f]{7})-\d+")


def run_name(kind, board, sha, pid):
    """The run's labgrid name: `hand-<board>-<sha7>-<pid>` or `ci-<board>-<sha7>-<pid>`."""
    return f"{NAME[kind]}-{board}-{sha[:7]}-{pid}"


def parse_run_name(name):
    """Read a run's labgrid name back.

    Args:
        name (str): A labgrid holder or waiter name.

    Returns:
        tuple[str, str] | None: The run's kind (`"test"` or `"run"`) and its sha7; None for a name
        that is not a run's.
    """
    found = _RUN_NAME.fullmatch(name)
    if found is None:
        return None
    return KIND[found[1]], found[2]


def start_run(board, sha, ref, kind, *, set_name, skip_build, source, pytest_args, pr, check_id):
    """Start `python -m wisebench.cli run --board ...` detached, in a session of its own.

    Args:
        board (str): The board's name.
        sha (str): The commit to test.
        ref (str): The name the record shows.
        kind (str): `"test"` for a run by hand, `"run"` for a CI run.
        set_name (str | None): The replay set name.
        skip_build (bool): Whether the run skips the build.
        source (str | None): A directory to fetch `sha` from.
        pytest_args (list[str]): Arguments for the target suite.
        pr (int | None): The merge-queue entry's PR.
        check_id (int | None): The check run the run completes with its verdict.

    Returns:
        str: The run's labgrid name.

    Raises:
        OSError: The process could not be started.
    """
    command = [sys.executable, "-m", "wisebench.cli", "run", "--board", board, "--sha", sha]
    command += ["--ref", ref, "--kind", kind]
    for flag, value in (
        ("--set", set_name),
        ("--source", source),
        ("--pr", pr),
        ("--check-id", check_id),
    ):
        if value is not None:
            command += [flag, str(value)]
    if skip_build:
        command.append("--skip-build")
    if pytest_args:
        command += ["--", *pytest_args]
    process = subprocess.Popen(
        command,
        start_new_session=True,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    return run_name(kind, board, sha, process.pid)


def start_hand_run(board, ref, source, *, set_name=None, skip_build=False, pytest_args=()):
    """Resolve `ref`, refuse a board that cannot run, and start a hand run for it.

    Args:
        board (str): The board's name.
        ref (str): The ref to test.
        source (str | None): A directory to resolve and fetch `ref` in.
        set_name (str | None): The replay set name.
        skip_build (bool): Whether the run skips the build.
        pytest_args (Sequence[str]): Arguments for the target suite.

    Returns:
        tuple[str, str]: The run's labgrid name and the commit.

    Raises:
        BenchFailure: The board does not exist, has no `env.yaml`, is disabled, or `ref` does not
            resolve to a commit.
        OSError: The run's process could not be started.
    """
    try:
        _, records = clone.locate(board)
        env = clone.env_path(board)
    except ValueError as exc:
        raise BenchFailure(str(exc)) from exc
    if not env.is_file():
        raise BenchFailure(f"no access to {board}: its env.yaml is absent")
    if (records / DISABLED).exists():
        raise BenchFailure(f"{board} is disabled, see {records / DISABLED}")
    try:
        sha = git_adapter.resolve(ref, source)
    except subprocess.CalledProcessError as exc:
        raise BenchFailure(f"{ref} does not resolve to a commit") from exc
    name = start_run(
        board,
        sha,
        ref,
        "test",
        set_name=set_name,
        skip_build=skip_build,
        source=source,
        pytest_args=list(pytest_args),
        pr=None,
        check_id=None,
    )
    return name, sha


def execute_run(board, sha, ref, kind, *, set_name, skip_build, source, pytest_args, pr, check_id):
    """Wait for the builder and build, then wait for the board and test; write the record.

    Runs under the run's labgrid name as `LG_USERNAME`. A run whose image exists, or that skips
    the build, never waits for the builder. A run whose reservation is cancelled from outside ends
    with its run folder removed and nothing else written. A bench fault in any step writes the
    board's `DISABLED`, then is raised.

    Args:
        board (str): The board's name.
        sha (str): The commit to test.
        ref (str): The name the record shows.
        kind (str): `"test"` (by hand) or `"run"` (CI); a CI run completes check `check_id`.
        set_name (str | None): The replay set name.
        skip_build (bool): Whether to skip the build.
        source (str | None): A directory to fetch `sha` from.
        pytest_args (list[str]): Arguments for the target suite.
        pr (int | None): The merge-queue entry's PR, for the record.
        check_id (int | None): The check run to complete.

    Raises:
        Exception: A failure that is the bench's own, after `DISABLED` is written.
    """
    checkout, records = clone.locate(board)
    name = run_name(kind, board, sha, os.getpid())
    os.environ["LG_USERNAME"] = name
    priority = PRIORITY[kind]
    try:
        load_bench_env()
        tags = Place(board).tags()
        if "machine" not in tags:
            raise BenchFailure(f"place {board} has no machine tag")
        machine = tags["machine"]
        image_dir = clone.images_dir() / sha / machine
        run = BenchTest(
            checkout,
            ref,
            set_name,
            result_dir=records,
            sha=sha,
            builder=clone.builder_dir(),
            skip_build=skip_build,
            kind=kind,
            name=name,
            pr=pr,
            machine=machine,
            priority=priority,
            source=source,
        )
        run.begin()
        os.dup2(run.log.fileno(), 1)
        os.dup2(run.log.fileno(), 2)
        post = None
        if check_id is not None:

            def check():
                """The check run's `Check`, made when its verdict is posted."""
                config = Config.load(checkout / "bench.toml", settings_path())
                return Check.for_machine(config, machine)

            def post(failure, run_dir):
                """Complete the check with the verdict: PASS, or the failure's first line."""
                summary = str(run_dir.relative_to(clone.root()))
                if failure is None:
                    check().complete(check_id, "success", "PASS", summary)
                else:
                    check().complete(check_id, "failure", str(failure).splitlines()[0], summary)

        try:
            if skip_build:
                run.skip_build_stages("--skip-build")
            elif image_dir.is_dir():
                run.skip_build_stages("image exists")
            else:
                with Place("build").hold(priority):
                    if image_dir.is_dir():
                        run.skip_build_stages("image exists")
                    else:
                        run.build_stages(image_dir.with_name(f"{machine}.partial"), post)
            with Place(board).hold(priority):
                run.board_stages(str(clone.env_path(board)), image_dir, pytest_args, post)
        except Cancelled:
            run.discard()
            if check_id is not None:
                check().complete(check_id, "cancelled", "cancelled", os.environ["LG_USERNAME"])
        except CandidateFailure:
            pass
    except Exception as exc:
        reason = str(exc).splitlines()[0] if str(exc) else ""
        (records / DISABLED).parent.mkdir(parents=True, exist_ok=True)
        (records / DISABLED).write_text(f"{datetime.now(UTC).isoformat()}\n{reason}\n")
        raise
