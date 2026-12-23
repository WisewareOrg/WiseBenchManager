"""`bench` command line.

Argument parsing for `bench test`/`bench run`/`bench exec`/`bench status` and their exit mapping.
"""

import argparse
import subprocess
import sys

from wisebench.lab import bench_run
from wisebench.lab.config import state_folder
from wisebench.tui import status


def build_parser() -> argparse.ArgumentParser:
    """The `bench` command line's argparse parser.

    Returns:
        argparse.ArgumentParser: The parser, with one subparser per subcommand.
    """
    parser = argparse.ArgumentParser(prog="bench")
    subparsers = parser.add_subparsers(dest="command", required=True)
    test_parser = subparsers.add_parser("test")
    test_parser.add_argument("ref")
    test_parser.add_argument("--board", required=True)
    test_parser.add_argument("--set", dest="set_name", default=None)
    test_parser.add_argument("--skip-build", action="store_true")
    test_parser.add_argument("-C", dest="source", default=None)
    subparsers.add_parser("run")
    exec_parser = subparsers.add_parser("exec")
    exec_parser.add_argument("place")
    status_parser = subparsers.add_parser("status")
    status_parser.add_argument("--watch", action="store_true", required=True)
    return parser


def main(argv: list[str] | None = None) -> int:
    """Parse arguments and run one `bench test`, `bench run`, `bench exec` or `bench status`.

    Args:
        argv: Arguments to parse, defaulting to `sys.argv[1:]`.

    Returns:
        int: 0 a job started (or, for `run`, the tick finished), 2 a ref that is not a commit, a
        board that is closed, a state folder that is not usable, or the bench's own failure; for
        `exec`, the command's status (128+N if signal N ended it), or 2 if exec ended before the
        command started; for `status`, the watch loop's exit code.
        Argparse exits through `SystemExit` for arguments it rejects, or for `--help`.
    """
    argv = sys.argv[1:] if argv is None else argv
    if "--" in argv:
        split = argv.index("--")
        own_args, after_dashes = argv[:split], argv[split + 1 :]
    else:
        own_args, after_dashes = argv, []

    args = build_parser().parse_args(own_args)

    try:
        root = state_folder()
    except ValueError as exc:
        print(f"BENCH ERROR: {exc}", file=sys.stderr)
        return 2
    if args.command == "status":
        return status.watch(root)
    if args.command == "exec":
        try:
            return bench_run.exec_command(root, args.place, after_dashes)
        except Exception as exc:
            print(f"BENCH ERROR: {exc}", file=sys.stderr)
            return 2

    try:
        if args.command == "run":
            bench_run.tick(root)
            return 0
        name, sha = bench_run.start_by_hand(
            root,
            args.board,
            args.ref,
            source=args.source,
            set_name=args.set_name,
            skip_build=args.skip_build,
            pytest_args=after_dashes,
        )
    except subprocess.CalledProcessError:
        print(f"BENCH ERROR: {args.ref} does not resolve to a commit", file=sys.stderr)
        return 2
    except Exception as exc:
        print(f"BENCH ERROR: {exc}", file=sys.stderr)
        return 2
    print(f"started {name} {sha}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
