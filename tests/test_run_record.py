"""A run's record names the run's own pid, from the moment the run starts."""

import os
import re

from helpers import BOARD
from labgrid_helpers import eventually
from test_run import start
from toy import name_of


def started_line(bench, board=BOARD):
    """The `run started` marker line of the board's newest run."""
    text = bench.log_text(board)
    return next(line for line in text.splitlines() if " run started " in line)


def alive(pid):
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    return True


def test_a_run_records_its_run_and_its_own_pid_as_soon_as_it_starts_before_it_waits_in_any_line(
    bench,
):
    bench.coordinator.acquire("build", "interactive")
    sha = bench.commit()

    start(bench, sha)

    eventually(lambda: len(bench.runs(BOARD)) == 1, "the run's folder exists while it waits")
    line = started_line(bench)
    pid = int(re.search(r" pid=(\d+) name=", line).group(1))
    assert pid in bench.processes(), line
    assert alive(pid)
    assert line.endswith(f" name={name_of('hand', BOARD, sha)}-{pid}"), line
    assert "kind=test" in line
