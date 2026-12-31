"""One BitBake call, read from its event log: tasks, their order and times, issues, cache use, settings."""

import json
import re
from collections import defaultdict
from pathlib import Path

from . import safepickle

#: The only settings taken from the environment BitBake logs. Everything else in it is dropped.
SETTINGS = (
    "MACHINE", "DISTRO", "DISTRO_VERSION", "DISTRO_CODENAME", "BUILDNAME",
    "BB_VERSION", "BB_NUMBER_THREADS", "PARALLEL_MAKE", "TUNE_PKGARCH", "TARGET_SYS",
)
TASK_STARTED = "bb.build.TaskStarted"
TASK_ENDED = {"bb.build.TaskSucceeded": 0, "bb.build.TaskFailed": 1, "bb.build.TaskFailedSilent": 1}
SSTATE = re.compile(r"Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+) Current (\d+)")
MAX_ISSUES = 200
MAX_MESSAGE = 600


class Call:
    """What one event log holds. Times are epoch seconds until `record()` makes them offsets."""

    def __init__(self, name: str):
        self.name = name
        self.settings: dict = {}
        self.targets: list = []
        self.outcome = "unfinished"
        self.depgraph: dict = {}
        self.sstate = None
        self.times: list = []
        self.started: dict = {}  # pid -> task being run
        self.tasks: list = []  # executed or restored, in end order
        self.issues: list = []
        self._seen_issue: dict = {}
        self.by_pid: dict = {}


def _text(record) -> str:
    msg = getattr(record, "msg", "")
    args = getattr(record, "args", ())
    try:
        return str(msg % args) if args else str(msg)
    except (TypeError, ValueError):
        return str(msg)


def read(path: Path) -> Call:
    call = Call(path.stem)
    with path.open("r", encoding="utf-8", errors="replace") as handle:
        for line in handle:
            try:
                item = json.loads(line)
            except ValueError:
                continue
            if "allvariables" in item:
                call.settings = _settings(item["allvariables"])
                continue
            kind = item.get("class")
            if kind == "bb.event.HeartbeatEvent" or kind == "bb.event.BuildStarted" or kind == "bb.event.BuildCompleted" or kind == "bb.event.DepTreeGenerated" or kind == "logging.LogRecord" or kind == TASK_STARTED or kind in TASK_ENDED:
                try:
                    event = safepickle.load(item["vars"])
                    _take(call, kind, event)
                except Exception:
                    continue
    return call


def _settings(variables: dict) -> dict:
    out = {}
    for name in SETTINGS:
        entry = variables.get(name)
        if isinstance(entry, dict) and "v" in entry:
            out[name] = str(entry["v"])
    return out


def _take(call: Call, kind: str, event) -> None:
    if kind == "bb.event.HeartbeatEvent":
        call.times.append(float(getattr(event, "time", 0)))
    elif kind == "bb.event.BuildStarted":
        call.targets = [str(p) for p in getattr(event, "_pkgs", [])]
    elif kind == "bb.event.BuildCompleted":
        call.outcome = "succeeded" if not getattr(event, "_failures", 0) and not getattr(event, "_interrupted", 0) else "failed"
    elif kind == "bb.event.DepTreeGenerated":
        graph = getattr(event, "_depgraph", None)
        call.depgraph = graph.get("tdepends", {}) if isinstance(graph, dict) else {}
    elif kind == "logging.LogRecord":
        _log(call, event)
    elif kind == TASK_STARTED:
        task = {
            "pn": str(event.pn), "pv": str(getattr(event, "pv", "")), "pf": str(getattr(event, "_package", "")),
            "task": str(event.taskname), "start": float(event.time), "end": None, "outcome": None, "pid": getattr(event, "pid", None),
            "file": str(getattr(event, "taskfile", "")),
        }
        call.started[task["pid"]] = task
        call.by_pid[task["pid"]] = task
        call.times.append(task["start"])
    elif kind in TASK_ENDED:
        task = call.started.pop(getattr(event, "pid", None), None)
        if task is None:
            return
        task["end"] = float(event.time)
        task["outcome"] = TASK_ENDED[kind]
        call.times.append(task["end"])
        call.tasks.append(task)


def _log(call: Call, record) -> None:
    text = _text(record)
    found = SSTATE.search(text)
    if found:
        wanted, local, mirrors, missed, current = map(int, found.groups())
        call.sstate = {"wanted": wanted, "local": local, "mirrors": mirrors, "missed": missed, "current": current}
        return
    level = str(getattr(record, "levelname", ""))
    if level not in ("WARNING", "ERROR", "CRITICAL"):
        return
    key = (level, text)
    if key in call._seen_issue:
        call._seen_issue[key]["count"] += 1
        return
    if len(call.issues) >= MAX_ISSUES:
        return
    issue = {"level": level, "message": text[:MAX_MESSAGE], "count": 1, "pid": getattr(record, "taskpid", None) or None}
    call._seen_issue[key] = issue
    call.issues.append(issue)


def chain(call: Call, ends: dict, limit: int = 500) -> list:
    """The longest chain: from the target, each time to the dependency that ended last."""
    node = None
    for target in call.targets:
        recipe, _, task = target.partition(":")
        node = f"{recipe}.{task or 'do_build'}"
        break
    out = []
    while node and len(out) < limit:
        deps = [d for d in call.depgraph.get(node, []) if d in ends]
        entry = ends.get(node)
        if entry:
            out.append((node, entry))
        if not deps:
            break
        node = max(deps, key=lambda d: ends[d][1])
    out.reverse()
    return out


def layer_of(recipe_file: str) -> str:
    """The layer a recipe file belongs to: the directory above its first `recipes*` directory (a Yocto layout convention)."""
    parts = [p for p in recipe_file.split("/") if p and p != ".."]
    for index, part in enumerate(parts):
        if part.startswith("recipes") and index > 0:
            return parts[index - 1]
    return ""
