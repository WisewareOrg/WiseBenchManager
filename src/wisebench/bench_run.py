"""BenchRun: one `bench run` cycle -- the next queue entry, through `BenchTest`."""

import sys
from datetime import UTC, datetime

from wisebench.bench_state import DISABLED, stop_timer, unit
from wisebench.bench_test import BenchFailure, BenchTest, CandidateFailure
from wisebench.check import Check
from wisebench.queue import Queue


class BenchRun:
    """One `bench run` cycle of one board: the next queue entry, through `BenchTest` in-process.

    Holds the checkout, the loaded `Config`, the result directory, where `DISABLED` sits and
    every run's folder goes, and the board's labgrid `Place`, which `BenchTest` holds for the
    target suite. A merge-queue entry's verdict is posted by `BenchTest`'s
    `posted` stage, through a callable this class passes to `BenchTest.run`; a run queued by hand
    posts nothing.
    """

    def __init__(self, checkout, config, result_dir, place):
        """Bind one BenchRun to a board's checkout, configuration, records and place.

        Args:
            checkout (pathlib.Path): The layer's clone this run reads the queue against,
                and tests.
            config (wisebench.config.Config): the configuration, already loaded.
            result_dir (pathlib.Path): The records directory: `DISABLED` sits in it and every run's
                folder goes in it; the CLI's own value.
            place (wisebench.places.Place): The board's place; its name is the board's, and
                `bench-run@<name>`'s timer is what this run stops on the bench's own failure.
        """
        self.checkout = checkout
        self.config = config
        self._result_dir = result_dir
        self._place = place

    def run(self, lg_env):
        """Execute one cycle: release a stale hold, take the next queue entry and run it.

        A hold of the place under the board's own name is stale at this point, and is released.
        The place's `ci` tag says whether the merge queue is read; its `machine` tag names the
        check and goes to the hooks.

        An entry of kind `test` (queued by hand) is recorded as `kind=test` and posts nothing; a
        candidate failure in it is not a bench fault. A merge-queue entry's verdict is posted.

        Args:
            lg_env (str): Path to the board's labgrid env file, passed through to
                `BenchTest.run`.

        Raises:
            Exception: A failure that is this runner's own, not the candidate's -- the
                `DISABLED` marker is written and the board's timer stopped first, then
                this is re-raised as-is so the CLI exits 2.
        """
        disabled_path = self._result_dir / DISABLED
        if disabled_path.exists():
            print("bench run: disabled, see DISABLED")
            return

        try:
            self._place.release_stale()
            tags = self._place.tags()
            if "machine" not in tags:
                raise BenchFailure(f"place {self._place.name} has no machine tag")
            machine = tags["machine"]
            ci_machine = machine if tags.get("ci") == "yes" else None
            entry = Queue(self.checkout, self._result_dir, ci_machine).take()
            if entry is None:
                print("bench run: no job")
                return
            if entry["kind"] == "test":
                self._run_hand(entry, lg_env, machine)
                return
            sha, pr = entry["sha"], entry["pr"]

            check = Check.for_machine(self.config, machine)

            def post(failure, run_dir):
                """Post the check: success without a failure, else failure with its first line.

                Args:
                    failure (CandidateFailure | None): What failed the candidate; None if it passed.
                    run_dir (pathlib.Path): The run's folder, whose path under the clone is posted.
                """
                summary = f"{self._result_dir.name}/{run_dir.name}"
                if failure is None:
                    check.post(sha, "success", "PASS", summary)
                else:
                    check.post(sha, "failure", str(failure).splitlines()[0], summary)

            try:
                BenchTest(
                    self.checkout,
                    sha,
                    None,
                    result_dir=self._result_dir,
                    kind=entry["kind"],
                    pr=pr,
                    place=self._place,
                    machine=machine,
                ).run(lg_env, [], post=post)
            except CandidateFailure:
                return
        except Exception as exc:
            disabled_path.parent.mkdir(parents=True, exist_ok=True)
            reason = str(exc).splitlines()[0] if str(exc) else ""
            disabled_path.write_text(f"{datetime.now(UTC).isoformat()}\n{reason}\n")
            failure = stop_timer(unit(self._place.name))
            if failure:
                print(f"bench run: {failure}", file=sys.stderr)
            raise

    def _run_hand(self, entry, lg_env, machine):
        """Run a hand entry as `kind=test`: its queued sha and options, nothing posted.

        A candidate failure is recorded by `BenchTest` and ends the run normally.
        """
        hand = BenchTest(
            self.checkout,
            entry["ref"],
            entry["set"],
            result_dir=self._result_dir,
            skip_build=entry["skip_build"],
            kind=entry["kind"],
            sha=entry["sha"],
            place=self._place,
            machine=machine,
        )
        try:
            hand.run(lg_env, entry["args"])
        except CandidateFailure:
            return
