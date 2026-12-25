"""A mock of labgrid: what `labgrid_adapter` would answer, without a coordinator.

`install` puts it in place of `labgrid_adapter.holder`, `waiting`, `cancel`, `tags` and `line`, each
an autospec of the real function, so a call the real one would refuse fails here too. Every answer
it gives is one `tests/contract/labgrid_adapter_test.py` observes from a real coordinator, in the
class named for that call; `line` raising `ReservationCancelledError` when its reservation is cancelled is observed
by the system tier's cancelled waiting job.

Where the mock cannot say what labgrid does, it fails the test through `pytest.fail`, which the code
under test cannot catch as an `Exception`: a line still waiting after `PATIENCE`, a release by
someone not holding the place, a line, reservation or line read for a place it was never told of,
and any answer asked for from inside a line's `on_wait`, which the real adapter runs on its own
loop, where a call back into it deadlocks.
"""

import contextlib
import getpass
import os
import threading
from collections.abc import Callable, Generator
from unittest import mock

import pytest

from wisebench.lab import labgrid_adapter
from wisebench.lab.labgrid_adapter import LabgridError, ReservationCancelledError, Waiter

ANSWERS = ("holder", "waiting", "cancel", "tags", "line")
PATIENCE = 30


class Labgrid:
    """Each place's tags and holder, each place's line, and whether labgrid is down.

    Takes the changes a test makes to labgrid under the names `bench_host.Coordinator` gives them
    (`create_place`, `hold`, `release`, `stop`). Thread-safe: a test may hold a place, then release
    it from another thread while `line` waits for it. `entries` lists the place of each `line` entered,
    in order.
    """

    def __init__(self) -> None:
        """Start with no places, holders or lines, and labgrid up."""
        self.places, self.holders, self.lines, self.entries = {}, {}, [], []
        self.acquired = set()
        self.down, self.made = False, 0
        self._changed = threading.Condition()
        self._noticing = threading.local()

    def _answering(self) -> None:
        """Raise `LabgridError` while labgrid is down; fail an answer asked for inside `on_wait`.

        Raises:
            LabgridError: labgrid is down.
        """
        if getattr(self._noticing, "active", False):
            pytest.fail("labgrid_adapter was called from inside a line's on_wait")
        if self.down:
            raise LabgridError("the coordinator is down")

    def _known(self, place: str) -> None:
        """Fail the test for a place the mock was never told of; what labgrid does is not known.

        Args:
            place: The place's name.
        """
        if place not in self.places:
            pytest.fail(f"labgrid has no place {place}: create_place it first")

    def _changing(self) -> None:
        """Wake whoever waits on a change; called holding the lock."""
        self._changed.notify_all()

    def create_place(self, name: str, **tags: str) -> None:
        """Make place `name`, tagged as given.

        Args:
            name: The place's name.
            **tags: The place's tags.
        """
        with self._changed:
            self.places[name] = dict(tags)
            self._changing()

    def holder(self, place: str) -> str | None:
        """The user holding `place`, None when it is free.

        Args:
            place: The place's name.

        Returns:
            The holder, or None.

        Raises:
            KeyError: labgrid has no place `place`.
        """
        with self._changed:
            self._answering()
            if place not in self.places:
                raise KeyError(place)
            return self.holders.get(place)

    def tags(self) -> dict[str, dict[str, str]]:
        """Every place's tags, by name.

        Returns:
            Each place's tags, by place name.
        """
        with self._changed:
            self._answering()
            return {name: dict(tags) for name, tags in self.places.items()}

    def waiting(self, place: str) -> list[Waiter]:
        """`place`'s line of `Waiter`s, highest priority first and then oldest; not one held.

        Args:
            place: The place's name.

        Returns:
            The waiting `Waiter`s in line order.
        """
        with self._changed:
            self._answering()
            self._known(place)
            line = sorted(
                (-prio, each.created, each)
                for where, prio, each in self.lines
                if where == place and each.token not in self.acquired
            )
            return [each for *_, each in line]

    def cancel(self, token: str) -> bool:
        """Take `token` out of its line; whether it was there.

        Args:
            token: The reservation's token.

        Returns:
            Whether it was there.
        """
        with self._changed:
            self._answering()
            gone = self._take_out(token)
            self._changing()
            return gone

    def _take_out(self, token: str) -> bool:
        """Remove the reservation `token`; whether it was there.

        Args:
            token: The reservation's token.

        Returns:
            Whether it was there.
        """
        kept = [each for each in self.lines if each[2].token != token]
        gone, self.lines = len(kept) < len(self.lines), kept
        return gone

    def _waits(self, token: str) -> bool:
        """Whether the reservation `token` is in its line.

        Args:
            token: The reservation's token.

        Returns:
            Whether it is in its line.
        """
        return any(each.token == token for *_, each in self.lines)

    @contextlib.contextmanager
    def line(self, place: str, prio: int, on_wait: Callable[[], object] | None = None) -> Generator[None]:
        """Wait in `place`'s line until it is free, hold it, and release it on the way out.

        The holder is this process's labgrid user, `LG_USERNAME`. `on_wait` is called once, outside
        the mock's lock, if the place is held when the line is joined. `LabgridError` is raised when labgrid is
        down as the line is joined, or as the place is released.

        Args:
            place: The place's name.
            prio: The reservation's priority.
            on_wait: Called once if the place is held when the line is joined.

        Yields:
            None: While the place is held.

        Raises:
            LabgridError: labgrid is down when the line is joined, or when the place is released.
            ReservationCancelledError: The reservation was cancelled, or labgrid went down, while waiting.
        """
        user = os.environ.get("LG_USERNAME") or getpass.getuser()
        with self._changed:
            token = self.reserve(place, user, prio)
            held = place in self.holders
        try:
            if held and on_wait is not None:
                self._noticing.active = True
                try:
                    on_wait()
                finally:
                    self._noticing.active = False
            with self._changed:
                settled = self._changed.wait_for(
                    lambda: self.down or not self._waits(token) or place not in self.holders,
                    PATIENCE,
                )
                if not settled:
                    pytest.fail(f"{place} was still held after {PATIENCE} s in its line")
                if not self._waits(token):
                    raise ReservationCancelledError(f"reservation {token} was cancelled")
                if self.down:
                    raise ReservationCancelledError("the coordinator went away while waiting")
                self.holders[place] = user
                self.acquired.add(token)
                self.entries.append(place)
                self._changing()
        except BaseException:
            with self._changed:
                self._take_out(token)
            raise
        try:
            yield
        finally:
            with self._changed:
                self._take_out(token)
                self.acquired.discard(token)
                self._changing()
                self._answering()
                self.holders.pop(place, None)

    def hold(self, place: str, user: str = "someone") -> None:
        """`user` holds `place`.

        Args:
            place: The place's name.
            user: The holder.
        """
        with self._changed:
            self.holders[place] = user
            self._changing()

    def release(self, place: str, user: str = "someone") -> None:
        """`user`, who held `place`, releases it.

        Args:
            place: The place's name.
            user: The holder.
        """
        with self._changed:
            if self.holders.pop(place, None) != user:
                pytest.fail(f"{user} released {place}, which they did not hold")
            self._changing()

    def stop(self) -> None:
        """Labgrid goes down."""
        with self._changed:
            self.down = True
            self._changing()

    def reserve(self, place: str, user: str, prio: int) -> str:
        """`user` waits for `place` at `prio`; the reservation's token.

        Args:
            place: The place's name.
            user: The waiting user.
            prio: The reservation's priority.

        Returns:
            The reservation's token.
        """
        with self._changed:
            self._answering()
            self._known(place)
            self.made += 1
            waiter = Waiter(f"T{self.made}", user, float(self.made))
            self.lines.append((place, prio, waiter))
            self._changing()
            return waiter.token

    def tokens(self) -> list[str]:
        """The token of every reservation, oldest first.

        Returns:
            The tokens.
        """
        with self._changed:
            return [each.token for *_, each in self.lines]

    def wait_for(self, holds: Callable[[], object]) -> None:
        """Block until `holds()` is true, rechecked on every change; fail after `PATIENCE`.

        Args:
            holds: The condition awaited.
        """
        with self._changed:
            if not self._changed.wait_for(holds, PATIENCE):
                pytest.fail(f"no change made {holds} true in {PATIENCE} s")


def install(monkeypatch: pytest.MonkeyPatch) -> Labgrid:
    """Answer `labgrid_adapter`'s calls from a new `Labgrid` until the test ends.

    Args:
        monkeypatch: Restores the real functions at teardown.

    Returns:
        The mock.
    """
    labgrid = Labgrid()
    for name in ANSWERS:
        real = getattr(labgrid_adapter, name)
        monkeypatch.setattr(labgrid_adapter, name, mock.create_autospec(real, side_effect=getattr(labgrid, name)))
    return labgrid
