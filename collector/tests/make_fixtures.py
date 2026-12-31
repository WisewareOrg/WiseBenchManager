"""Writes the test fixtures: a small build directory cut from a real one, with names replaced.

    python3 tests/make_fixtures.py <real build dir> <machine> <event log name>

The pickles in the fixture are made from stand-in classes in a throwaway module, never from BitBake's own, so a test can
prove the collector reads them without importing anything.
"""

import base64
import json
import pickle
import re
import shutil
import sys
import types
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from build_records import eventlog  # noqa: E402

OUT = Path(__file__).parent / "fixtures" / "build"
MACHINE = "boardx"
BUILDNAME = "20260101000100"
LOG = "20260101000000"
REPLACE = [(re.compile(r"/builder/agent/workspace/\w+"), "/ws"), (re.compile(r"wisekiosk|kiosk"), "proj"), (re.compile(r"raspberrypi[\w-]*"), MACHINE)]


def clean(value):
    if isinstance(value, str):
        for pattern, text in REPLACE:
            value = pattern.sub(text, value)
        return value
    if isinstance(value, list):
        return [clean(v) for v in value]
    if isinstance(value, dict):
        return {clean(k): clean(v) for k, v in value.items()}
    return value


def holder_class(module: str, name: str):
    parent = sys.modules.setdefault("bb", types.ModuleType("bb"))
    parent.__path__ = []
    mod = sys.modules.setdefault(module, types.ModuleType(module)) if module != "logging" else sys.modules[module]
    if module.startswith("bb."):
        setattr(parent, module.split(".", 1)[1], mod)
    cls = type(name, (), {"__module__": module})
    setattr(mod, name, cls)
    return cls


def dump(module: str, name: str, **attrs) -> str:
    obj = holder_class(module, name)()
    obj.__dict__.update(attrs)
    return base64.encodebytes(pickle.dumps(obj, protocol=4)).decode()


def main(real: Path, machine: str, log_name: str) -> None:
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

    lines = [json.dumps({"allvariables": {
        **{k: {"v": clean(v)} for k, v in call.settings.items() if k != "BUILDNAME"},
        "BUILDNAME": {"v": BUILDNAME}, "SECRET_TOKEN": {"v": "must not be copied"}, "HOME": {"v": "/home/ci"}}})]
    emit = lambda cls, **a: lines.append(json.dumps({"class": cls, "vars": dump(cls.rsplit(".", 1)[0], cls.rsplit(".", 1)[1], **a)}))  # noqa: E731
    emit("bb.event.BuildStarted", pid=0, msg="Building Started", _pkgs=["proj-image:do_build"], _failures=0)
    tdepends = {"proj-image.do_build": [keep[-1]]}
    for a, b in zip(keep, keep[1:]):
        tdepends[b] = [a] + [f"{o['pn']}.{o['task']}" for o in others[:2]]
    emit("bb.event.DepTreeGenerated", pid=0, _depgraph={"tdepends": tdepends, "depends": {}})
    pid = 1000
    events = []
    for t in chosen:
        pid += 1
        base = dict(pn=clean(t["pn"]), pv=t["pv"], _package=clean(t["pf"]), taskname=t["task"], _task=t["task"], pid=pid, taskfile=clean(t["file"]), logfile=f"/ws/work/{clean(t['pn'])}/temp/log.{t['task']}.{pid}")
        events.append((t["start"] + shift, "bb.build.TaskStarted", {**base, "time": t["start"] + shift}))
        events.append((t["end"] + shift, "bb.build.TaskSucceeded", {**base, "time": t["end"] + shift}))
    for _, cls, attrs in sorted(events, key=lambda e: e[0]):
        emit(cls, **attrs)
    emit("bb.event.HeartbeatEvent", pid=0, time=str(1767225600.0))
    emit("bb.event.HeartbeatEvent", pid=0, time=str(max(e[0] for e in events) + 1))
    import logging

    def record(level, msg, pid=None):
        r = logging.LogRecord("BitBake.Main", level, "x.py", 1, msg, (), None)
        r.taskpid = pid
        lines.append(json.dumps({"class": "logging.LogRecord", "vars": base64.encodebytes(pickle.dumps(r, protocol=4)).decode()}))
    record(logging.INFO, "Sstate summary: Wanted 40 Local 30 Mirrors 4 Missed 6 Current 100 (88% match, 99% complete)")
    record(logging.WARNING, "Host distribution has not been validated with this version of the build system.")
    record(logging.WARNING, "Host distribution has not been validated with this version of the build system.")
    record(logging.WARNING, "proj-1.0-r0 do_package_qa: QA Issue: a file is in the wrong place", 1001 + len(executed) - 1 if executed else None)
    emit("bb.event.BuildCompleted", pid=0, total=60, msg="Building Succeeded", _interrupted=0, _pkgs=["proj-image"], _failures=0)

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
    (stats / "reduced_proc_stat.log").write_text("".join(f"{1767225600 + i}\n0.{60 + i} 0.2 0.0\n\n" for i in range(12)))
    print("wrote", OUT, "tasks", len(chosen), "chain", keep)


if __name__ == "__main__":
    main(Path(sys.argv[1]), sys.argv[2], sys.argv[3])
