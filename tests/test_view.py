"""`wisebench.tui.view`: what the operator sees of the runs, the bench and the queue."""

import subprocess
import unicodedata
from datetime import datetime
from typing import Any

import pytest
from rich.console import Console
from rich.text import Text
from status_helpers import (
    NOW,
    OLDER,
    SHA,
    STAMP,
    job,
    output,
    parsed,
    rep,
    run_log,
    setup_log,
    stage_of,
    started_log,
)

from wisebench.lab import bench_state
from wisebench.tui import palette, rules, runlog, view

LIVE = bench_state.Bench(live=True, disabled=False, timer="on")
IDLE = bench_state.Bench(live=False, disabled=False, timer="on")
DISABLED = bench_state.Bench(live=False, disabled=True, timer="off")
STOPPED = "2026-11-10T03:15:00+00:00\nthe board is gone\n"
PASSED = parsed(run_log())
BUILDING = parsed(run_log("build"))
BY_HAND = parsed(run_log(kind="test", ref="feature-a", pr=None))
HAND_3 = job("test", "T3", "hand-zero-3333333")
HAND_4 = job("test", "T4", "hand-zero-4444444")
CI = job("run", "T9", "ci-zero-9999999")


def seen(runs: list[runlog.Run], bench: bench_state.Bench = IDLE, now: datetime | None = None) -> rules.Seen:
    """One read of the disk, over `runs`.

    Args:
        runs: Every run, newest first.
        bench: The bench's state.
        now: When the disk was read.

    Returns:
        The read.
    """
    return rules.Seen(runs, bench, "", now, "records")


def failed_at(name: str, state: str = "failed", record: str = OLDER, **bodies: str) -> runlog.Run:
    """A finished run whose stage `name` ended in `state`.

    Args:
        name: The stage that ended.
        state: The state it ended in.
        record: The run's record name.
        **bodies: The stages' output, by stage name.

    Returns:
        The run.
    """
    return parsed(run_log(name, state, **bodies), record=record)


def building(*lines: str) -> runlog.Run:
    """A run left in its build, with the build's output.

    Args:
        *lines: The build's output lines.

    Returns:
        The run.
    """
    return parsed(run_log("build", build=output(*lines)))


def words(rows: list[tuple[str, tuple[Text, ...]]]) -> list[tuple[str, list[str]]]:
    """Table rows as (key, the text of each cell).

    Args:
        rows: The rows, each its key and cells.

    Returns:
        Each row's key and the stripped text of each cell.
    """
    return [(key, [cell.plain.strip() for cell in cells]) for key, cells in rows]


def meaning(text: Text, needle: str) -> str | None:
    """The meaning whose colour `needle` has in a `Text`; None for the text colour.

    Args:
        text: The text.
        needle: The part of it whose colour is read.

    Returns:
        The meaning, or the colour's name when it has none.
    """
    style = text.get_style_at_offset(Console(), text.plain.index(needle))
    found = style.color and style.color.name
    return next((name for name, colour in palette.COLOURS.items() if colour == found), found)


@pytest.mark.parametrize(
    ("raw", "shown"),
    [
        ("\x1b]0;t\x07", "^[]0;t^G"),
        ("a\tb", "a       b"),
        ("café 日本 ✓ 🎉 [bold]x[/]\xa0", "café 日本 ✓ 🎉 [bold]x[/]\xa0"),
    ],
    ids=["C0", "a tab", "legal text"],
)
def test_a_control_is_shown_as_text_and_the_rest_is_unchanged(raw: str, shown: str) -> None:
    """A control character is shown as text and legal text is kept.

    Args:
        raw: The text as it arrives.
        shown: The text as drawn.
    """
    assert palette.clean(raw) == shown, "controls become text, legal text is kept"
    assert palette.styled(raw).plain == shown, "every text drawn is cleaned"


def test_no_character_that_a_terminal_acts_on_survives() -> None:
    """No control or line separator under U+3000 survives cleaning."""
    every = "".join(map(chr, range(0x3000)))

    left = {c for c in palette.clean(every) if unicodedata.category(c) in ("Cc", "Zl", "Zp")}

    assert left == set(), "controls and line separators are all shown as text"


