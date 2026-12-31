"""Assembles the record of a build from the calls BitBake made for it."""

import hashlib
import json
import os
import tempfile
import time
from pathlib import Path

from . import SCHEMA, buildhistory, buildstats, eventlog

BUCKET = 5  # seconds
TASK_COLUMNS = ["recipe", "version", "task", "start_ms", "end_ms", "outcome", "cpu_ms", "rss_kib", "written_bytes"]
RECORD_VERSION = 1


def _ms(t: float, origin: float) -> int:
    """Milliseconds from an origin.

    Args:
        t: A time, in epoch seconds.
        origin: The origin, in epoch seconds.

    Returns:
        The offset in milliseconds.
    """
    return int(round((t - origin) * 1000))


def call_record(path: Path, build_dir: Path, machine: str, history: Path, snapshot_history: bool = True) -> dict:
    """The record of one BitBake call, read from its event log, buildstats and buildhistory.

    Args:
        path: The call's event log.
        build_dir: The BitBake build directory.
        machine: The machine name.
        history: The buildhistory directory.
        snapshot_history: Whether to take the image and layers from buildhistory.

    Returns:
        The call's entry for `calls[]`.
    """
    call = eventlog.read(path)
    started = min(call.times) if call.times else None
    ended = max(call.times) if call.times else None
    origin = started or 0.0
    buildname = call.settings.get("BUILDNAME", "")
    stats = build_dir / f"tmp-{machine}" / "buildstats" / buildname if buildname else None

    ends: dict[str, tuple[float, float]] = {}
    rows = []
    restored: dict[str, int] = {}
    for task in call.tasks:
        name = task["task"]
        if name.endswith("_setscene"):
            if task["outcome"] == 0:
                restored[task["pn"]] = restored.get(task["pn"], 0) + 1
                ends.setdefault(f"{task['pn']}.{name[: -len('_setscene')]}", (task["start"], task["end"]))
            continue
        ends[f"{task['pn']}.{name}"] = (task["start"], task["end"])
        measured = buildstats.task(stats, task["pf"], name) if stats else None
        cpu, rss, written = measured if measured else (None, None, None)
        rows.append(
            [
                task["pn"],
                task["pv"],
                name.removeprefix("do_"),
                _ms(task["start"], origin),
                _ms(task["end"], origin),
                task["outcome"],
                cpu,
                rss,
                written,
            ]
        )
    rows.sort(key=lambda r: r[3])

    steps = eventlog.chain(call, ends)
    chain = [
        [node.partition(".")[0], node.partition(".")[2].removeprefix("do_"), _ms(s, origin), _ms(e, origin)]
        for node, (s, e) in steps
    ]

    layers_of: dict[str, str] = {}
    for task in call.tasks:
        layer = eventlog.layer_of(task["file"])
        if layer:
            layers_of.setdefault(task["pn"], layer)

    by_pid = {t["pid"]: t for t in call.tasks}
    issues = []
    for issue in call.issues:
        task = by_pid.get(issue.pop("pid"))
        issue["recipe"] = task["pn"] if task else None
        issue["task"] = task["task"].removeprefix("do_") if task else None
        issues.append(issue)

    load = None
    if started is not None and ended is not None and ended > started:
        buckets = int((ended - started) // BUCKET) + 1
        tasks_at_once = [0.0] * buckets
        for task in call.tasks:
            first = int((task["start"] - started) // BUCKET)
            last = min(buckets - 1, int((task["end"] - started) // BUCKET))
            for b in range(first, last + 1):
                lo, hi = started + b * BUCKET, started + (b + 1) * BUCKET
                tasks_at_once[b] += max(0.0, min(hi, task["end"]) - max(lo, task["start"])) / BUCKET
        cpu = [[0.0, 0] for _ in range(buckets)]
        samples = buildstats.processor(stats) if stats else []
        for second, busy in samples:
            b = int((second - started) // BUCKET)
            if 0 <= b < buckets:
                cpu[b][0] += busy
                cpu[b][1] += 1
        load = {
            "bucket_s": BUCKET,
            "tasks": [round(x, 2) for x in tasks_at_once],
            "processor": [round(s / n, 3) if n else None for s, n in cpu],
        }

    record = {
        "id": call.name,
        "targets": call.targets,
        "outcome": call.outcome,
        "settings": call.settings,
        "started_ms": int(started * 1000) if started else None,
        "duration_ms": _ms(ended, origin) if ended else 0,
        "recipe_layers": layers_of,
        "sstate": call.sstate,
        "task_columns": TASK_COLUMNS,
        "tasks": rows,
        "restored": restored,
        "chain": chain,
        "load": load,
        "issues": issues,
        "image": None,
        "layers": None,
        "history": "not taken",
    }
    target = next((t.partition(":")[0] for t in call.targets), "")
    image_root = history / "images" / machine.replace("-", "_")
    where = next(iter(sorted(image_root.glob(f"*/{target}"))), None) if target and snapshot_history else None
    if where is not None and buildname:
        if buildhistory.current_for(history, str(where.relative_to(history)), buildname):
            record["image"] = buildhistory.image(history, machine, target)
            record["layers"] = (
                buildhistory.layers(history) if buildhistory.current_for(history, "metadata-revs", buildname) else None
            )
            record["history"] = "taken"
        else:
            record["history"] = "overwritten by a later call"
    elif snapshot_history:
        record["history"] = "this call made no image"
    return record


def sha256(path: Path) -> str:
    """The SHA-256 of a file.

    Args:
        path: The file.

    Returns:
        The digest in hex.
    """
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for block in iter(lambda: handle.read(1 << 20), b""):
            digest.update(block)
    return digest.hexdigest()


def write(path: Path, record: dict) -> None:
    """Write the record atomically, creating its folder.

    Args:
        path: The record file.
        record: The record.
    """
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp = tempfile.mkstemp(dir=path.parent, prefix=path.name, suffix=".tmp")
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        json.dump(record, handle, separators=(",", ":"))
    os.replace(tmp, path)


def load(path: Path) -> dict:
    """Read a record written by this schema.

    Args:
        path: The record file.

    Returns:
        The record, or an empty dict when the file is missing, unreadable or of another schema.
    """
    try:
        record = json.loads(path.read_text(encoding="utf-8"))
        if record.get("schema") == SCHEMA:
            return record
    except (OSError, ValueError):
        pass
    return {}


def fresh(machine: str) -> dict:
    """An empty record.

    Args:
        machine: The machine name.

    Returns:
        A record with no calls.
    """
    return {
        "schema": SCHEMA,
        "machine": machine,
        "job": None,
        "number": None,
        "commit": None,
        "finished": False,
        "result": None,
        "image": None,
        "calls": [],
        "collector": {"version": RECORD_VERSION, "baseline": [], "errors": [], "updated": int(time.time())},
    }
