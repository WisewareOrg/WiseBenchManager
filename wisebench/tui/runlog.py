"""Run log: a run's `bench.log` and suite reports read into the `Run` model."""

import re
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any

STAGES = ("checkout", "precondition", "build", "bundle", "host_suite", "target_suite")
POSTED = "posted"

_SEVERITY = {"passed": 0, "skipped": 1, "failed": 2}
_MARKER = re.compile(r"^bench: (?P<ts>\S+) (?P<event>.*)$")
_RUN_STARTED = re.compile(
    r"^run started kind=(?P<kind>\S+) ref=(?P<ref>.*?)(?: pr=(?P<pr>\d+))?(?: name=(?P<name>\S+))?$"
)
_RUN_RESULT = re.compile(r"^run (?P<result>passed|failed|error)$")
_STAGE_STARTED = re.compile(r"^stage (?P<name>\S+) started$")
_STAGE_RESULT = re.compile(
    r"^stage (?P<name>\S+) (?P<result>passed|failed|error|skipped)"
    r"(?: sha=(?P<sha>\S+))?(?: reason=.*)?$"
)
_QUEUED = re.compile(r"^test queued (?P<name>.*)$")
_TEST_STARTED = re.compile(r"^test started (?P<name>.*)$")
_SETUP_STARTED = re.compile(r"^setup (?P<name>\S+) started$")
_RUNNING_TASK = re.compile(r"Running (?P<phase>setscene task|task) (?P<done>\d+) of (?P<total>\d+)")
_PHASES = (
    ("Loading cache...done.", "parsing recipes"),
    ("Parsing recipes...done.", "initialising tasks"),
)
_TASK = re.compile(r"recipe (?P<recipe>\S+): task (?P<task>\S+): (?P<what>Started|Succeeded|Failed)")
KAS_STAMP = r"^(?P<ts>\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) - "
_KAS_PREFIX = re.compile(KAS_STAMP + r"INFO\s+- NOTE: ")


@dataclass(frozen=True)
class Task:
    """A bitbake task started and not yet finished.

    Attributes:
        recipe: The recipe name without its version and revision.
        task: The task name.
        started: Local start time from the log line's prefix, or None.
    """

    recipe: str
    task: str
    started: datetime | None


@dataclass(frozen=True)
class BuildProgress:
    """The build stage's bitbake progress.

    Attributes:
        done: The N of the last `Running task N of M` or `Running setscene task N of M`
            line; 0 before any.
        total: Its M; 0 before any.
        tasks: Tasks started and not finished.
        phase: "setscene" or "task" from the last count line; before one, the phase the
            output has reached: "starting", "parsing recipes" or "initialising tasks".
    """

    done: int
    total: int
    tasks: tuple[Task, ...]
    phase: str


@dataclass(frozen=True)
class Section:
    """A `setup` or a test: the lines from its marker to the next marker.

    Attributes:
        id: (stage, kind, name, occurrence), stable across a re-parse.
        kind: "setup" or "test".
        name: The fixture name or pytest node id.
        outcome: "passed", "failed", "skipped", "open" or "not-started".
        started: The marker's time; None for a row with no marker.
        lines: The section's output lines.
        failure: The crash line and last traceback entry of a failed test.
    """

    id: tuple[str, str, str, int]
    kind: str
    name: str
    outcome: str
    started: datetime | None
    lines: tuple[str, ...]
    failure: tuple[str, ...]


@dataclass(frozen=True)
class Stage:
    """One stage of a run.

    Attributes:
        name: The stage name.
        state: "not-started", "open", "passed", "failed", "error" or "skipped".
        started: The `started` marker's time.
        ended: The result marker's time.
        sha: The commit a passed `checkout` resolved.
        lines: Output lines that belong to no section.
        sections: The setup and test rows, in display order.
        progress: Bitbake progress; the build stage only.
    """

    name: str
    state: str
    started: datetime | None
    ended: datetime | None
    sha: str | None
    lines: tuple[str, ...]
    sections: tuple[Section, ...]
    progress: BuildProgress | None


@dataclass(frozen=True)
class Run:
    """One run, read from its `bench.log` and `report.jsonl` files.

    Attributes:
        record: The record folder's name.
        kind: "test" or "run".
        ref: The ref the run was started for.
        pr: The PR a `bench run` was started for.
        started: The `run started` marker's time.
        result: "passed", "failed" or "error"; None without a `run <result>` line.
        ended: The result marker's time.
        stages: The full stage sequence for the kind.
        name: The job's labgrid name; None for a record without one.
    """

    record: str
    kind: str | None
    ref: str | None
    pr: int | None
    started: datetime | None
    result: str | None
    ended: datetime | None
    stages: tuple[Stage, ...]
    name: str | None = None


