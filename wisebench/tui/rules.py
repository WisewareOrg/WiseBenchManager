"""The watch view's rules: which run, stage, test and queue entry the operator sees.

Plain values in and out; `view` words them.
"""

import re
from collections import Counter
from datetime import datetime
from typing import NamedTuple

from wisebench.lab.bench_state import DASH, Bench
from wisebench.tui.runlog import Run, Section, Stage

_RUN_PROMPT = re.compile(r":run\s+(.*)")


class Seen(NamedTuple):
    """One read of the disk.

    Attributes:
        runs: Every run, newest first.
        bench: The bench's state.
        now: When it was read, while a run is live; nothing else shows the time.
        directory_name: The records directory's name.
    """

    runs: list
    bench: Bench
    now: datetime | None
    directory_name: str

    @property
    def newest(self) -> Run | None:
        """Run | None: The newest run."""
        return self.runs[0] if self.runs else None

    @property
    def running(self) -> Run | None:
        """Run | None: The run the bench is executing."""
        return self.newest if self.bench.live else None


NOTHING = Seen([], Bench(False, DASH), None, "")


class Waiting(NamedTuple):
    """One row of the queue.

    Attributes:
        key: `running`, or a waiting job's reservation token.
        by_hand: It was started by hand.
        label: What it runs; blank for a waiting job, whose reservation carries no ref.
        sha: Its commit's sha7; blank for a reservation that names none.
        added: When the job was reserved.
        stage: The running run's open stage.
    """

    key: str
    by_hand: bool
    label: str
    sha: str
    added: datetime | None = None
    stage: str = ""


def queue(seen: Seen, entries: list[dict]) -> list[Waiting]:
    """The queue: the running run, then the jobs waiting in labgrid's line.

    Args:
        seen: The read: the running run, if any.
        entries: `BenchIO.jobs()`.

    Returns:
        list[Waiting]: The rows.
    """
    rows, run = [], seen.running
    if run:
        opened = next((s.name for s in run.stages if s.state == "open"), "")
        rows.append(Waiting("running", run.kind == "test", what(run), sha(run)[:7], None, opened))
    for entry in entries:
        added = datetime.fromisoformat(entry["added"])
        rows.append(Waiting(entry["token"], entry["kind"] == "test", "", entry["sha"], added))
    return rows


def what(run: Run) -> str:
    """What a run tested: `PR #n`, else its ref.

    Args:
        run: The run.

    Returns:
        str: The label.
    """
    return f"PR #{run.pr}" if run.pr is not None else run.ref or ""


def sha(run: Run) -> str:
    """The commit the run checked out; blank before it has.

    Args:
        run: The run.

    Returns:
        str: The sha.
    """
    return next((s.sha for s in run.stages if s.name == "checkout"), None) or ""


def auto_stage(run: Run, newest: bool, bench: Bench) -> Stage | None:
    """The stage shown when the operator has not chosen one; None is the run's summary.

    The open stage of the newest run while the bench runs it; the summary of the newest run while
    the bench is idle; else the first stage that failed, errored or was left open.

    Args:
        run: The run shown.
        newest: It is the newest run.
        bench: The bench's state.

    Returns:
        Stage | None: The stage, or None for the summary.
    """
    if newest and bench.live:
        return next((s for s in run.stages if s.state == "open"), None)
    if newest:
        return None
    return next((s for s in run.stages if s.state in ("failed", "error", "open")), None)


def counts(stage: Stage) -> Counter[str]:
    """A suite's test counts.

    Args:
        stage: The suite stage.

    Returns:
        Counter: How many of its tests have each outcome.
    """
    return Counter(s.outcome for s in stage.sections if s.kind == "test")


def typed_run(text: str) -> tuple[str | None, str] | None:
    """The directory and the ref typed after `:run `.

    Args:
        text: The command line's text.

    Returns:
        tuple[str | None, str] | None: The directory (no spaces in it) after `-C` and the ref, with
        None as the directory when the ref is not `-C <dir> <ref>`; None when the text is not
        `:run <ref>`.
    """
    found = _RUN_PROMPT.fullmatch(text)
    ref = found.group(1).strip() if found else ""
    if not ref:
        return None
    with_directory = re.fullmatch(r"-C\s+(\S+)\s+(\S.*)", ref)
    if with_directory:
        directory, target = with_directory.groups()
        return directory, target
    return None, ref


def outline(stage: Stage) -> list[tuple[Section, datetime | None]]:
    """A suite's sections as its tree shows them, with when each ended.

    A suite's own output, when it has any, comes first, as a section that failed when the stage
    errored; a section ends when the next started one starts, the last when the stage does.

    Args:
        stage: The suite.

    Returns:
        list[tuple[Section, datetime | None]]: Each section and its end.
    """
    rows, end = [], stage.ended
    for section in reversed(stage.sections):
        rows.append((section, end))
        end = section.started or end
    if stage.lines:
        outcome = "failed" if stage.state == "error" else "passed"
        key = (stage.name, "output", "", 0)
        output = Section(key, "output", "output", outcome, None, stage.lines, ())
        rows.append((output, None))
    return rows[::-1]


def landing(sections: list[Section]) -> int:
    """Where a suite's cursor lands: its first failed section, else its open one, else its first.

    Args:
        sections: The suite's sections as `outline` gives them.

    Returns:
        int: The place.
    """
    rank = {"failed": 0, "open": 1}
    return min(range(len(sections)), key=lambda i: rank.get(sections[i].outcome, 2))
