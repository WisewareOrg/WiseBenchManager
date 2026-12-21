"""A stand-in for labgrid: what `labgrid_adapter` would answer, without a coordinator.

`install` puts it in place of `labgrid_adapter.holder`, `waiting`, `cancel`, `tags` and `line`, each
an autospec of the real function, so a call the real one would refuse fails here too. Every answer
it gives is backed against a real coordinator in `tests/contract/test_labgrid_adapter.py`, and
`line` raising `Cancelled` when its reservation is cancelled by the system tier's cancel case.
"""

import contextlib
import getpass
import os
import threading
from unittest import mock

from wisebench.lab import labgrid_adapter
from wisebench.lab.labgrid_adapter import Cancelled, LabgridError, Waiter

ANSWERS = ("holder", "waiting", "cancel", "tags", "line")
PATIENCE = 30


class Labgrid:
    """Each place's tags and holder, each place's line, and whether labgrid is down.

    Takes the changes a test makes to labgrid under the names `bench_host.Coordinator` gives them
    (`create_place`, `hold`, `release`, `stop`). Thread-safe: a test may hold a place, then release
    it from another thread while `line` waits for it.

    Attributes:
        entries (list[str]): The place of each `line` entered, in order.
    """

    def __init__(self):
        self.places, self.holders, self.lines, self.entries = {}, {}, [], []
        self.down, self.made = False, 0
        self._changed = threading.Condition()

    def _answering(self):
        """Raise `LabgridError` while labgrid is down."""
        if self.down:
            raise LabgridError("the coordinator is down")

    def _changing(self):
        """Wake whoever waits on a change; called holding the lock."""
        self._changed.notify_all()

    def create_place(self, name, **tags):
        """Make place `name`, tagged as given."""
        with self._changed:
            self.places[name] = dict(tags)
            self._changing()

    def holder(self, place):
        """The user holding `place`, None when it is free."""
        with self._changed:
            self._answering()
            return self.holders.get(place)

    def tags(self):
        """Every place's tags, by name."""
        with self._changed:
            self._answering()
            return {name: dict(tags) for name, tags in self.places.items()}

    def waiting(self, place):
        """`place`'s line of `Waiter`s, highest priority first and then oldest."""
        with self._changed:
            self._answering()
            line = sorted(
                (-prio, each.created, each) for where, prio, each in self.lines if where == place
            )
            return [each for *_, each in line]

    def cancel(self, token):
        """Take `token` out of its line; whether it was there."""
        with self._changed:
            self._answering()
            gone = self._take_out(token)
            self._changing()
            return gone

    def _take_out(self, token):
        """Remove the reservation `token`; whether it was there."""
        kept = [each for each in self.lines if each[2].token != token]
        gone, self.lines = len(kept) < len(self.lines), kept
        return gone

    def _waits(self, token):
        """Whether the reservation `token` is in its line."""
        return any(each.token == token for *_, each in self.lines)

    @contextlib.contextmanager
    def line(self, place, prio, on_wait=None):
        """Wait in `place`'s line until it is free, hold it, and release it on the way out.

        The holder is this process's labgrid user, `LG_USERNAME`. `on_wait` is called once if the
        place is held when the line is joined.

        Raises:
            LabgridError: labgrid is down when the line is joined, or when the place is released.
            Cancelled: The reservation was cancelled, or labgrid went down, while waiting.
        """
        user = os.environ.get("LG_USERNAME") or getpass.getuser()
        with self._changed:
            token = self.reserve(place, user, prio)
            try:
                if place in self.holders and on_wait is not None:
                    on_wait()
                settled = self._changed.wait_for(
                    lambda: self.down or not self._waits(token) or place not in self.holders,
                    PATIENCE,
                )
                assert settled, f"{place} was still held after {PATIENCE} s in its line"
                if not self._waits(token):
                    raise Cancelled(f"reservation {token} was cancelled")
                if self.down:
                    raise Cancelled("the coordinator went away while waiting")
                self.holders[place] = user
                self.entries.append(place)
                self._changing()
            except BaseException:
                self._take_out(token)
                raise
        try:
            yield
        finally:
            with self._changed:
                self._take_out(token)
                self._changing()
                self._answering()
                self.holders.pop(place, None)

    def hold(self, place, user="someone"):
        """`user` holds `place`."""
        with self._changed:
            self.holders[place] = user
            self._changing()

    def release(self, place, user="someone"):
        """`user`, who held `place`, releases it."""
        with self._changed:
            assert self.holders.pop(place, None) == user, f"{user} held {place}"
            self._changing()

    def stop(self):
        """Labgrid goes down."""
        with self._changed:
            self.down = True
            self._changing()

    def reserve(self, place, user, prio):
        """`user` waits for `place` at `prio`; the reservation's token."""
        with self._changed:
            self._answering()
            self.made += 1
            waiter = Waiter(f"T{self.made}", user, float(self.made))
            self.lines.append((place, prio, waiter))
            self._changing()
            return waiter.token

    def tokens(self):
        """The token of every reservation, oldest first."""
        with self._changed:
            return [each.token for *_, each in self.lines]

    def wait_for(self, holds):
        """Block until `holds()` is true, rechecked on every change; fail after `PATIENCE`."""
        with self._changed:
            assert self._changed.wait_for(holds, PATIENCE), f"no change made {holds} true"


def install(monkeypatch):
    """Answer `labgrid_adapter`'s calls from a new `Labgrid` until the test ends.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores the real functions at teardown.

    Returns:
        Labgrid: The stand-in.
    """
    labgrid = Labgrid()
    for name in ANSWERS:
        real = getattr(labgrid_adapter, name)
        monkeypatch.setattr(
            labgrid_adapter, name, mock.create_autospec(real, side_effect=getattr(labgrid, name))
        )
    return labgrid
