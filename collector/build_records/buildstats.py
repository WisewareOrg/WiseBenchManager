"""Processor time, memory and disk writes per task, and processor use over time, from BitBake's buildstats."""

from pathlib import Path

NUMBERS = ("utime", "stime", "cutime", "cstime")


def task(root: Path, package: str, name: str) -> tuple[int, int, int] | None:
    """The processor time, peak memory and disk writes of one task.

    Args:
        root: The buildstats directory of the call.
        package: The package directory name.
        name: The task name.

    Returns:
        (processor ms, peak memory KiB, bytes written), or None when the task left no file.
    """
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


def processor(root: Path) -> list[tuple[int, float]]:
    """The processor use over time from `reduced_proc_stat.log`.

    Args:
        root: The buildstats directory of the call.

    Returns:
        (epoch second, busy fraction) pairs; empty when the call ran nothing.
    """
    path = root / "reduced_proc_stat.log"
    try:
        lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return []
    out: list[tuple[int, float]] = []
    for i, line in enumerate(lines):
        if line.strip().isdigit() and i + 1 < len(lines):
            parts = lines[i + 1].split()
            try:
                out.append((int(line), float(parts[0]) + float(parts[1])))
            except (ValueError, IndexError):
                continue
    return out
