"""Everything the watch view reads and changes of one board: its records, state and line.

Writes start runs, cancel reservations and change `bench_state`; nothing here takes a lock.
"""

import re
from datetime import UTC, datetime

from wisebench import bench_run, bench_state, bench_test, git_adapter
from wisebench.clone import locate
from wisebench.labgrid_adapter import Place
from wisebench.records import Records
from wisebench.rules import Seen

_RUN_NAME = re.compile(r"(hand|ci)-.+-([0-9a-f]{7})")


def _entry(name, holds):
    """One run in a board's line, as `rules.queue` reads an entry.

    Args:
        name (str): The run's labgrid name.
        holds (bool): It holds the board.

    Returns:
        dict: A hand entry for a `hand-` run or a name that is not a run's, a merge entry for a
        `ci-` run.
    """
    found = _RUN_NAME.fullmatch(name)
    kind, sha = found.groups() if found else ("hand", "")
    if kind == "ci":
        return {
            "kind": "run",
            "pr": None,
            "title": "",
            "label": name,
            "name": name,
            "sha": sha,
            "holds": holds,
        }
    return {"kind": "test", "id": name, "ref": name, "name": name, "sha": sha, "holds": holds}


class BenchIO:
    """The records, the state and the line of one board.

    Args:
        board (str): The board's name.

    Attributes:
        board (str): The board's name.
        directory (pathlib.Path): The board's records directory.
        records (Records): Its records.
        unit (str | None): The `[run] unit` of the settings file.
    """

    def __init__(self, board):
        """Open the board's records.

        Args:
            board (str): The board's name.

        Raises:
            ValueError: `board` is not a board.
        """
        self.board = board
        _, self.directory = locate(board)
        self.records = Records(self.directory)
        self.unit = bench_state.read_run_unit()

    def entries(self):
        """List the runs in the board's line: the one that holds it, then those that wait.

        Returns:
            list[dict]: Entries as `rules.queue` reads them.

        Raises:
            wisebench.bench_test.BenchFailure: labgrid could not be asked.
        """
        place = Place(self.board)
        holder = place.holder()
        return [_entry(name, name == holder) for name in [holder, *place.waiters()] if name]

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

    def preview(self, ref, source):
        """Describe what `:run` of `ref` would start.

        Args:
            source (str | None): The directory to resolve `ref` in.
            ref (str): The ref.

        Returns:
            dict: As `git_adapter.preview`.
        """
        return git_adapter.preview(ref, source)

    def start(self, source, ref):
        """Start a hand run, as `bench test` does.

        Args:
            source (str | None): The directory to resolve `ref` in.
            ref (str): The ref.

        Returns:
            str: The run started, or why it was not.
        """
        try:
            name, sha = bench_run.start_hand_run(self.board, ref, source)
        except (bench_test.BenchFailure, OSError) as exc:
            return str(exc)
        return f"started {name} {sha[:7]}"

    def remove(self, name):
        """Cancel the reservation of a run that waits for the board.

        Args:
            name (str): The run's labgrid name.

        Returns:
            str: Whether it was waiting.
        """
        place = Place(self.board)
        if place.holder() == name:
            return f"{name} holds {self.board}"
        gone = place.cancel(name)
        return f"cancelled {name}" if gone else f"{name} is not waiting for {self.board}"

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
