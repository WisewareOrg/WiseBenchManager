"""Everything the watch view reads and changes about one board: its records, labgrid and its state.

Writes go through `bench_run`, `labgrid_adapter` and `bench_state` only; nothing here takes a lock.
"""

import subprocess
from datetime import UTC, datetime

from wisebench.lab import bench_run, bench_state, bench_test, clone, labgrid_adapter
from wisebench.tui.records import Records
from wisebench.tui.rules import Seen


class BenchIO:
    """One board's records, its waiting jobs and its state.

    Args:
        root (pathlib.Path): The clone, the bench's state folder.
        board (str): The board's name.

    Attributes:
        board (str): The board's name.
        directory (pathlib.Path): The board's records directory.
        checkout (pathlib.Path): The board's checkout, where its jobs test.
        records (Records): Its records.
        unit (str | None): The `[run] unit` of the settings file.
    """

    def __init__(self, root, board):
        """Open the board's records.

        Args:
            root (pathlib.Path): The clone, the bench's state folder.
            board (str): The board's name.
        """
        folder = clone.board(root, board)
        self.root, self.board = root, board
        self.directory, self.checkout = folder / "records", folder / "checkout"
        self.records, self.unit = Records(self.directory), bench_state.read_run_unit()

    def look(self):
        """Read the records, the board's holder and `DISABLED`.

        The board's run is the record with no result line whose name holds the board's place; it
        goes first.

        Returns:
            Seen: What was read.

        Raises:
            LabgridError: The board's holder could not be read.
        """
        runs = self.records.runs()
        holder = labgrid_adapter.holder(self.board)
        live = next((run for run in runs if run.result is None and run.name == holder), None)
        if live and runs[0] is not live:
            runs = [live, *(run for run in runs if run is not live)]
        newest = runs[0] if runs else None
        users = {holder} if holder else set()
        bench = bench_state.read_bench(self.directory, newest, self.unit, users)
        try:
            stopped = (self.directory / bench_state.DISABLED).read_text(errors="replace")
        except OSError:
            stopped = ""
        now = datetime.now(UTC) if bench.live else None
        return Seen(runs, bench, stopped, now, self.directory.name)

    def jobs(self):
        """The jobs of the board that wait, in the builder's line or in its own.

        Returns:
            list[dict]: Per job, the board's line first and then the builder's, each in the order
            labgrid serves them: `kind` ("test" or "run"), `token`, `name`, `sha` (its sha7) and
            `added` (when it was reserved, ISO 8601).
        """
        own = labgrid_adapter.waiting(self.board)
        builder = []
        for each in labgrid_adapter.waiting("build"):
            kind, sha = bench_run.parse_name(each.user)
            if bench_run.job_name(kind, self.board, sha) == each.user:
                builder.append(each)
        rows = []
        for each in [*own, *builder]:
            kind, sha = bench_run.parse_name(each.user)
            added = datetime.fromtimestamp(each.created, UTC).isoformat()
            rows.append(
                {"kind": kind, "token": each.token, "name": each.user, "sha": sha, "added": added}
            )
        return rows

    def preview(self, ref, source=None):
        """What a job of `ref` would run on the board.

        Args:
            ref (str): The ref.
            source (str | None): The directory to resolve `ref` in.

        Returns:
            dict: `bench_test.preview`'s `{sha, subject, clean}`.
        """
        return bench_test.preview(self.checkout, ref, source)

    def queue_run(self, source, ref):
        """Start a job on the board by hand.

        Args:
            source (str | None): The directory to resolve `ref` in.
            ref (str): The ref.

        Returns:
            str: What was started, or that `ref` does not resolve.
        """
        try:
            name, sha = bench_run.start_by_hand(self.root, self.board, ref, source)
        except subprocess.CalledProcessError:
            return f"{ref} does not resolve to a commit"
        return f"started {name} {sha[:7]}"

    def remove(self, token, name):
        """Cancel a waiting job's reservation.

        Args:
            token (str): The reservation's token.
            name (str): The job's labgrid name, for the message.

        Returns:
            str: Whether it was waiting.
        """
        gone = labgrid_adapter.cancel(token)
        return f"removed waiting job {name}" if gone else f"no waiting job {name}"

    def disable(self):
        """Stop the CI timer.

        Returns:
            str: What came of it.
        """
        return bench_state.stop_timer(self.unit) or "bench disabled"

    def enable(self):
        """Clear the board's `DISABLED` and start the CI timer.

        Returns:
            str: What came of it.
        """
        return bench_state.enable(self.directory, self.unit) or f"{self.board} enabled"
