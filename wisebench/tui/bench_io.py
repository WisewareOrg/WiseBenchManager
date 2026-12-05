"""Everything the watch view reads and changes about one board: its records, labgrid and its state.

Writes go through `bench_run`, `labgrid_adapter` and `bench_state` only; nothing here takes a lock.
"""

import subprocess
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from wisebench.lab import bench_run, bench_state, bench_test, labgrid_adapter, state
from wisebench.tui.records import Records
from wisebench.tui.rules import Seen


class BenchIO:
    """One board's records, its waiting jobs and its state.

    Attributes:
        root: The bench's state folder.
        board: The board's name.
        directory: The board's records directory.
        checkout: The board's checkout, where its jobs test.
        records: Its records.
        unit: The `[run] unit` of the settings file.
    """

    root: Path
    board: str
    directory: Path
    checkout: Path
    records: Records
    unit: str | None

    def __init__(self, root: Path, board: str) -> None:
        """Open the board's records.

        Args:
            root: The bench's state folder.
            board: The board's name.
        """
        folder = state.board(root, board)
        self.root, self.board = root, board
        self.directory, self.checkout = folder / "records", folder / "checkout"
        self.records, self.unit = Records(self.directory), bench_state.read_run_unit()

    def look(self) -> Seen:
        """Read the records, the board's holder and `DISABLED`.

        The board's run is the record with no result line whose name holds the board's place; it
        goes first. A holder that could not be read raises `LabgridError`.

        Returns:
            What was read.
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

    def jobs(self) -> list[dict[str, str]]:
        """The jobs of the board that wait, in the builder's line or in its own.

        Returns:
            Per job, the board's line first and then the builder's, each in the order
            labgrid serves them: `kind` ("test" or "run"), `token`, `name`, `sha` (its sha7) and
            `added` (when it was reserved, ISO 8601).
        """
        own = labgrid_adapter.waiting(self.board)
        builder: list[labgrid_adapter.Waiter] = []
        for each in labgrid_adapter.waiting("build"):
            kind, sha = bench_run.parse_name(each.user)
            if bench_run.job_name(kind, self.board, sha) == each.user:
                builder.append(each)
        rows: list[dict[str, str]] = []
        for each in [*own, *builder]:
            kind, sha = bench_run.parse_name(each.user)
            added = datetime.fromtimestamp(each.created, UTC).isoformat()
            rows.append({"kind": kind, "token": each.token, "name": each.user, "sha": sha, "added": added})
        return rows

    def preview(self, ref: str, source: str | None = None) -> dict[str, Any]:
        """What a job of `ref` would run on the board.

        Args:
            ref: The ref.
            source: The directory to resolve `ref` in.

        Returns:
            `bench_test.preview`'s `{sha, subject, clean}`.
        """
        return bench_test.preview(self.checkout, ref, source)

    def queue_run(self, source: str | None, ref: str) -> str:
        """Start a job on the board by hand.

        Args:
            source: The directory to resolve `ref` in.
            ref: The ref.

        Returns:
            What was started, or that `ref` does not resolve.
        """
        try:
            name, sha = bench_run.start_by_hand(self.root, self.board, ref, source)
        except subprocess.CalledProcessError:
            return f"{ref} does not resolve to a commit"
        return f"started {name} {sha[:7]}"

    def remove(self, token: str, name: str) -> str:
        """Cancel a waiting job's reservation.

        Args:
            token: The reservation's token.
            name: The job's labgrid name, for the message.

        Returns:
            Whether it was waiting.
        """
        gone = labgrid_adapter.cancel(token)
        return f"removed waiting job {name}" if gone else f"no waiting job {name}"

    def disable(self) -> str:
        """Stop the CI timer.

        Returns:
            What came of it.
        """
        return bench_state.stop_timer(self.unit) or "bench disabled"

    def enable(self) -> str:
        """Clear the board's `DISABLED` and start the CI timer.

        Returns:
            What came of it.
        """
        return bench_state.enable(self.directory, self.unit) or f"{self.board} enabled"
