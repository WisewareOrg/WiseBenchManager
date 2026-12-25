"""Builders shared by the status tests: marker text, report lines, run logs and waiting jobs."""

import json
from datetime import UTC, datetime
from typing import Any

from tests.helpers import FIXTURES
from wisebench.lab import bench_state
from wisebench.tui import runlog

STAMP = "20261110T030715Z"
OLDER = "20261109T030715Z"
OLDEST = "20261108T030715Z"
SHA = "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"
NAMES = ("checkout", "precondition", "build", "bundle", "host_suite", "target_suite", "posted")


def t(hour: int, minute: int = 0, second: int = 0) -> datetime:
    """2026-11-10 at the given UTC time.

    Args:
        hour: The hour.
        minute: The minute.
        second: The second.

    Returns:
        The time.
    """
    return datetime(2026, 11, 10, hour, minute, second, tzinfo=UTC)


NOW = t(10, 7, 30)


def mark(event: str, minute: int = 0, second: int = 0, fraction: str = "") -> str:
    """One `bench:` marker line at 2026-11-10 03:<minute>:<second>, newline-terminated.

    Args:
        event: The event text after the time.
        minute: The minute.
        second: The second.
        fraction: The fractional-second text, with its dot, after the second.

    Returns:
        The line.
    """
    return f"bench: 2026-11-10T03:{minute:02d}:{second:02d}{fraction}+00:00 {event}\n"


def rep(nodeid: str, when: str, outcome: str, longrepr: object = None) -> dict[str, Any]:
    """One pytest-reportlog TestReport line as a dict.

    Args:
        nodeid: The test's node id.
        when: The phase: "setup", "call" or "teardown".
        outcome: The phase's outcome.
        longrepr: The failure's representation; None leaves it out.

    Returns:
        The report.
    """
    out: dict[str, Any] = {"$report_type": "TestReport", "nodeid": nodeid, "when": when, "outcome": outcome}
    if longrepr is not None:
        out["longrepr"] = longrepr
    return out


def reports(nodeid: str, outcome: str = "passed", message: str | None = None) -> list[dict[str, Any]]:
    """The three reports pytest writes for a test that ran to the end; `message` is its crash.

    Args:
        nodeid: The test's node id.
        outcome: The call phase's outcome.
        message: The call phase's crash message; None for no crash.

    Returns:
        The setup, call and teardown reports.
    """
    crash = message and {"reprcrash": {"path": "t.py", "lineno": 3, "message": message}}
    return [
        rep(nodeid, "setup", "passed"),
        rep(nodeid, "call", outcome, crash),
        rep(nodeid, "teardown", "passed"),
    ]


def output(*lines: str) -> str:
    """Output lines, each newline-terminated.

    Args:
        *lines: The lines.

    Returns:
        The joined text.
    """
    return "".join(f"{line}\n" for line in lines)


def queued(*nodeids: str, minute: int = 25, second: int = 0) -> str:
    """The markers of the tests a suite will run, at 03:<minute>:<second>.

    Args:
        *nodeids: The tests' node ids.
        minute: The minute.
        second: The second.

    Returns:
        The marker lines.
    """
    return "".join(mark(f"test queued {nodeid}", minute, second) for nodeid in nodeids)


def started_log(nodeid: str, minute: int, *lines: str) -> str:
    """A test's marker and its output.

    Args:
        nodeid: The test's node id.
        minute: The marker's minute.
        *lines: The output lines.

    Returns:
        The marker line and the output.
    """
    return mark(f"test started {nodeid}", minute) + output(*lines)


def run_log(
    until: str | None = None,
    state: str = "open",
    kind: str = "run",
    ref: str = "main",
    pr: int | None = 31,
    name: str | None = None,
    **bodies: str,
) -> str:
    """A run's log: every stage passed up to `until`, which is left in `state`.

    Stages start five minutes apart and last two seconds. A run whose last stage is not open ends
    at 03:59 with the result that state gives it.

    Args:
        until: The last stage started; None for a run that passed.
        state: That stage's state: "open", "passed", "failed", "error" or "skipped".
        kind: "run" or "test".
        ref: The ref.
        pr: The PR, for a "run".
        name: The run's labgrid name, ending its started line; None for none.
        **bodies: Per stage, the text between its markers.

    Returns:
        The text of `bench.log`.
    """
    started = f"run started kind={kind} ref={ref}" + (f" pr={pr}" if pr else "")
    text = mark(started + (f" name={name}" if name else ""))
    for index, name in enumerate(NAMES if kind == "run" else NAMES[:-1]):
        ends = state if name == until else "passed"
        text += mark(f"stage {name} started", 5 * index) + bodies.get(name, "")
        if ends != "open":
            sha = f" sha={SHA}" if name == "checkout" else ""
            text += mark(f"stage {name} {ends}{sha}", 5 * index, 2)
        if name == until:
            break
    if until is None or state != "open":
        text += mark(f"run {'passed' if until is None else state}", 59)
    return text


def parsed(text: str, suite_reports: list[dict[str, Any]] | None = None, record: str = STAMP) -> runlog.Run:
    """The `Run` read from a log's text; `suite_reports` are the target suite's report lines.

    Args:
        text: The log's text.
        suite_reports: The target suite's report lines; None for none.
        record: The record's name.

    Returns:
        The parsed run.
    """
    return runlog.parse_run(record, text, {"target_suite": suite_reports or []})


TEST_STARTED = mark("run started kind=test ref=main")
LIVE = bench_state.Bench(live=True, timer="on")
IDLE = bench_state.Bench(live=False, timer="on")
PASSED = parsed(run_log())
BUILDING = parsed(run_log("build"))


def stage_of(run: runlog.Run, name: str) -> runlog.Stage:
    """The stage of `run` called `name`.

    Args:
        run: The parsed run.
        name: The stage's name.

    Returns:
        The stage.
    """
    return next(stage for stage in run.stages if stage.name == name)


def job(
    kind: str = "test",
    ticket: str = "T3",
    name: str = "hand-zero-1111111",
    sha: str = "1111111",
    added: str = "2026-11-10T03:15:00+00:00",
) -> dict[str, str]:
    """A job waiting for the board, as `BenchIO.jobs` lists it from labgrid's reservations.

    Args:
        kind: "test" for a hand job, "run" for a CI job; the prefix of its labgrid name.
        ticket: Its reservation's token, the row's key and what `:remove` cancels.
        name: Its labgrid name, which `:remove`'s message names.
        sha: The sha7 its labgrid name ends in.
        added: Its reservation's `created`, ISO-8601.

    Returns:
        The job's row.
    """
    return {"kind": kind, "token": ticket, "name": name, "sha": sha, "added": added}


REAL_RUN = FIXTURES / "real_run"


def real_run() -> runlog.Run:
    """The committed, scrubbed record of a host `bench test`, parsed with `runlog.parse_run`.

    It is of kind=test, and every stage passed.

    Returns:
        The parsed run.
    """
    suite_reports = {
        suite_name: [json.loads(line) for line in (REAL_RUN / suite_name / "report.jsonl").read_text().splitlines()]
        for suite_name in ("host_suite", "target_suite")
    }
    return runlog.parse_run(STAMP, (REAL_RUN / "bench.log").read_text(), suite_reports)