@pytest.mark.parametrize(
    ("raw", "shown"),
    [
        ("2026-11-10 03:10:00 - INFO     - NOTE: first", "NOTE: first"),
        ("at 2026-11-10 03:10:01 - INFO     - x", "at 2026-11-10 03:10:01 - INFO     - x"),
        (
            "2026-11-10 03:10:00 - INFO - 2026-11-10 03:10:01 - INFO - x",
            "2026-11-10 03:10:01 - INFO - x",
        ),
    ],
    ids=["a prefix", "a prefix inside the line", "two prefixes"],
)
def test_kass_prefix_is_dropped_once_at_the_start_of_a_line(raw: str, shown: str) -> None:
    """The log's timestamp-and-level prefix is dropped once, and only at the start of the line.

    Args:
        raw: The line as logged.
        shown: The line as shown.
    """
    assert view.shown_line(raw) == shown, "only the leading prefix goes"


@pytest.mark.parametrize(
    ("state", "running", "shown"),
    [
        ("passed", True, ("✓", "passed")),
        ("failed", False, ("✗", "failed")),
        ("error", False, ("✗", "failed")),
        ("open", True, ("●", "running")),
        ("open", False, ("?", "dim")),
        ("skipped", True, ("–", "dim")),
        ("not-started", True, ("·", "dim")),
    ],
)
def test_a_state_has_a_glyph_and_a_meaning(state: str, running: bool, shown: tuple[str, str]) -> None:
    """A stage state has a glyph and a meaning; only a run being run has a running stage.

    Args:
        state: The stage's state.
        running: The run is live.
        shown: The glyph and the meaning.
    """
    assert view.tone(state, running) == shown, "only a run being run has a running stage"


@pytest.mark.parametrize(
    ("run", "newest", "bench", "shown"),
    [
        (BUILDING, True, LIVE, "build"),
        (parsed(run_log("build", "failed")), True, LIVE, None),
        (failed_at("bundle"), True, IDLE, None),
        (failed_at("bundle"), True, DISABLED, "bundle"),
        (failed_at("precondition", "error"), True, DISABLED, "precondition"),
        (BUILDING, True, DISABLED, "build"),
        (failed_at("bundle"), False, LIVE, "bundle"),
        (BUILDING, False, IDLE, "build"),
        (PASSED, False, LIVE, None),
    ],
    ids=[
        "live: the open stage",
        "live between stages: the summary",
        "idle: the summary",
        "disabled: the failed stage",
        "disabled: the stage in error",
        "disabled: the stage left open",
        "past: its failed stage",
        "past: the stage left open",
        "past and passed: the summary",
    ],
)
def test_the_stage_shown_follows_from_the_run_and_the_bench(
    run: runlog.Run, newest: bool, bench: bench_state.Bench, shown: str | None
) -> None:
    """The stage shown is the one the run and the bench's state call for, or the summary.

    Args:
        run: The run.
        newest: It is the newest run.
        bench: The bench's state.
        shown: The name of the stage shown, or None for the summary.
    """
    found = rules.auto_stage(run, newest, bench)

    assert (found and found.name) == shown, "the stage the bench's state calls for"


@pytest.mark.parametrize(
    ("typed", "run"),
    [
        (":run main", (None, "main")),
        (":run \t  main  ", (None, "main")),
        (":run -C /x main", ("/x", "main")),
        (":run -C  /x  my branch", ("/x", "my branch")),
        (":run -C /x", (None, "-C /x")),
        (":run", None),
        (":run   ", None),
        (":runx", None),
        ("x:run main", None),
    ],
)
def test_run_is_typed_with_a_ref_and_perhaps_a_directory(typed: str, run: tuple[str | None, str] | None) -> None:
    """`:run` takes a ref and perhaps `-C <dir>`; anything else is not a run.

    Args:
        typed: The command line's text.
        run: The directory and the ref, or None.
    """
    assert rules.typed_run(typed) == run, "the directory and the ref, or nothing to run"