def _progress(lines: list[str]) -> BuildProgress:
    """Bitbake progress from a started build stage's output lines.

    Args:
        lines: The build stage's own output lines.

    Returns:
        The progress.
    """
    counts, phase = (0, 0), "starting"
    running: dict[tuple[str, str], datetime | None] = {}
    counted = False
    for line in lines:
        if found := _RUNNING_TASK.search(line):
            counts, counted = (int(found["done"]), int(found["total"])), True
            phase = found["phase"].split()[0]
        elif not counted:
            phase = next((text for marker, text in _PHASES if marker in line), phase)
        if task := _TASK.search(line):
            key = (task["recipe"], task["task"])
            running.pop(key, None)
            if task["what"] == "Started":
                prefix = _KAS_PREFIX.match(line)
                stamp = prefix and datetime.strptime(prefix["ts"], "%Y-%m-%d %H:%M:%S")
                running[key] = stamp.astimezone() if stamp else None
    tasks = []
    for (recipe, task), started in running.items():
        parts = recipe.split("-")
        tasks.append(Task("-".join(parts[:-2]) if len(parts) >= 3 else recipe, task, started))
    return BuildProgress(*counts, tuple(tasks), phase)


def _failure(phases: list[dict[str, Any]]) -> tuple[str, ...]:
    """The crash line and last traceback entry lines of the first failed phase report.

    Args:
        phases: The pytest-reportlog lines of one test's phases.

    Returns:
        The lines; empty when no phase failed.
    """
    for report in phases:
        longrepr = report.get("longrepr")
        if report.get("outcome") != "failed" or not isinstance(longrepr, dict):
            continue
        lines: list[str] = []
        crash = longrepr.get("reprcrash")
        if crash:
            lines.append(f"{crash.get('path')}:{crash.get('lineno')}: {crash.get('message')}")
        entries = (longrepr.get("reprtraceback") or {}).get("reprentries") or []
        if entries:
            lines.extend((entries[-1].get("data") or {}).get("lines") or [])
        return tuple(lines)
    return ()


@dataclass
class _Row:
    """A setup or test row while its stage is read: identity, start and the lines it owns.

    Attributes:
        id: (stage, kind, name, occurrence), stable across a re-parse.
        kind: "setup" or "test".
        name: The fixture name or pytest node id.
        started: The marker's time; None for a row with no marker.
        lines: The lines the row owns.
    """

    id: tuple[str, str, str, int]
    kind: str
    name: str
    started: datetime | None
    lines: list[str] = field(default_factory=list)


class _StageBuilder:
    """Collects one stage's markers and lines while a log is read, then builds its `Stage`.

    Attributes:
        name: The stage name.
        state: The stage's state so far; "not-started" until its marker.
        started: The `started` marker's time.
        ended: The result marker's time.
        sha: The commit a passed `checkout` resolved.
        lines: Output lines that belong to no row.
        rows: The setup and test rows, in marker order.
    """

    name: str
    state: str
    started: datetime | None
    ended: datetime | None
    sha: str | None
    lines: list[str]
    rows: list[_Row]

    def __init__(self, name: str) -> None:
        """An empty builder for the stage `name`.

        Args:
            name: The stage name.
        """
        self.name = name
        self.state = "not-started"
        self.started = self.ended = self.sha = self._row = None
        self.lines, self._queued, self.rows = [], [], []
        self._emitted, self._seen = set(), {}

    def start(self, at: datetime) -> None:
        """Record the stage's `started` marker; lines belong to the stage until a row opens.

        Args:
            at: The marker's time.
        """
        self.state, self.started, self._row = "open", at, None

    def finish(self, result: str, at: datetime, sha: str | None) -> None:
        """Record the stage's result marker.

        Args:
            result: "passed", "failed", "error" or "skipped".
            at: The marker's time.
            sha: The commit a passed `checkout` resolved.
        """
        self.state, self.ended, self.sha = result, at, sha

    def queue(self, name: str) -> None:
        """Record a `test queued` marker.

        Args:
            name: The pytest node id.
        """
        self._queued.append(name)

    def add_line(self, line: str) -> None:
        """Append an output line to the open row, or to the stage's own before any row opens.

        Args:
            line: The line without its newline.
        """
        (self._row.lines if self._row else self.lines).append(line)

    def open_row(self, kind: str, name: str, at: datetime | None) -> None:
        """Add a row; one with a marker takes the lines up to the next marker.

        Args:
            kind: "setup" or "test".
            name: The fixture name or pytest node id.
            at: The marker's time; None for a queued test that never started.
        """
        key = (self.name, kind, name)
        self._seen[key] = self._seen.get(key, -1) + 1
        row = _Row((*key, self._seen[key]), kind, name, at)
        self.rows.append(row)
        if at is not None:
            self._row = row

    def start_test(self, name: str, at: datetime) -> None:
        """Record a started test: queued tests before it that never started become rows first.

        Args:
            name: The pytest node id.
            at: The marker's time.
        """
        for earlier in self._queued[: self._queued.index(name)] if name in self._queued else ():
            self._emit_unstarted(earlier)
        self._emitted.add(name)
        self.open_row("test", name, at)

    def _emit_unstarted(self, name: str) -> None:
        """Add a queued test that never started as a row with no marker and no lines.

        Args:
            name: The pytest node id.
        """
        if name not in self._emitted:
            self._emitted.add(name)
            self.open_row("test", name, None)

    def build(self, reports: list[dict[str, Any]]) -> Stage:
        """Build the `Stage`: rows in display order with their outcomes.

        A test is `open` until its teardown report, then the worst of its phases; a test with no
        marker and no report is `not-started`. A setup row takes the `when=setup` outcome of the
        next test row, and is `open` without one.

        Args:
            reports: The stage's pytest-reportlog lines.

        Returns:
            The stage.
        """
        for name in self._queued:
            self._emit_unstarted(name)
        by_node: dict[str | None, list[dict[str, Any]]] = {}
        for report in reports:
            if report.get("$report_type") == "TestReport":
                by_node.setdefault(report.get("nodeid"), []).append(report)
        sections: list[Section] = []
        for index, row in enumerate(self.rows):
            failure: tuple[str, ...] = ()
            phases = by_node.get(row.name, []) if row.kind == "test" else []
            if row.kind == "setup":
                following = next((r for r in self.rows[index + 1 :] if r.kind == "test"), None)
                setup = [r for r in by_node.get(following and following.name, []) if r["when"] == "setup"]
                outcome = setup[0]["outcome"] if setup else "open"
            elif any(r.get("when") == "teardown" for r in phases):
                outcome = max((r["outcome"] for r in phases), key=lambda o: _SEVERITY.get(o, 0))
                failure = _failure(phases) if outcome == "failed" else ()
            else:
                outcome = "open" if row.started is not None else "not-started"
            sections.append(Section(row.id, row.kind, row.name, outcome, row.started, tuple(row.lines), failure))
        started = self.state not in ("not-started", "skipped")
        progress = _progress(self.lines) if self.name == "build" and started else None
        return Stage(
            self.name,
            self.state,
            self.started,
            self.ended,
            self.sha,
            tuple(self.lines),
            tuple(sections),
            progress,
        )


