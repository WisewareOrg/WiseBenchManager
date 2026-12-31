"""Writes the test fixtures: a small build directory cut from a real one, with names replaced.

    python3 tests/make_fixtures.py <real build dir> <machine> <event log name> [--replace PATTERN=REPLACEMENT ...]

Each `--replace` is a regular expression and the text that replaces it, applied in the order given to every name taken
from the real build. The names to replace are the caller's to pass: none is written here. The machine name is always
replaced by the fixture's own.

The pickles in the fixture are made from mock classes in a throwaway module, never from BitBake's own, so a test can
prove the collector reads them without importing anything.
"""

import argparse
import base64
import json
import logging
import pickle
import re
import shutil
import sys
import types
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from build_records import eventlog

OUT = Path(__file__).parent / "fixtures" / "build"
MACHINE = "boardx"
BUILDNAME = "20260101000100"
LOG = "20260101000000"
REPLACE: list[tuple[re.Pattern[str], str]] = []


def parse_replacement(text: str) -> tuple[re.Pattern[str], str]:
    """Read one `PATTERN=REPLACEMENT` argument.

    Args:
        text: The argument, split at its last `=`.

    Returns:
        The compiled pattern and its replacement.

    Raises:
        argparse.ArgumentTypeError: The argument has no `=`.
    """
    pattern, sep, replacement = text.rpartition("=")
    if not sep:
        raise argparse.ArgumentTypeError(f"{text!r} is not PATTERN=REPLACEMENT")
    return re.compile(pattern), replacement


def clean(value: str) -> str:
    """The text with every replacement applied.

    Args:
        value: The text.

    Returns:
        The text, cleaned.
    """
    for pattern, text in REPLACE:
        value = pattern.sub(text, value)
    return value


def holder_class(module: str, name: str) -> type:
    """A class in a throwaway module of the given name, that mocks one of BitBake's.

    Args:
        module: The module the class claims to come from.
        name: The class name.

    Returns:
        The class.
    """
    parent = sys.modules.setdefault("bb", types.ModuleType("bb"))
    parent.__path__ = []
    mod = sys.modules[module] if module == "logging" else sys.modules.setdefault(module, types.ModuleType(module))
    if module.startswith("bb."):
        setattr(parent, module.split(".", 1)[1], mod)
    cls = type(name, (), {"__module__": module})
    setattr(mod, name, cls)
    return cls


def dump(module: str, name: str, **attrs: object) -> str:
    """A base64 pickle of one mock event.

    Args:
        module: The module the event's class claims to come from.
        name: The event's class name.
        **attrs: The event's attributes.

    Returns:
        The pickle, base64-encoded.
    """
    obj = holder_class(module, name)()
    obj.__dict__.update(attrs)
    return base64.encodebytes(pickle.dumps(obj, protocol=4)).decode()


