"""The watch view's words: the text and style of the runs, the bench and the queue.

Nothing here draws; `run_view`, `queue_view` and `history_view` put these words in Textual's
widgets.
"""

import re
from datetime import datetime
from typing import Any

from rich.style import Style
from rich.text import Text

from wisebench.lab.bench_state import DASH, Bench
from wisebench.tui import palette, rules
from wisebench.tui.rules import Seen, Waiting
from wisebench.tui.runlog import KAS_STAMP, Run, Section, Stage

_LOG_PREFIX = re.compile(KAS_STAMP + r"[A-Z]+\s+- ")
_RESULTS = {
    "passed": ("passed", "passed"),
    "failed": ("failed", "failed"),
    "error": ("bench error", "failed"),
    None: ("no result", "dim"),
}


def shown_line(line: str) -> str:
    """A stage's own output line as shown: kas's `<stamp> - LEVEL - ` prefix dropped.

    Args:
        line: The line as the log holds it.

    Returns:
        The line without the prefix.
    """
    return _LOG_PREFIX.sub("", line, count=1)


def display_name(name: str) -> str:
    """A stage name as shown: `host_suite` reads `host suite`.

    Args:
        name: The stage name.

    Returns:
        The name with spaces for underscores.
    """
    return name.replace("_", " ")


def clock(moment: datetime) -> str:
    """`HH:MM:SS` in local time.

    Args:
        moment: An aware time.

    Returns:
        The local wall-clock time.
    """
    return moment.astimezone().strftime("%H:%M:%S")


def took(started: datetime, ended: datetime | None, running: bool, now: datetime | None) -> str:
    """How long something took as `MmSSs`: start to end, start to now while running, else a dash.

    Args:
        started: The start.
        ended: The end, or None.
        running: It is still running.
        now: The current time, or None when nothing is running.

    Returns:
        The duration, minutes unbounded, or a dash.
    """
    if ended is None and not running:
        return DASH
    end = ended or now
    assert end is not None, "a running span is shown with the time it was read"
    seconds = int((end - started).total_seconds())
    return f"{seconds // 60}m{seconds % 60:02d}s"


def run_took(run: Run, running: bool, now: datetime | None) -> str:
    """A run's length in whole minutes: since its start while running, else start to end.

    Args:
        run: The run.
        running: The bench is running it.
        now: The current time, or None when the run is not live.

    Returns:
        `<n>m`, or a dash without a start, or without an end when not running.
    """
    end = now if running else run.ended
    if run.started is None or end is None:
        return DASH
    return f"{int((end - run.started).total_seconds()) // 60}m"


def sha7(run: Run) -> str:
    """The first seven characters of the commit the run checked out, or a dash.

    Args:
        run: The run.

    Returns:
        The short sha.
    """
    return rules.sha(run)[:7] or DASH


def result(run: Run, running: bool) -> tuple[str, str]:
    """A run's result as a word and its meaning.

    Args:
        run: The run.
        running: The bench is running it.

    Returns:
        The word and its meaning: "running", "passed", "failed" or "dim".
    """
    return ("running", "running") if running else _RESULTS[run.result]


def tone(state: str, running: bool) -> tuple[str, str]:
    """The glyph and meaning of a stage or section state.

    Args:
        state: A `Stage.state` or `Section.outcome`.
        running: The run is live, so an open stage or section is running.

    Returns:
        The glyph and the meaning: "passed", "failed", "running" or "dim".
    """
    if state == "passed":
        return "✓", "passed"
    if state in ("failed", "error"):
        return "✗", "failed"
    if state == "open":
        return ("●", "running") if running else ("?", "dim")
    return ("–" if state == "skipped" else "·"), "dim"


def run_title(run: Run, newest: bool, bench: Bench) -> Text:
    """The line over the Run tab.

    Args:
        run: The run shown.
        newest: It is the newest run.
        bench: The bench's state.

    Returns:
        What it tested, its sha and record; `last run` first while the bench is idle, and
        its result and end when it is a past run.
    """
    parts: list[tuple[Any, ...]] = [(rules.what(run), "bright", True), (f"  {sha7(run)}  record {run.record}", "dim")]
    if not newest:
        ended = f"  ended {clock(run.ended)}" if run.ended else ""
        parts += [("  ",), (*result(run, False), True), (ended, "dim")]
    elif not bench.live and not bench.disabled:
        parts.insert(0, ("last run  ", "dim"))
    return palette.line(*parts)


def stage_cells(stage: Stage, running: bool, now: datetime | None) -> tuple[Text, ...]:
    """A stage's cells in the stage list.

    Args:
        stage: The stage.
        running: The bench is running its run.
        now: The current time.

    Returns:
        Glyph and name, start and took, in the stage's colour.
    """
    glyph, meaning = tone(stage.state, running)
    times = ("", "")
    if stage.started and stage.state != "skipped":
        open_ = running and stage.state == "open"
        times = clock(stage.started), took(stage.started, stage.ended, open_, now)
    cells = (f"{glyph} {display_name(stage.name)}", *times)
    return tuple(palette.styled(cell, meaning, meaning in ("running", "failed")) for cell in cells)


