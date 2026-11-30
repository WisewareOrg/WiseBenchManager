"""A job's run record: it names the job's own pid, from the moment the job starts."""

from helpers import BOARD
from labgrid_helpers import eventually
from test_job import finished, start


def started_line(bench, board=BOARD):
    """The `run started` marker line of the board's newest run."""
    text = bench.log_text(board)
    return next(line for line in text.splitlines() if " run started " in line)


def alive(pid):
    import os

    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    return True


def test_a_job_records_its_run_and_its_own_pid_as_soon_as_it_starts_before_it_waits_in_any_line(
    bench,
):
    bench.coordinator.acquire("build", "interactive")
    sha = bench.commit()

    start(bench, sha)

    eventually(lambda: len(bench.runs(BOARD)) == 1, "the job's run folder exists while it waits")
    line = started_line(bench)
    assert line.endswith(tuple(f"pid={pid}" for pid in bench.processes())), line
    pid = int(line.rsplit("pid=", 1)[1])
    assert alive(pid)
    assert "kind=test" in line


def test_the_pid_of_a_job_that_has_ended_is_no_longer_alive_and_its_record_stays(bench):
    sha = bench.commit()

    start(bench, sha)
    finished(bench)

    line = started_line(bench)
    assert not alive(int(line.rsplit("pid=", 1)[1]))
    assert "run passed" in bench.log_text(BOARD)
