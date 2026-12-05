"""`labgrid_adapter.line` against a real coordinator: the notice it gives while it waits."""

import contextlib
import threading
import time
from collections.abc import Iterator

import pytest
from bench_host import Coordinator

from wisebench.lab import labgrid_adapter

PLACE = "build"
HELD_FOR = 2.0
POLLED_EVERY = 0.05


class TestTheWaitingNotice:
    """`line(place, prio, on_wait)` calls `on_wait` once, on the first poll that comes back waiting.

    The poll interval is shortened, so a place held for `HELD_FOR` seconds is polled about
    `HELD_FOR / POLLED_EVERY` times before it is free.
    """

    @pytest.fixture(autouse=True)
    def _place(self, coordinator: Coordinator, monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
        """Make the place, shorten the poll interval and count notices from zero.

        Args:
            coordinator: The real coordinator the place is made on.
            monkeypatch: Restores the poll interval at teardown.

        Yields:
            None: While the cleanup stack is open; it unwinds at teardown.
        """
        self.coordinator = coordinator
        coordinator.create_place(PLACE)
        monkeypatch.setattr(labgrid_adapter, "POLL_EVERY", POLLED_EVERY)
        self.notices = 0
        with contextlib.ExitStack() as cleanup:
            self.cleanup = cleanup
            yield

    def notice(self) -> None:
        """Count one notice."""
        self.notices += 1

    def held_by_another_owner_for(self, seconds: float) -> None:
        """Hold the place as another owner, released `seconds` from now.

        Args:
            seconds: How long the other owner holds it.
        """
        self.coordinator.hold(PLACE)
        releasing = threading.Timer(seconds, self.coordinator.release, args=(PLACE,))
        self.cleanup.callback(releasing.join)
        self.cleanup.callback(releasing.cancel)
        releasing.start()

    def test_the_notice_is_given_once_across_every_poll_while_another_owner_holds_the_place(self) -> None:
        """A place held for `HELD_FOR` seconds is polled many times; the line gives one notice and waits it out."""
        since = time.monotonic()
        self.held_by_another_owner_for(HELD_FOR)

        with labgrid_adapter.line(PLACE, 0, on_wait=self.notice):
            waited = time.monotonic() - since

        assert waited >= HELD_FOR, f"the line waits {HELD_FOR} s for the place, not {waited:.2f} s"
        assert self.notices == 1, f"one notice across every waiting poll, not {self.notices}"

    def test_no_notice_is_given_when_the_place_is_free(self) -> None:
        """Taking a place nobody holds gives no notice."""
        with labgrid_adapter.line(PLACE, 0, on_wait=self.notice):
            pass

        assert self.notices == 0, f"a free place is taken with no notice, not {self.notices}"
