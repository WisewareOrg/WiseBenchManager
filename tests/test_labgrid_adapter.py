"""`labgrid_adapter.line` against a real coordinator: the notice it gives while it waits."""

import contextlib
import threading
import time

import pytest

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
    def _place(self, coordinator, monkeypatch):
        self.coordinator = coordinator
        coordinator.create_place(PLACE)
        monkeypatch.setattr(labgrid_adapter, "POLL_EVERY", POLLED_EVERY)
        self.notices = 0
        with contextlib.ExitStack() as cleanup:
            self.cleanup = cleanup
            yield

    def notice(self):
        """Count one notice."""
        self.notices += 1

    def held_by_another_owner_for(self, seconds):
        """Hold the place as another owner, released `seconds` from now."""
        self.coordinator.hold(PLACE)
        releasing = threading.Timer(seconds, self.coordinator.release, args=(PLACE,))
        self.cleanup.callback(releasing.join)
        self.cleanup.callback(releasing.cancel)
        releasing.start()

    def test_the_notice_is_given_once_across_every_poll_while_another_owner_holds_the_place(self):
        since = time.monotonic()
        self.held_by_another_owner_for(HELD_FOR)

        with labgrid_adapter.line(PLACE, 0, on_wait=self.notice):
            waited = time.monotonic() - since

        assert waited >= HELD_FOR, f"the line waits {HELD_FOR} s for the place, not {waited:.2f} s"
        assert self.notices == 1, f"one notice across every waiting poll, not {self.notices}"

    def test_no_notice_is_given_when_the_place_is_free(self):
        with labgrid_adapter.line(PLACE, 0, on_wait=self.notice):
            pass

        assert self.notices == 0, f"a free place is taken with no notice, not {self.notices}"


class TestClose:
    """`close()` ends the process's session; the next call opens another."""

    @pytest.fixture(autouse=True)
    def _session(self, coordinator):
        self.coordinator = coordinator
        coordinator.create_place(PLACE)
        labgrid_adapter.waiting(PLACE)

    def test_a_coordinator_stops_at_once_once_the_session_is_closed(self):
        labgrid_adapter.close()

        took = self.coordinator.terminate()

        assert took < 1, f"the coordinator stops at once with no session open, not in {took:.1f} s"

    def test_a_call_after_close_opens_a_session_and_answers(self):
        labgrid_adapter.close()

        waiting = labgrid_adapter.waiting(PLACE)

        assert waiting == [], f"a new session reads the free place's line: {waiting}"
