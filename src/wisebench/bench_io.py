"""Everything the watch view reads and changes of one board: its records, state and queue.

Writes go through `Queue` and `bench_state` only; nothing here takes a lock or runs git.
"""

import subprocess
from datetime import UTC, datetime

from wisebench import bench_state
from wisebench.clone import locate
from wisebench.places import Place
from wisebench.queue import Queue
from wisebench.records import Records
from wisebench.rules import Seen


class BenchIO:
    """The records, the state and the queue of one board.

    Args:
        board (str): The board's name.

    Attributes:
        board (str): The board's name.
        checkout (pathlib.Path): The board's layer checkout.
        directory (pathlib.Path): The board's records directory.
        records (Records): Its records.
        queue (Queue): The board's queue; it reads the merge queue only once `entries` has found
            the board tagged `ci`.
        unit (str): The board's run unit, `bench-run@<board>`.
    """

    def __init__(self, board):
        """Open the board's records and queue.

        Args:
            board (str): The board's name.

        Raises:
            ValueError: `board` is not a board.
        """
        self.board = board
        self.checkout, self.directory = locate(board)
        self.records = Records(self.directory)
        self.queue, self.unit = Queue(self.checkout, self.directory), bench_state.unit(board)
        self._asked = False

    def entries(self):
        """List what waits on the board: its hand entries, and the merge queue if it is a CI board.

        The board's place is asked for its tags once, on the first call.

        Returns:
            list[dict]: As `Queue.entries`.

        Raises:
            wisebench.bench_test.BenchFailure: labgrid could not be asked.
        """
        if not self._asked:
            tags = Place(self.board).tags()
            self.queue.ci_machine = tags.get("machine") if tags.get("ci") == "yes" else None
            self._asked = True
        return self.queue.entries()

    def look(self):
        """Read the records, the bench and `DISABLED`.

        Returns:
            Seen: What was read.
        """
        runs = self.records.runs()
        newest = runs[0] if runs else None
        bench = bench_state.read_bench(self.directory, newest, self.unit)
        try:
            stopped = (self.directory / bench_state.DISABLED).read_text(errors="replace")
        except OSError:
            stopped = ""
        now = datetime.now(UTC) if bench.live else None
        return Seen(runs, bench, stopped, now, self.directory.name)

    def queue_run(self, source, ref):
        """Queue a run by hand.

        Args:
            source (str | None): The directory to resolve `ref` in.
            ref (str): The ref.

        Returns:
            str: What was queued, or that `ref` does not resolve.
        """
        try:
            entry, sha, _ = self.queue.add(ref, None, False, [], source)
        except subprocess.CalledProcessError:
            return f"{ref} does not resolve to a commit"
        return f"queued {entry} {sha[:7]}"

    def remove(self, entry):
        """Remove a hand-queued run.

        Args:
            entry (int): Its id.

        Returns:
            str: Whether it was there.
        """
        gone = self.queue.remove(entry)
        return f"removed queued run {entry}" if gone else f"no queued run {entry}"

    def disable(self):
        """Stop the run timer.

        Returns:
            str: What came of it.
        """
        return bench_state.stop_timer(self.unit) or "bench disabled"

    def enable(self):
        """Clear `DISABLED` and start the run timer.

        Returns:
            str: What came of it.
        """
        return bench_state.enable(self.directory, self.unit) or "bench enabled"