def parse_run(record: str, text: str, reports: dict[str, list[dict[str, Any]]]) -> Run:
    """Read one run's `bench.log` text and suite reports into a `Run`.

    Args:
        record: The record folder's name.
        text: The whole `bench.log`; bytes after the last newline are not parsed.
        reports: The parsed `report.jsonl` lines of "host_suite" and
            "target_suite", where present.

    Returns:
        The model; a stage started and not ended is state "open".
    """
    kind = ref = pr = name = started = result = ended = current = None
    builders: dict[str, _StageBuilder] = {}

    def builder(name: str) -> _StageBuilder:
        """The builder of stage `name`, created when first met.

        Args:
            name: The stage name.

        Returns:
            The stage's builder.
        """
        if name not in builders:
            builders[name] = _StageBuilder(name)
        return builders[name]

    lines = text[: text.rindex("\n")].split("\n") if "\n" in text else []
    for line in (line.removesuffix("\r") for line in lines):
        marker = _MARKER.match(line)
        try:
            at = datetime.fromisoformat(marker["ts"]) if marker else None
        except ValueError:
            at = None
        event = marker["event"] if marker and at else ""
        if found := _RUN_STARTED.match(event):
            kind, ref, started, name = found["kind"], found["ref"], at, found["name"]
            pr = int(found["pr"]) if found["pr"] else None
        elif found := _RUN_RESULT.match(event):
            result, ended = found["result"], at
        elif (found := _STAGE_STARTED.match(event)) and found["name"] in (*STAGES, POSTED):
            current = builder(found["name"])
            assert at is not None, "an event is read only from a marker with a time"
            current.start(at)
        elif (found := _STAGE_RESULT.match(event)) and found["name"] in (*STAGES, POSTED):
            stage = builder(found["name"])
            assert at is not None, "an event is read only from a marker with a time"
            stage.finish(found["result"], at, found["sha"])
            current = None if current is stage else current
        elif current and (found := _QUEUED.match(event)):
            current.queue(found["name"])
        elif current and (found := _SETUP_STARTED.match(event)):
            current.open_row("setup", found["name"], at)
        elif current and (found := _TEST_STARTED.match(event)):
            assert at is not None, "an event is read only from a marker with a time"
            current.start_test(found["name"], at)
        elif current:
            current.add_line(line)
    names = (*STAGES, POSTED) if kind == "run" else STAGES
    stages = tuple(builder(name).build(reports.get(name, [])) for name in names)
    return Run(record, kind, ref, pr, started, result, ended, stages, name)
