"""`bench` command line.

Argument parsing for `bench test`/`bench run`/`bench status` and their exit mapping. `test` starts a
hand run for a board, `run` without `--board` is the CI tick, and `run --board` is the run of one
commit, which both start.
"""

import argparse
import os
import signal
import sys
from pathlib import Path

from wisebench import bench_run, clone, status
from wisebench.bench_state import DISABLED
from wisebench.bench_test import BenchFailure
from wisebench.check import Check
from wisebench.config import Config, settings_path
from wisebench.labgrid_adapter import Place


def _raise_on_sigterm(signum, frame):
    """Turn `SIGTERM` into a bench failure, so the run releases what it holds.

    Args:
        signum (int): Unused.
        frame (types.FrameType | None): Unused.

    Raises:
        BenchFailure: Always.
    """
    raise BenchFailure("terminated")


def _load_bench_env():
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


def _test(args, pytest_args):
    """Start a hand run; refuse, with a BENCH ERROR line and exit 2, one that cannot run.

    Returns:
        int: 0 once the run is started.
    """
    try:
        name, sha = bench_run.start_hand_run(
            args.board,
            args.ref,
            args.source,
            set_name=args.set_name,
            skip_build=args.skip_build,
            pytest_args=pytest_args,
        )
    except (BenchFailure, OSError) as exc:
        print(f"BENCH ERROR: {exc}", file=sys.stderr)
        return 2
    print(f"started {name} {sha}")
    return 0


def _tick():
    """Run the CI tick: read the merge queue once, then post checks and start runs.

    For each CI board and each entry that does not carry the board's type's check, the check is
    posted in progress and a run is started.

    Returns:
        int: 0, or 2 with the reason on standard error; a failed tick writes nothing else.
    """
    try:
        _load_bench_env()
        config = Config.load(clone.builder_dir() / "bench.toml", settings_path())
        if config.github_check is None:
            raise BenchFailure("the settings file has no [github] table")
        boards = []
        for board in clone.accessible_boards():
            if (clone.locate(board)[1] / DISABLED).exists():
                continue
            tags = Place(board).tags()
            if tags.get("ci") == "yes":
                boards.append((board, tags["machine"]))
        if not boards:
            return 0
        entries = Check.for_machine(config, boards[0][1]).merge_queue()
        for entry in entries:
            if entry["sha"] is None:
                continue
            for board, machine in boards:
                check = Check.for_machine(config, machine)
                if Check.name_for(config, machine) in entry["checks"]:
                    continue
                check_id = check.start(entry["sha"])
                bench_run.start_run(
                    board,
                    entry["sha"],
                    entry["sha"],
                    "run",
                    set_name=None,
                    skip_build=False,
                    source=None,
                    pytest_args=[],
                    pr=entry["pr"],
                    check_id=check_id,
                )
    except Exception as exc:
        print(f"BENCH ERROR: {exc}", file=sys.stderr)
        return 2
    return 0


def _execute(args, pytest_args):
    """Execute one run, as the process `bench_run.start_run` started.

    Returns:
        int: 0 when the run ended, passed, failed or cancelled; 2 on the bench's own failure.
    """
    previous_handler = signal.signal(signal.SIGTERM, _raise_on_sigterm)
    try:
        _load_bench_env()
        bench_run.execute_run(
            args.board,
            args.sha,
            args.ref,
            args.kind,
            set_name=args.set_name,
            skip_build=args.skip_build,
            source=args.source,
            pytest_args=pytest_args,
            pr=args.pr,
            check_id=args.check_id,
        )
    except Exception as exc:
        print(f"BENCH ERROR: {exc}", file=sys.stderr)
        return 2
    finally:
        signal.signal(signal.SIGTERM, previous_handler)
    return 0


def parser():
    """The parser of `bench`: `test`, `run` (the tick, or one commit's run) and `status`.

    Returns:
        argparse.ArgumentParser: The parser; arguments after `--` are split off before it.
    """
    bench = argparse.ArgumentParser(prog="bench")
    subparsers = bench.add_subparsers(dest="command", required=True)
    test_parser = subparsers.add_parser("test")
    test_parser.add_argument("--board", required=True)
    test_parser.add_argument("ref")
    test_parser.add_argument("--set", dest="set_name", default=None)
    test_parser.add_argument("--skip-build", action="store_true")
    test_parser.add_argument("-C", dest="source", default=None)
    run_parser = subparsers.add_parser("run")
    run_parser.add_argument("--board")
    run_parser.add_argument("--sha")
    run_parser.add_argument("--ref")
    run_parser.add_argument("--kind", choices=["test", "run"])
    run_parser.add_argument("--set", dest="set_name", default=None)
    run_parser.add_argument("--skip-build", action="store_true")
    run_parser.add_argument("--source", default=None)
    run_parser.add_argument("--pr", type=int, default=None)
    run_parser.add_argument("--check-id", type=int, default=None)
    status_parser = subparsers.add_parser("status")
    status_parser.add_argument("--watch", action="store_true", required=True)
    return bench


def main(argv=None):
    """Parse arguments and run one `bench test`, `bench run`, or `bench status`.

    Args:
        argv (list[str] | None): Arguments to parse, defaulting to `sys.argv[1:]`.

    Returns:
        int: 0 started (or, for `run`, ticked), 2 a refusal, a ref that is not a commit, a name
        that is not a board, or the bench's own failure; for `status`, the watch loop's exit code.

    Raises:
        SystemExit: argparse rejected the arguments, or printed `--help`.
    """
    argv = sys.argv[1:] if argv is None else argv
    if "--" in argv:
        split = argv.index("--")
        own_args, pytest_args = argv[:split], argv[split + 1 :]
    else:
        own_args, pytest_args = argv, []

    args = parser().parse_args(own_args)

    if args.command == "status":
        return status.watch()
    if args.command == "test":
        return _test(args, pytest_args)
    if args.board:
        return _execute(args, pytest_args)
    return _tick()


if __name__ == "__main__":
    sys.exit(main())