@pytest.mark.parametrize(
    ("run", "name", "running", "shown"),
    [
        (PASSED, "host_suite", True, ["✓ host suite", "06:20:00", "0m02s"]),
        (BUILDING, "build", True, ["● build", "06:10:00", "417m30s"]),
        (BUILDING, "build", False, ["? build", "06:10:00", "—"]),
        (BUILDING, "bundle", True, ["· bundle", "", ""]),
        (failed_at("bundle", "skipped"), "bundle", False, ["– bundle", "", ""]),
    ],
    ids=["passed", "running", "left open", "not started", "skipped"],
)
def test_a_stage_row_is_its_glyph_and_name_start_and_length(
    local_zone: None, run: runlog.Run, name: str, running: bool, shown: list[str]
) -> None:
    """A stage's row is its glyph and name, its start and its length; only a stage that ran has times.

    Args:
        local_zone: Pins the time zone to UTC+3.
        run: The run.
        name: The stage's name.
        running: The bench is running the run.
        shown: The text of each cell.
    """
    cells = view.stage_cells(stage_of(run, name), running, NOW)

    assert [cell.plain for cell in cells] == shown, "only a stage that ran has times"
    assert meaning(cells[0], cells[0].plain) == view.tone(stage_of(run, name).state, running)[1], (
        "the row has the colour of its state"
    )


def test_a_builds_head_is_its_progress_and_while_it_runs_its_oldest_tasks() -> None:
    """A build's head says its progress, and lists its oldest tasks only while it runs."""
    start = "2026-11-10 03:10:{:02d} - INFO     - NOTE: recipe r{}-1.0-r0: task do_compile: Started"
    tasks = ["NOTE: recipe bare-1.0-r0: task do_fetch: Started"]
    tasks += [start.format(9 - i, 9 - i) for i in range(10)]
    run = building(*tasks, "NOTE: Running task 1204 of 3311")

    live = view.head(run, stage_of(run, "build"), True, NOW).plain
    past = view.head(run, stage_of(run, "build"), False, NOW).plain

    assert live.startswith("build  task 1204 of 3311  36%\n"), "phase, done of total and share"
    listed = [row.split()[0] for row in live.splitlines() if "do_" in row]
    assert listed == [f"r{i}" for i in range(8)], "the oldest eight, an unknown start last"
    assert "do_compile" not in past, "a build nobody is running has no task running"


def test_a_build_with_no_count_yet_is_at_zero() -> None:
    """A build that has counted no task shows `parsing recipes 0 of 0`."""
    run = building("Loading cache...done.")

    head = view.head(run, stage_of(run, "build"), True, NOW)

    assert "parsing recipes 0 of 0  0%" in head.plain, "nothing counted is nothing done"


@pytest.mark.parametrize(
    ("stopped", "run", "shown"),
    [
        (STOPPED, PASSED, ["the board is gone", "from the DISABLED file, 06:15:00"]),
        ("garbage\nwhy\n", PASSED, ["why", "from the DISABLED file, —"]),
        ("", PASSED, ["", "from the DISABLED file, —"]),
        (
            STOPPED,
            parsed(
                run_log(
                    "target_suite",
                    "error",
                    target_suite=setup_log("board", 25)
                    + started_log("a", 26)
                    + setup_log("wifi", 27)
                    + started_log("b", 28)
                    + setup_log("install", 29)
                    + started_log("c", 30),
                ),
                [rep("a", "setup", "failed"), rep("c", "setup", "passed")],
            ),
            ["the board is gone", "in setup wifi; from the DISABLED file, 06:15:00"],
        ),
    ],
    ids=["no setup", "an unreadable time", "an unreadable file", "the last setup not passed"],
)
def test_the_failure_box_says_whose_failure_it_is_why_and_where(
    local_zone: None, stopped: str, run: runlog.Run, shown: list[str]
) -> None:
    """The failure box says the failure is the bench's, its reason, and the setup it stopped in.

    Args:
        local_zone: Pins the time zone to UTC+3.
        stopped: The `DISABLED` file's text.
        run: The newest run.
        shown: The box's lines after its first.
    """
    box = view.failure(stopped, run).plain.split("\n")

    assert box == ["bench failure, not the candidate's", *shown], "whose, why, and where"


def test_the_count_shows_a_directorys_name_as_it_is_and_cleaned() -> None:
    """The records count names the directory with brackets as text and a control cleaned."""
    shown = view.count(rules.Seen([], IDLE, "", None, "a[/b]\x1b")).plain

    assert shown == "0 records in a[/b]^[/", "brackets are text, a control is shown as text"


