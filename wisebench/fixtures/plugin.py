"""pytest plugin: the `bench_candidate`, `bench_image` and `proxy` fixtures, record and run.json.

With `BENCH_RECORD_DIR` set, each run writes `report.jsonl` and `run.json` directly into it;
without it, a run writes no record. With it set the plugin also
writes `bench:` marker lines (`test queued`, `setup`, `test started`) to stdout through
`write_mark`.
run.json holds `version`, `command_line`, `start`, `end`, `exit_status`, and each `BENCH_FIELDS`
field whose environment variable is set.
"""

import json
import os
import shlex
from collections.abc import Generator
from datetime import UTC, datetime
from importlib.metadata import version
from os import environ
from pathlib import Path
from typing import Any

import pytest

from wisebench.fixtures.proxy import proxy as proxy
from wisebench.fixtures.stash import RUN_DIR, RUN_START

_STDOUT_FD = 1

# The strftime format of a run folder's name.
TIMESTAMP = "%Y%m%dT%H%M%SZ"

# Environment variable names.
BENCH_RECORD_DIR = "BENCH_RECORD_DIR"
BENCH_SHA = "BENCH_SHA"
BENCH_TREE = "BENCH_TREE"
BENCH_SET = "BENCH_SET"
BENCH_SKIP_BUILD = "BENCH_SKIP_BUILD"

BENCH_CANDIDATE_OPTION = "--bench-candidate"
BENCH_IMAGE_OPTION = "--bench-image"

# run.json field name -> environment variable name.
BENCH_FIELDS = {
    "test_commit": BENCH_SHA,
    "set": BENCH_SET,
    "skip_build": BENCH_SKIP_BUILD,
}

# Exit status substituted for pytest's own when the session reports any error: a collection
# error, or a fixture erroring during setup or teardown.
SETUP_ERROR_EXIT_STATUS = 90


def write_mark(fd: int, event: str) -> None:
    """Append one `bench: <iso> <event>` line to the file behind `fd`.

    A leading newline goes first if the file does not already end in one.

    Args:
        fd: A file descriptor open for reading and appending.
        event: The marker's text after the timestamp.
    """
    size = os.fstat(fd).st_size
    if size and os.pread(fd, 1, size - 1) != b"\n":
        os.write(fd, b"\n")
    timestamp = datetime.now(UTC).isoformat(timespec="seconds")
    os.write(fd, f"bench: {timestamp} {event}\n".encode())


def _run_dir() -> Path | None:
    """The directory this run's records go in.

    Returns:
        pathlib.Path | None: `BENCH_RECORD_DIR`, or `None` outside a job.
    """
    record_dir = environ.get(BENCH_RECORD_DIR)
    return Path(record_dir) if record_dir else None


def pytest_addoption(parser: pytest.Parser) -> None:
    """Registers the --bench-candidate and --bench-image command-line options.

    Args:
        parser: pytest's own command-line parser.
    """
    parser.addoption(BENCH_CANDIDATE_OPTION, default=None)
    parser.addoption(BENCH_IMAGE_OPTION, default=None)


@pytest.fixture(scope="session")
def bench_candidate(request: pytest.FixtureRequest) -> str | None:
    """The commit this run built, or `None` without one.

    A layer's own session fixture reads this to install the candidate on the board.

    Args:
        request: The requesting test's fixture request.

    Returns:
        str | None: The commit this run built from, or `None` outside a built run.
    """
    return request.config.getoption(BENCH_CANDIDATE_OPTION)


@pytest.fixture(scope="session")
def bench_image(request: pytest.FixtureRequest) -> Path | None:
    """The kept image of the commit under test, or `None` without one.

    A layer's own session fixture reads this to install the image on the board.

    Args:
        request: The requesting test's fixture request.

    Returns:
        pathlib.Path | None: The kept image file, or `None` outside a built run.
    """
    value = request.config.getoption(BENCH_IMAGE_OPTION)
    return None if value is None else Path(value)


@pytest.hookimpl(tryfirst=True)
def pytest_configure(config: pytest.Config) -> None:
    """Sets the run's start and folder and, inside a job, points pytest-reportlog at its report.

    Args:
        config: The session's pytest configuration.
    """
    config.stash[RUN_START] = datetime.now(UTC)
    run_dir = _run_dir()
    config.stash[RUN_DIR] = run_dir
    if run_dir is not None:
        config.option.report_log = str(run_dir / "report.jsonl")


def pytest_sessionfinish(session: pytest.Session, exitstatus: int | pytest.ExitCode) -> None:
    """Substitutes SETUP_ERROR_EXIT_STATUS on any session error, then inside a job writes run.json.

    Args:
        session: The finished session.
        exitstatus: pytest's own exit status for the session.
    """
    config = session.config
    terminalreporter = config.pluginmanager.get_plugin("terminalreporter")
    if terminalreporter is not None and terminalreporter.stats.get("error"):
        session.exitstatus = SETUP_ERROR_EXIT_STATUS
    run_dir = config.stash[RUN_DIR]
    if run_dir is None:
        return
    run_dir.mkdir(parents=True, exist_ok=True)
    data = {
        "version": version("wisebench"),
        "command_line": shlex.join(config.invocation_params.args),
        "start": config.stash[RUN_START].isoformat(),
        "end": datetime.now(UTC).isoformat(),
        "exit_status": int(session.exitstatus),
    }
    for field, env_name in BENCH_FIELDS.items():
        value = environ.get(env_name)
        if value is not None:
            data[field] = value
    (run_dir / "run.json").write_text(json.dumps(data) + "\n")


def pytest_collection_finish(session: pytest.Session) -> None:
    """With BENCH_RECORD_DIR set, marks each test the session will run as queued.

    Args:
        session: The session whose collection finished.
    """
    if session.config.stash[RUN_DIR] is not None:
        for item in session.items:
            write_mark(_STDOUT_FD, f"test queued {item.nodeid}")


@pytest.hookimpl(wrapper=True)
def pytest_fixture_setup(fixturedef: pytest.FixtureDef, request: pytest.FixtureRequest) -> Generator[None, Any, Any]:
    """With BENCH_RECORD_DIR set, marks the setup of each fixture that takes `bench_candidate`.

    Args:
        fixturedef: The fixture being set up.
        request: The request that needs it.

    Returns:
        The wrapped fixture setup's result, passed through.
    """
    if request.config.stash[RUN_DIR] is not None and "bench_candidate" in fixturedef.argnames:
        write_mark(_STDOUT_FD, f"setup {fixturedef.argname} started")
    return (yield)


@pytest.hookimpl(wrapper=True)
def pytest_runtest_call(item: pytest.Item) -> Generator[None, Any, Any]:
    """With BENCH_RECORD_DIR set, marks the test whose body is about to run.

    Args:
        item: The test about to run.

    Returns:
        The wrapped test call's result, passed through.
    """
    if item.config.stash[RUN_DIR] is not None:
        write_mark(_STDOUT_FD, f"test started {item.nodeid}")
    return (yield)
