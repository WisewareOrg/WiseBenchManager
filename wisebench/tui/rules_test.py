"""`rules`: the stage the bench's state calls for, and what `:run` is typed with."""

import pytest

from tests.status_helpers import BUILDING, IDLE, LIVE, PASSED, parsed, run_log
from wisebench.lab.bench_state import Bench
from wisebench.tui import rules
from wisebench.tui.runlog import Run


class TestTheStageShown:
    """README "Running it", the watch view: Run follows the board's run and the stage it is in."""

    @pytest.mark.parametrize(
        ("run", "newest", "bench", "shown"),
        [
            (BUILDING, True, LIVE, "build"),
            (parsed(run_log("build", "failed")), True, LIVE, None),
            (parsed(run_log("bundle", "failed")), True, IDLE, None),
            (parsed(run_log("precondition", "error")), True, IDLE, None),
            (parsed(run_log("bundle", "failed")), False, LIVE, "bundle"),
            (BUILDING, False, IDLE, "build"),
            (PASSED, False, LIVE, None),
        ],
        ids=[
            "live: the open stage",
            "live between stages: the summary",
            "idle: the summary",
            "idle: the summary of a run in error",
            "past: its failed stage",
            "past: the stage left open",
            "past and passed: the summary",
        ],
    )
    def test_the_stage_shown_follows_from_the_run_and_the_bench(
        self, run: Run, newest: bool, bench: Bench, shown: str | None
    ) -> None:
        """The stage shown follows from the run and the bench.

        Args:
            run: The run read from its log.
            newest: Whether the run is the newest.
            bench: The bench's state.
            shown: The name of the stage the bench's state calls for, or None for the summary.
        """
        found = rules.auto_stage(run, newest, bench)

        name = found and found.name
        assert name == shown, f"the stage the bench's state calls for should be {shown}, not {name}"


class TestTypedRun:
    """README "Running it", the watch view: `:run [-C <dir>] <ref>`."""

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
    def test_run_is_typed_with_a_ref_and_perhaps_a_directory(
        self, typed: str, run: tuple[str | None, str] | None
    ) -> None:
        """Run is typed with a ref and perhaps a directory.

        Args:
            typed: The text typed on the command line.
            run: The directory and ref it reads as, or None when it is no `:run`.
        """
        read = rules.typed_run(typed)

        assert read == run, f"{typed!r} reads as the directory and ref {run}, not {read}"