def main(real: Path, machine: str, log_name: str) -> None:
    """Write the fixture build.

    Args:
        real: The real build directory.
        machine: The real machine name.
        log_name: The real event log's name, without its suffix.
    """
    call = eventlog.read(real / f"tmp-{machine}" / "log" / "eventlog" / f"{log_name}.json")
    ends = {}
    for t in call.tasks:
        if not t["task"].endswith("_setscene"):
            ends[f"{t['pn']}.{t['task']}"] = (t["start"], t["end"])
    chain = eventlog.chain(call, ends)
    keep = [n for n, _ in chain][-9:]
    executed = [t for t in call.tasks if not t["task"].endswith("_setscene") and f"{t['pn']}.{t['task']}" in keep]
    others = [t for t in call.tasks if not t["task"].endswith("_setscene") and f"{t['pn']}.{t['task']}" not in keep][:6]
    restored = [t for t in call.tasks if t["task"].endswith("_setscene")][:5]
    chosen = sorted(executed + others + restored, key=lambda t: t["start"])
    origin = min(t["start"] for t in chosen)
    shift = 1767225600.0 - origin  # 2026-01-01T00:00:00Z

    variables = {
        **{k: {"v": clean(v)} for k, v in call.settings.items() if k != "BUILDNAME"},
        "BUILDNAME": {"v": BUILDNAME},
        "SECRET_TOKEN": {"v": "must not be copied"},
        "HOME": {"v": "/home/ci"},
    }
    lines = [json.dumps({"allvariables": variables})]

    def emit(cls: str, **attrs: object) -> None:
        """Add one event to the log.

        Args:
            cls: The event's class, with its module.
            **attrs: The event's attributes.
        """
        module, name = cls.rsplit(".", 1)
        lines.append(json.dumps({"class": cls, "vars": dump(module, name, **attrs)}))

    emit("bb.event.BuildStarted", pid=0, msg="Building Started", _pkgs=["proj-image:do_build"], _failures=0)
    tdepends = {"proj-image.do_build": [keep[-1]]}
    for a, b in zip(keep, keep[1:], strict=False):
        tdepends[b] = [a] + [f"{o['pn']}.{o['task']}" for o in others[:2]]
    emit("bb.event.DepTreeGenerated", pid=0, _depgraph={"tdepends": tdepends, "depends": {}})
    pid = 1000
    events = []
    for t in chosen:
        pid += 1
        base = {
            "pn": clean(t["pn"]),
            "pv": t["pv"],
            "_package": clean(t["pf"]),
            "taskname": t["task"],
            "_task": t["task"],
            "pid": pid,
            "taskfile": clean(t["file"]),
            "logfile": f"/ws/work/{clean(t['pn'])}/temp/log.{t['task']}.{pid}",
        }
        events.append((t["start"] + shift, "bb.build.TaskStarted", {**base, "time": t["start"] + shift}))
        events.append((t["end"] + shift, "bb.build.TaskSucceeded", {**base, "time": t["end"] + shift}))
    for _, cls, attrs in sorted(events, key=lambda e: e[0]):
        emit(cls, **attrs)
    emit("bb.event.HeartbeatEvent", pid=0, time=str(1767225600.0))
    emit("bb.event.HeartbeatEvent", pid=0, time=str(max(e[0] for e in events) + 1))

    def record(level: int, msg: str, pid: int | None = None) -> None:
        """Add one log record to the log.

        Args:
            level: The logging level.
            msg: The message.
            pid: The pid of the task that logged it.
        """
        r = logging.LogRecord("BitBake.Main", level, "x.py", 1, msg, (), None)
        r.taskpid = pid
        pickled = base64.encodebytes(pickle.dumps(r, protocol=4)).decode()
        lines.append(json.dumps({"class": "logging.LogRecord", "vars": pickled}))

    record(logging.INFO, "Sstate summary: Wanted 40 Local 30 Mirrors 4 Missed 6 Current 100 (88% match, 99% complete)")
    record(logging.WARNING, "Host distribution has not been validated with this version of the build system.")
    record(logging.WARNING, "Host distribution has not been validated with this version of the build system.")
    qa_pid = 1001 + len(executed) - 1 if executed else None
    record(logging.WARNING, "proj-1.0-r0 do_package_qa: QA Issue: a file is in the wrong place", qa_pid)
    emit(
        "bb.event.BuildCompleted",
        pid=0,
        total=60,
        msg="Building Succeeded",
        _interrupted=0,
        _pkgs=["proj-image"],
        _failures=0,
    )

    shutil.rmtree(OUT, ignore_errors=True)
    log_dir = OUT / f"tmp-{MACHINE}" / "log" / "eventlog"
    log_dir.mkdir(parents=True)
    (log_dir / f"{LOG}.json").write_text("\n".join(lines) + "\n")
    stats = OUT / f"tmp-{MACHINE}" / "buildstats" / BUILDNAME
    for t in executed + others:
        src = real / f"tmp-{machine}" / "buildstats"
        for candidate in sorted(src.glob(f"*/{t['pf']}/{t['task']}")):
            dest = stats / clean(t["pf"])
            dest.mkdir(parents=True, exist_ok=True)
            (dest / t["task"]).write_text(clean(candidate.read_text(errors="replace")))
            break
    (stats / "reduced_proc_stat.log").write_text(
        "".join(f"{1767225600 + i}\n0.{60 + i} 0.2 0.0\n\n" for i in range(12))
    )
    print("wrote", OUT, "tasks", len(chosen), "chain", keep)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("real", type=Path, help="the real build directory")
    parser.add_argument("machine", help="the real machine name")
    parser.add_argument("log_name", help="the real event log's name, without its suffix")
    parser.add_argument(
        "--replace",
        action="append",
        default=[],
        type=parse_replacement,
        metavar="PATTERN=REPLACEMENT",
        help="a name to replace in everything taken from the real build (repeatable)",
    )
    arguments = parser.parse_args()
    REPLACE.extend(arguments.replace)
    REPLACE.append((re.compile(re.escape(arguments.machine) + r"[\w-]*"), MACHINE))
    main(arguments.real, arguments.machine, arguments.log_name)
