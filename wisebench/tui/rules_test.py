"""`rules`: the stage the bench's state calls for, and what `:run` is typed with."""

import pytest
from status_helpers import BUILDING, IDLE, LIVE, PASSED, parsed, run_log

from wisebench.tui import rules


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
def test_the_stage_shown_follows_from_the_run_and_the_bench(run, newest, bench, shown):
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
def test_run_is_typed_with_a_ref_and_perhaps_a_directory(typed, run):
    assert rules.typed_run(typed) == run, "the directory and the ref, or nothing to run"