def section_label(section: Section, end: datetime | None, running: bool, now: datetime | None) -> Text:
    """A test's or setup's line in the suite's log.

    Args:
        section: The section.
        end: When it ended.
        running: The bench is running its run.
        now: The current time.

    Returns:
        Glyph, `setup` for a setup, its name, and how long it took.
    """
    glyph, meaning = tone(section.outcome, running)
    parts = [(f"{glyph} ", meaning, True)]
    if section.kind == "setup":
        parts.append(("setup ", "hand", True))
    parts.append((section.name, meaning, meaning in ("running", "failed")))
    if section.started:
        length = took(section.started, end, running and section.outcome == "open", now)
        parts.append((f"  {length}", "dim"))
    return palette.line(*parts)


def head(run: Run, stage: Stage | None, live: bool, now: datetime | None) -> Text:
    """The lines over a stage's log.

    Args:
        run: The run shown.
        stage: The stage shown, or None for the run's summary.
        live: The bench is running this run.
        now: The current time.

    Returns:
        The summary, or a suite's tally, or a build's progress, bar and running tasks.
    """
    if stage is None:
        return summary(run, live, now)
    _, meaning = tone(stage.state, live)
    name = (display_name(stage.name), meaning, True)
    if stage.sections:
        return suite_tally(stage, name)
    rows = []
    if stage.progress:
        rows = build_progress(stage, name, meaning, live, now)
    return Text("\n").join([*rows, palette.line(("this stage's output", "dim"))])


def summary(run: Run, live: bool, now: datetime | None) -> Text:
    """A run's result and what each suite passed.

    Args:
        run: The run.
        live: The bench is running it.
        now: The current time.

    Returns:
        The result line, then a line per suite that has tests.
    """
    word, meaning = result(run, live)
    ended = f"  ended {clock(run.ended)}, took {run_took(run, live, now)}" if run.ended else ""
    rows = [palette.line((word, meaning, True), (ended, "dim"))]
    for suite in run.stages:
        tests = rules.counts(suite)
        if tests:
            tally = f"{tests['passed']} passed"
            if tests["failed"]:
                tally += f"  {tests['failed']} failed"
            rows.append(palette.line((f"{display_name(suite.name):<14}", "dim"), (tally,)))
    return Text("\n").join(rows)


def suite_tally(stage: Stage, name: tuple[Any, ...]) -> Text:
    """A suite's name and how many of its tests started, passed and failed.

    Args:
        stage: The suite.
        name: Its name, meaning and bold, for `line`.

    Returns:
        The tally.
    """
    tests, failed = rules.counts(stage), rules.counts(stage)["failed"]
    started = tests.total() - tests["not-started"]
    tally = [(f"  {started} of {tests.total()}  ",), (f"{tests['passed']} passed", "passed")]
    tally.append((f"  {failed} failed", "failed" if failed else "dim"))
    return palette.line(name, *tally)


def build_progress(stage: Stage, name: tuple[Any, ...], meaning: str, live: bool, now: datetime | None) -> list[Text]:
    """A build's progress line and bar, and the tasks running while it is live.

    Args:
        stage: The build, with `progress`.
        name: Its name, meaning and bold, for `line`.
        meaning: The stage's colour.
        live: The bench is running it.
        now: The current time.

    Returns:
        The lines.
    """
    progress = stage.progress
    assert progress is not None, "a build stage carries progress"
    share = progress.done / progress.total if progress.total else 0
    numbers = f"  {progress.phase} {progress.done} of {progress.total}  {share:.0%}"
    filled = round(33 * share)
    rows = [
        palette.line(name, (numbers,)),
        palette.line(("█" * filled, meaning), ("█" * (33 - filled), "rule")),
        Text(),
    ]
    if live and stage.state == "open" and progress.tasks:
        assert now is not None, "a live run is shown with the time it was read"
        first_eight = sorted(progress.tasks, key=lambda t: (not t.started, t.started or now))[:8]
        recipe = max(len(t.recipe) for t in first_eight) + 2
        task = max(len(t.task) for t in first_eight) + 2
        rows.append(palette.line(("running now", "dim")))
        for each in first_eight:
            elapsed = took(each.started, None, True, now) if each.started else DASH
            rows.append(palette.line((f"{each.recipe:<{recipe}}{each.task:<{task}}{elapsed}",)))
        rows.append(Text())
    return rows


def failure(stopped: str, run: Run) -> Text:
    """The box a disabled bench shows.

    Args:
        stopped: The `DISABLED` file's text: its UTC time, then its reason.
        run: The newest run.

    Returns:
        Whose failure it is, the reason, and the setup it stopped in and when.
    """
    stamp, _, reason = stopped.partition("\n")
    setups = [
        each.name
        for stage in run.stages
        for each in stage.sections
        if each.kind == "setup" and each.outcome in ("failed", "open")
    ]
    where = f"in setup {setups[-1]}; " if setups else ""
    return Text("\n").join(
        [
            palette.line(("bench failure, not the candidate's", "failed", True)),
            palette.line((reason.strip(),)),
            palette.line((f"{where}from the DISABLED file, {since(stamp)}", "dim")),
        ]
    )


