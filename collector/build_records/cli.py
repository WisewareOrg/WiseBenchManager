"""`build-records begin` once before the first BitBake call, `build-records collect` after each call and at the end.

A fault here never fails a build: the command always exits 0 and notes what went wrong in the record and on stderr.
"""

import argparse
import sys
import time
import traceback
from pathlib import Path

from . import record


def _logs(build_dir: Path, machine: str) -> list[Path]:
    """The event logs of a machine's build, oldest name first.

    Args:
        build_dir: The BitBake build directory.
        machine: The machine name.

    Returns:
        The paths of the event logs.
    """
    return sorted((build_dir / f"tmp-{machine}" / "log" / "eventlog").glob("*.json"))


def main(argv: list[str] | None = None) -> int:
    """Run `begin` or `collect`.

    Args:
        argv: Arguments to parse, defaulting to `sys.argv[1:]`.

    Returns:
        Always 0: a fault is noted in the record and on stderr, never as a failed build.
    """
    parser = argparse.ArgumentParser(prog="build-records", description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("begin", "collect"):
        p = sub.add_parser(name)
        p.add_argument(
            "--build-dir", required=True, type=Path, help="the BitBake build directory (holds tmp-<machine>/)"
        )
        p.add_argument("--machine", required=True)
        p.add_argument("--out", required=True, type=Path, help="the record to write, e.g. records/build-<machine>.json")
        p.add_argument("--strict", action="store_true", help="raise instead of noting the fault (for tests)")
    collect = sub.choices["collect"]
    collect.add_argument("--history", type=Path, help="buildhistory directory (default: <build-dir>/buildhistory)")
    collect.add_argument("--job")
    collect.add_argument("--number", type=int)
    collect.add_argument("--commit")
    collect.add_argument(
        "--image", type=Path, help="the image file the build made; its name, size and sha256 are recorded"
    )
    collect.add_argument("--final", action="store_true", help="the build is over; say how it ended with --result")
    collect.add_argument("--result", choices=("passed", "failed"))
    args = parser.parse_args(argv)

    try:
        data = record.load(args.out) or record.fresh(args.machine)
    except Exception:
        data = record.fresh(args.machine)
    try:
        if args.command == "begin":
            data["collector"]["baseline"] = [p.stem for p in _logs(args.build_dir, args.machine)]
        else:
            _collect(args, data)
    except Exception:
        if args.strict:
            raise
        data["collector"]["errors"].append(traceback.format_exc(limit=3)[-1500:])
        print("build-records: " + data["collector"]["errors"][-1], file=sys.stderr)
    try:
        data["collector"]["updated"] = int(time.time())
        record.write(args.out, data)
    except Exception:
        if args.strict:
            raise
        print("build-records: could not write the record", file=sys.stderr)
    return 0


def _collect(args: argparse.Namespace, data: dict) -> None:
    """Add the calls not yet recorded, and the final result, to the record.

    Args:
        args: The parsed `collect` arguments.
        data: The record, changed in place.
    """
    history = args.history or args.build_dir / "buildhistory"
    for key in ("job", "number", "commit"):
        if getattr(args, key) is not None:
            data[key] = getattr(args, key)
    known = {c["id"] for c in data["calls"]} | set(data["collector"]["baseline"])
    fresh_logs = [p for p in _logs(args.build_dir, args.machine) if p.stem not in known]
    for path in fresh_logs:
        try:
            data["calls"].append(record.call_record(path, args.build_dir, args.machine, history))
        except Exception as error:
            if args.strict:
                raise
            data["collector"]["errors"].append(f"{path.name}: {error!r}"[:500])
    if args.image and args.image.is_file():
        data["image"] = {
            "name": args.image.name,
            "size": args.image.stat().st_size,
            "sha256": record.sha256(args.image),
        }
    if args.final:
        data["finished"] = True
        data["result"] = args.result


if __name__ == "__main__":
    sys.exit(main())