def test_history_is_a_row_per_run_the_newest_running_while_the_bench_is_live() -> None:
    """History has a row per run; only the newest is running, and only while the bench is live."""
    runs = [BUILDING, failed_at("host_suite"), parsed(run_log("build"), record="unfinished")]
    runs.append(parsed(run_log(kind="test", ref="feature-a", pr=None), record="by hand"))
    runs.append(failed_at("build", "error", "in error"))

    live = words(view.history_rows(seen(runs, LIVE, NOW)))
    idle = words(view.history_rows(seen(runs, IDLE)))

    assert live == [
        (STAMP, [STAMP, "PR #31", SHA[:7], "running", "427m", ""]),
        (OLDER, [OLDER, "PR #31", SHA[:7], "failed", "59m", "host suite"]),
        ("unfinished", ["unfinished", "PR #31", SHA[:7], "no result", "—", ""]),
        ("by hand", ["by hand", "feature-a", SHA[:7], "passed", "59m", "by hand"]),
        ("in error", ["in error", "PR #31", SHA[:7], "bench error", "59m", "build"]),
    ], "record, what, sha, result, took, and the failing stage or `by hand`"
    assert idle[0][1][3:5] == ["no result", "—"], "a run the bench left is not running"


def test_the_queue_is_the_running_run_then_the_boards_waiting_jobs_in_labgrids_order(local_zone: None) -> None:
    """The queue lists the running run, then the waiting jobs in labgrid's order.

    Args:
        local_zone: Pins the time zone to UTC+3.
    """
    jobs = [
        job("test", "T3", "hand-zero-1111111", "1111111"),
        job("run", "T4", "ci-zero-2222222", "2222222"),
    ]

    rows = words(view.queue_rows(rules.queue(seen([BUILDING], LIVE), jobs)))
    idle = words(view.queue_rows(rules.queue(seen([PASSED], IDLE), jobs)))

    assert rows == [
        ("running", ["▶", "merge queue", "PR #31", SHA[:7], "", "running, build"]),
        ("T3", ["2", "by hand", "", "1111111", "06:15", ""]),
        ("T4", ["3", "merge queue", "", "2222222", "06:15", ""]),
    ], "place, source, a blank what, the name's sha7, added, and the running run's stage"
    assert [cells[0] for _, cells in idle] == ["1", "2"], "nothing running, no place taken"


def test_a_running_run_by_hand_says_so() -> None:
    """A running run started by hand shows `by hand` as its source."""
    (_, running), *_ = words(view.queue_rows(rules.queue(seen([BY_HAND], LIVE), [])))

    assert running[1:3] == ["by hand", "feature-a"], "its source and its ref"


@pytest.mark.parametrize(
    ("bench", "jobs", "place"),
    [
        (IDLE, [], "joins as 1"),
        (IDLE, [CI], "joins as 1"),
        (LIVE, [CI], "joins as 2, after PR #31"),
        (LIVE, [HAND_3, HAND_4, CI], "joins as 4"),
        (LIVE, [HAND_3, CI], "joins as 3"),
    ],
    ids=["empty", "a ci job", "a running run", "runs by hand", "a run by hand and a ci job"],
)
def test_the_preview_is_the_commit_and_the_place_after_the_running_and_hand_runs(
    bench: bench_state.Bench, jobs: list[dict[str, str]], place: str
) -> None:
    """The preview names the commit and where the run would join, after the running and hand runs.

    Args:
        bench: The bench's state.
        jobs: The jobs waiting.
        place: The line saying where the run would join.
    """
    rows = rules.queue(seen([BUILDING], bench), jobs)
    commit = {"sha": "1234567" + "0" * 33, "subject": "Fix it", "clean": True}

    box = view.preview("main", commit, rows).plain.splitlines()

    assert box == ["will queue", 'resolves to 1234567 "Fix it", clean tree', place], "the box"


@pytest.mark.parametrize(
    ("outcome", "shown"),
    [
        ({"sha": SHA, "subject": "Fix", "clean": False}, "uncommitted changes in the checkout"),
        (subprocess.CalledProcessError(128, ["git"]), "nope does not resolve"),
        (OSError("no git"), "nope does not resolve"),
    ],
    ids=["a dirty checkout", "an unknown ref", "any other failure"],
)
def test_the_preview_warns_of_what_would_go_wrong(outcome: dict[str, Any] | Exception, shown: str) -> None:
    """The preview warns of a dirty checkout, an unknown ref, or any other failure of the preview.

    Args:
        outcome: What the preview read, or what it raised.
        shown: The warning.
    """
    assert shown in view.preview("nope", outcome, []).plain, "the warning"