def since(stamp: str) -> str:
    """The `DISABLED` file's time as shown.

    Args:
        stamp: Its first line.

    Returns:
        The local time, or a dash when it does not parse.
    """
    try:
        return clock(datetime.fromisoformat(stamp.strip()))
    except ValueError:
        return DASH


def state_line(seen: Seen) -> Text:
    """The status bar.

    Args:
        seen: The read: the bench's state, the `DISABLED` text and the newest run.

    Returns:
        The state's badge, the timer, and since when the bench is disabled.
    """
    bench, run = seen.bench, seen.newest
    word, meaning = ("RUNNING", "running") if bench.live else ("IDLE", "rule")
    if bench.disabled and not bench.live:
        word, meaning = "DISABLED", "failed"
    badge = Text(
        f" {word} ",
        Style(color=palette.COLOURS["ground"], bgcolor=palette.COLOURS[meaning], bold=True),
    )
    timer = {"on": "passed", "off": "failed"}.get(bench.timer, "dim")
    text = Text.assemble(badge, palette.line(("  timer ", "dim"), (bench.timer, timer)))
    if bench.disabled and run:
        unposted = any(s.name == "posted" and s.state != "passed" for s in run.stages)
        since_when = since(seen.stopped.partition("\n")[0])
        text += palette.line(("  since ", "dim"), (since_when + (", nothing posted" if unposted else ""),))
    return text


def history_rows(seen: Seen) -> list[tuple[str, tuple[Text, ...]]]:
    """The History table's rows.

    Args:
        seen: The read: every run, newest first, the bench's state and the time.

    Returns:
        Per run, its record and its cells: record, what, sha, result, took, and the
        stage that failed or `by hand`.
    """
    rows = []
    for run in seen.runs:
        live = run is seen.running
        failing = next((s.name for s in run.stages if s.state in ("failed", "error")), None)
        hand = ("by hand", "hand") if run.kind == "test" else ("",)
        note = (display_name(failing), "dim") if failing else hand
        what_, length = rules.what(run)[:40], run_took(run, live, seen.now)
        cells = ((run.record,), (what_,), (sha7(run),), result(run, live), (f"{length:>4}",), note)
        rows.append((run.record, tuple(palette.styled(*cell) for cell in cells)))
    return palette.table(rows)


def count(seen: Seen) -> Text:
    """How many records the directory holds.

    Args:
        seen: The read.

    Returns:
        The count and the directory's name.
    """
    return palette.styled(f"{len(seen.runs)} records in {seen.directory_name}/")


def queue_rows(waiting: list[Waiting]) -> list[tuple[str, tuple[Text, ...]]]:
    """The Queue table's rows.

    Args:
        waiting: The queue.

    Returns:
        Per row, its key and its cells: place, source, what, sha, added, and the
        running run's stage.
    """
    rows = []
    for place, each in enumerate(waiting, start=1):
        running = each.key == "running"
        source = "by hand" if each.by_hand else "merge queue"
        cells = (
            palette.styled("▶", "running") if running else palette.styled(str(place)),
            palette.styled(source, "hand" if each.by_hand and not running else None),
            palette.styled(each.label),
            palette.styled(each.sha),
            palette.styled(each.added.astimezone().strftime("%H:%M") if each.added else ""),
            palette.styled(f"running, {display_name(each.stage)}" if running else "", "running"),
        )
        if running:
            for cell in cells:
                assert isinstance(cell.style, Style), "palette.styled gives its text a Style"
                cell.style += Style(bgcolor=palette.COLOURS["running-ground"])
        rows.append((each.key, cells))
    return palette.table(rows)


def preview(ref: str, outcome: dict[str, Any] | Exception, waiting: list[Waiting]) -> Text:
    """The box `:run <ref>` shows while it is typed.

    Args:
        ref: The ref typed.
        outcome: `BenchIO.preview`'s result, or what it raised.
        waiting: The queue.

    Returns:
        The commit and its subject, whether the checkout is clean, and its place: after the
        running run and the hand-queued runs; or that the ref does not resolve.
    """
    if isinstance(outcome, Exception):
        return palette.line((f"{ref} does not resolve", "failed"))
    state = "clean tree" if outcome["clean"] else "uncommitted changes in the checkout"
    ahead = [each.label for each in waiting if each.key == "running" or each.by_hand]
    place = f"joins as {len(ahead) + 1}" + (f", after {ahead[-1]}" if ahead and ahead[-1] else "")
    resolved = f'resolves to {outcome["sha"][:7]} "{outcome["subject"]}", {state}'
    return Text("\n").join(
        [
            palette.line(("will queue", "hand", True)),
            palette.line((resolved, "dim")),
            palette.line((place, "dim")),
        ]
    )
