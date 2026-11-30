"""Everything the watch view reads and changes of one board: its records, state and line.

Writes start runs, cancel reservations and change `bench_state`; nothing here takes a lock.
"""

from datetime import UTC, datetime

from wisebench import bench_run, bench_state, git_adapter
from wisebench.check import Check
from wisebench.clone import locate
from wisebench.config import Config, settings_path
from wisebench.errors import BenchFailure
from wisebench.labgrid_adapter import Place
from wisebench.records import Records
from wisebench.rules import Seen


def _entry(name, holds, created, record, titles):
    """One run in a board's line, as `rules.queue` reads an entry.

    Args:
        name (str): The run's labgrid name.
        holds (bool): It holds the board.
        created (float | None): When its reservation was made; None for a holder that has none.
        record (Run | None): The run's record, found by its name.
        titles (dict[int, str]): The merge queue's title of each PR.

    Returns:
        dict: A hand entry for a `hand-` run or a name that is not a run's, a merge entry for a
        `ci-` run.
    """
    kind, sha = bench_run.parse_run_name(name) or ("test", "")
    if kind == "run":
        pr = record.pr if record else None
        return {
            "kind": "run",
            "name": name,
            "pr": pr,
            "title": titles.get(pr, ""),
            "sha": sha,
            "holds": holds,
        }
    added = datetime.fromtimestamp(created, UTC).isoformat() if created else None
    ref = record.ref if record and record.ref else name
    return {"kind": "test", "name": name, "ref": ref, "sha": sha, "added": added, "holds": holds}


class BenchIO:
    """The records, the state and the line of one board.

    Args:
        board (str): The board's name.

    Attributes:
        board (str): The board's name.
        checkout (pathlib.Path): The board's layer checkout.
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
        self.checkout, self.directory = locate(board)
        self.records = Records(self.directory)
        self.unit = bench_state.read_run_unit()

    def entries(self):
        """List the runs in the board's line: the one that holds it, then those that wait.

        Returns:
            list[dict]: Entries as `rules.queue` reads them.

        Raises:
            wisebench.errors.BenchFailure: labgrid could not be asked.
        """
        place = Place(self.board)
        holder = place.holder()
        line = place.line()
        records = {run.name: run for run in self.records.runs() if run.name}
        prs = [records[name].pr for name, _ in line if name in records and records[name].pr]
        titles = self._titles() if prs else {}
        return [
            _entry(name, name == holder, created, records.get(name), titles)
            for name, created in line
        ]

    def _titles(self):
        """The title of each PR in the merge queue.

        Raises:
            wisebench.errors.BenchFailure: labgrid could not be asked.
            ValueError: The settings file has no `[github]` table.
        """
        config = Config.load(self.checkout / "bench.toml", settings_path())
        machine = Place(self.board).tags()["machine"]
        return {e["pr"]: e["title"] for e in Check.for_machine(config, machine).merge_queue()}

    def look(self):
        """Read the records, the bench and `DISABLED`.

        Returns:
            Seen: What was read.
        """
        runs = self.records.runs()
        live = self._holding([run for run in runs if bench_state.is_live(run)])
        bench = bench_state.read_bench(self.directory, live, self.unit)
        try:
            stopped = (self.directory / bench_state.DISABLED).read_text(errors="replace")
        except OSError:
            stopped = ""
        now = datetime.now(UTC) if bench.live else None
        return Seen(runs, bench, stopped, now, self.directory.name, live)

    def _holding(self, live):
        """The live run to follow: the one whose name holds the board when several are live.

        Args:
            live (list[Run]): The live runs, newest first.

        Returns:
            Run | None: The only live run, else the one that holds the board, else the newest;
            None with no live run. labgrid is asked only when several are live.
        """
        if len(live) < 2:
            return live[0] if live else None
        try:
            holder = Place(self.board).holder()
        except BenchFailure:
            holder = None
        return next((run for run in live if run.name == holder), live[0])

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
        except (BenchFailure, OSError) as exc:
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
