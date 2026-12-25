"""`view`: what the operator sees of the runs, the bench and the queue."""

import subprocess
from datetime import datetime

import pytest
from rich.console import Console
from rich.style import Style
from rich.text import Text

from tests.status_helpers import (
    BUILDING,
    IDLE,
    LIVE,
    NOW,
    OLDER,
    PASSED,
    SHA,
    STAMP,
    job,
    output,
    parsed,
    queued,
    reports,
    run_log,
    stage_of,
    started_log,
)
from wisebench.lab import bench_state
from wisebench.lab.bench_state import Bench
from wisebench.tui import palette, rules, view
from wisebench.tui.runlog import Run, Section

BY_HAND = parsed(run_log(kind="test", ref="feature-a", pr=None))
HAND_3 = job("test", "T3", "hand-zero-3333333")
HAND_4 = job("test", "T4", "hand-zero-4444444")
CI = job("run", "T9", "ci-zero-9999999")


def seen(runs: list[Run], bench: Bench = IDLE, now: datetime | None = None) -> rules.Seen:
    """One read of the disk, over `runs`.

    Args:
        runs: The runs read, newest first.
        bench: The bench's state.
        now: When the disk was read.

    Returns:
        The read.
    """
    return rules.Seen(runs, bench, now, "records")


def failed_at(name: str, state: str = "failed", record: str = OLDER) -> Run:
    """A finished run whose stage `name` ended in `state`.

    Args:
        name: The stage that ended.
        state: The state it ended in.
        record: The run's record name.

    Returns:
        The run.
    """
    return parsed(run_log(name, state), record=record)


def building(*lines: str) -> Run:
    """A run left in its build, with the build's output.

    Args:
        *lines: The build's output lines.

    Returns:
        The run.
    """
    return parsed(run_log("build", build=output(*lines)))


def words(rows: list) -> list[tuple[str, list[str]]]:
    """Table rows as (key, the text of each cell).

    Args:
        rows: The rows, each a key and its cells.

    Returns:
        Each row's key and the text of its cells.
    """
    return [(key, [cell.plain.strip() for cell in cells]) for key, cells in rows]


def meaning(text: Text, needle: str) -> str | None:
    """The meaning whose colour `needle` has in a `Text`; None for the text colour.

    Args:
        text: The text drawn.
        needle: The part of the text to look at.

    Returns:
        The meaning, or None.
    """
    style = text.get_style_at_offset(Console(), text.plain.index(needle))
    found = style.color and style.color.name
    return next((name for name, colour in palette.COLOURS.items() if colour == found), found)


class TestTheLog:
    """README "Running it", the watch view: a stage's log, and the glyph and colour of its state."""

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
    def test_kass_prefix_is_dropped_once_at_the_start_of_a_line(self, raw: str, shown: str) -> None:
        """Kass prefix is dropped once at the start of a line.

        Args:
            raw: The line as logged.
            shown: The line as shown.
        """
        line = view.shown_line(raw)

        assert line == shown, f"only the leading prefix goes: {line!r}, not {shown!r}"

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
    def test_a_state_has_a_glyph_and_a_meaning(self, state: str, running: bool, shown: tuple[str, str]) -> None:
        """A state has a glyph and a meaning.

        Args:
            state: The stage's state.
            running: Whether the run is being run.
            shown: The glyph and the meaning.
        """
        tone = view.tone(state, running)

        assert tone == shown, f"{state} in a run being run={running} should be {shown}, not {tone}"


class TestTheRunTab:
    """README "Running it", the watch view: Run shows a run's stages, headed by build progress."""

    @pytest.mark.parametrize(("live", "says_last_run"), [(False, True), (True, False)], ids=["idle", "live"])
    def test_run_title_says_last_run_whenever_the_bench_is_idle(self, live: bool, says_last_run: bool) -> None:
        """Run title says last run whenever the bench is idle.

        Args:
            live: Whether the bench is live.
            says_last_run: Whether the title says "last run".
        """
        bench = bench_state.Bench(live=live, timer="on")

        title = view.run_title(PASSED, True, bench).plain

        assert title.startswith("last run") == says_last_run, (
            f"the title says last run iff the bench is idle (live={live}): {title!r}"
        )

    @pytest.mark.usefixtures("local_zone")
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
        self, run: Run, name: str, running: bool, shown: list[str]
    ) -> None:
        """A stage row is its glyph and name start and length.

        Args:
            run: The run.
            name: The stage shown.
            running: Whether the run is being run.
            shown: The text of each cell of the row.
        """
        stage = stage_of(run, name)

        cells = view.stage_cells(stage, running, NOW)

        texts = [cell.plain for cell in cells]
        colour = meaning(cells[0], cells[0].plain)
        expected = view.tone(stage.state, running)[1]
        assert texts == shown, f"only a stage that ran has times: {texts}, not {shown}"
        assert colour == expected, f"the row has its state's colour {expected}, not {colour}"

    def test_a_builds_head_is_its_progress_and_while_it_runs_its_oldest_tasks(self) -> None:
        """A builds head is its progress and while it runs its oldest tasks."""
        start = "2026-11-10 03:10:{:02d} - INFO     - NOTE: recipe r{}-1.0-r0: task do_compile: Started"
        tasks = ["NOTE: recipe bare-1.0-r0: task do_fetch: Started"]
        tasks += [start.format(9 - i, 9 - i) for i in range(10)]
        run = building(*tasks, "NOTE: Running task 1204 of 3311")

        live = view.head(run, stage_of(run, "build"), True, NOW).plain
        past = view.head(run, stage_of(run, "build"), False, NOW).plain

        first = live.splitlines()[0]
        listed = [row.split()[0] for row in live.splitlines() if "do_" in row]
        oldest = [f"r{i}" for i in range(8)]
        assert first == "build  task 1204 of 3311  36%", f"phase, done of total, share: {first!r}"
        assert listed == oldest, f"the oldest eight, an unknown start last: {listed}"
        assert "do_compile" not in past, f"a build nobody runs has no task running: {past!r}"

    def test_a_build_with_no_count_yet_is_at_zero(self) -> None:
        """A build with no count yet is at zero."""
        run = building("Loading cache...done.")

        head = view.head(run, stage_of(run, "build"), True, NOW).plain

        assert "parsing recipes 0 of 0  0%" in head, f"nothing counted is nothing done: {head!r}"

    def test_a_setup_row_is_marked_setup_before_its_name(self) -> None:
        """A setup row is marked setup before its name."""
        section = Section(("target_suite", "setup", "fx", 0), "setup", "fx", "passed", None, (), ())

        label = view.section_label(section, None, False, None).plain

        assert label.strip() == "✓ setup fx", f"the glyph, `setup`, then the fixture: {label!r}"

    def test_the_summary_counts_a_suites_failed_tests_beside_its_passed(self) -> None:
        """The summary counts a suites failed tests beside its passed."""
        body = queued("t.py::a", "t.py::b") + started_log("t.py::a", 26, "x") + started_log("t.py::b", 27, "y")
        run = parsed(
            run_log("target_suite", target_suite=body),
            [*reports("t.py::a"), *reports("t.py::b", "failed")],
        )

        lines = view.summary(run, False, NOW).plain.splitlines()

        assert lines[-1].split() == ["target", "suite", "1", "passed", "1", "failed"], f"both counted: {lines!r}"


