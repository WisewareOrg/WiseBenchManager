"""Processor time, memory and disk writes per task, and processor use over time, from BitBake's buildstats."""

from pathlib import Path

NUMBERS = ("utime", "stime", "cutime", "cstime")


def task(root: Path, package: str, name: str):
    """(processor ms, peak memory KiB, bytes written) of one task, or None when it left no file."""
    path = root / package / name
    try:
        text = path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return None
    cpu = 0
    rss = 0
    written = 0
    for line in text.splitlines():
        key, _, value = line.partition(":")
        value = value.strip()
        try:
            if key in NUMBERS:
                cpu += int(value)
            elif key in ("rusage ru_maxrss", "Child rusage ru_maxrss"):
                rss = max(rss, int(value))
            elif key == "IO write_bytes":
                written = int(value)
        except ValueError:
            continue
    return cpu * 10, rss, written


def processor(root: Path):
    """[(epoch second, busy fraction)] from `reduced_proc_stat.log`; empty when the call ran nothing."""
    path = root / "reduced_proc_stat.log"
    try:
        lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return []
    out = []
    for i, line in enumerate(lines):
        if line.strip().isdigit() and i + 1 < len(lines):
            parts = lines[i + 1].split()
            try:
                out.append((int(line), float(parts[0]) + float(parts[1])))
            except (ValueError, IndexError):
                continue
    return out