class TestTheHistoryTab:
    """README "Running it", the watch view: History lists every run of the board on disk."""

    def test_the_count_shows_a_directorys_name_as_it_is_and_cleaned(self) -> None:
        """The count shows a directorys name as it is and cleaned."""
        shown = view.count(rules.Seen([], IDLE, None, "a[/b]\x1b")).plain

        assert shown == "0 records in a[/b]^[/", f"brackets are text, a control is shown as text: {shown!r}"

    def test_history_is_a_row_per_run_the_newest_running_while_the_bench_is_live(self) -> None:
        """History is a row per run the newest running while the bench is live."""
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
        ], f"record, what, sha, result, took, and the failing stage or `by hand`: {live}"
        assert idle[0][1][3:5] == ["no result", "—"], f"a run the bench left is not running: {idle[0]}"


class TestTheQueueTab:
    """README "Running it", the watch view: Queue lists the running run, then the waiting jobs.

    `:run <ref>` previews the commit and the place it would join.
    """

    @pytest.mark.usefixtures("local_zone")
    def test_the_queue_is_the_running_run_then_the_boards_waiting_jobs_in_labgrids_order(self) -> None:
        """The queue is the running run then the boards waiting jobs in labgrids order."""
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
        ], f"place, source, a blank what, the name's sha7, added, the running stage: {rows}"
        places = [cells[0] for _, cells in idle]
        assert places == ["1", "2"], f"nothing running, no place taken: {places}"

    @pytest.mark.usefixtures("local_zone")
    def test_the_running_row_alone_is_drawn_on_the_running_ground(self) -> None:
        """The running row alone is drawn on the running ground."""
        jobs = [job("test", "T3", "hand-zero-1111111", "1111111")]

        (_, running), (_, waiting) = view.queue_rows(rules.queue(seen([BUILDING], LIVE), jobs))

        ground = Style(bgcolor=palette.COLOURS["running-ground"]).bgcolor
        assert all(cell.style.bgcolor == ground for cell in running), f"every cell of the running row: {running}"
        assert all(cell.style.bgcolor != ground for cell in waiting), f"no cell of a waiting row: {waiting}"

    def test_a_running_run_by_hand_says_so(self) -> None:
        """A running run by hand says so."""
        (_, running), *_ = words(view.queue_rows(rules.queue(seen([BY_HAND], LIVE), [])))

        assert running[1:3] == ["by hand", "feature-a"], f"its source and its ref: {running}"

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
        self, bench: Bench, jobs: list[dict[str, str]], place: str
    ) -> None:
        """The preview is the commit and the place after the running and hand runs.

        Args:
            bench: The bench's state.
            jobs: The jobs waiting.
            place: The place the preview says the run joins at.
        """
        rows = rules.queue(seen([BUILDING], bench), jobs)
        commit = {"sha": "1234567" + "0" * 33, "subject": "Fix it", "clean": True}

        box = view.preview("main", commit, rows).plain.splitlines()

        expected = ["will queue", 'resolves to 1234567 "Fix it", clean tree', place]
        assert box == expected, f"the box should be {expected}, not {box}"

    @pytest.mark.parametrize(
        ("outcome", "shown"),
        [
            ({"sha": SHA, "subject": "Fix", "clean": False}, "uncommitted changes in the checkout"),
            (subprocess.CalledProcessError(128, ["git"]), "nope does not resolve"),
            (OSError("no git"), "nope does not resolve"),
        ],
        ids=["a dirty checkout", "an unknown ref", "any other failure"],
    )
    def test_the_preview_warns_of_what_would_go_wrong(self, outcome: dict | Exception, shown: str) -> None:
        """The preview warns of what would go wrong.

        Args:
            outcome: What resolving the ref gave: the commit, or the failure.
            shown: The warning the box shows.
        """
        box = view.preview("nope", outcome, []).plain

        assert shown in box, f"the box warns {shown!r}: {box!r}"
