"""`labgrid_adapter` against a real coordinator: what it answers and the notice it gives."""

import contextlib
import threading
import time

import pytest
from bench_host import until
from helpers import MACHINE

from wisebench.lab import labgrid_adapter

PLACE = "build"
OTHER = "zero"
DOWN_FOR = 10
HELD_FOR = 2.0
POLLED_EVERY = 0.05


class TestTheWaitingNotice:
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    `line` notices a wait once.

    `line(place, prio, on_wait)` calls `on_wait` once, on the first poll that comes back waiting.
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
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    `close()` ends the process's session.

    The next call opens another.
    """

    @pytest.fixture(autouse=True)
    def _session(self, coordinator):
        self.coordinator = coordinator
        coordinator.create_place(PLACE)
        labgrid_adapter.waiting(PLACE)

    def test_a_coordinator_stops_at_once_once_the_session_is_closed(self):
        labgrid_adapter.close()

        took = self.coordinator.terminate()

        grace = self.coordinator.GRACE
        assert took < grace, f"the coordinator stops inside its {grace} s grace, not {took:.1f} s"

    def test_a_coordinator_waits_its_grace_for_a_session_still_open(self):
        """`Coordinator.GRACE` is labgrid's own wait for an open session.

        A coordinator asked to stop waits that long for an open session and then stops by itself,
        so `Coordinator.started` fails a test that leaves one open.
        """
        took = self.coordinator.terminate()

        grace = self.coordinator.GRACE
        assert grace <= took < 2 * grace, (
            f"the coordinator waits its {grace} s grace for the open session, then stops: "
            f"{took:.1f} s"
        )

    def test_a_call_after_close_opens_a_session_and_answers(self):
        labgrid_adapter.close()

        waiting = labgrid_adapter.waiting(PLACE)

        assert waiting == [], f"a new session reads the free place's line: {waiting}"


class TestHolder:
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    `holder(place)` is the user holding a place.

    The user part of the holder's `<host>/<user>`, None for a free place, and `KeyError` for a
    place labgrid does not have.
    """

    @pytest.fixture(autouse=True)
    def _place(self, coordinator):
        self.coordinator = coordinator
        coordinator.create_place(PLACE)

    def test_a_free_place_has_no_holder(self):
        holder = labgrid_adapter.holder(PLACE)

        assert holder is None, f"a free place has no holder, not {holder!r}"

    def test_a_held_place_answers_the_user_part_of_its_holder(self):
        labgrid_adapter.holder(PLACE)
        self.coordinator.hold(PLACE, user="alice")

        holder = until(lambda: labgrid_adapter.holder(PLACE), bool, 10)

        assert holder == "alice", f"the user, without its host: {holder!r}"

    def test_a_place_labgrid_does_not_have_raises_key_error(self):
        with pytest.raises(KeyError):
            labgrid_adapter.holder("no-such-place")


class TestTags:
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    `tags()` is every place's tags by its name.

    An untagged place's are empty.
    """

    @pytest.fixture(autouse=True)
    def _places(self, coordinator):
        coordinator.create_place(PLACE)
        coordinator.create_place(OTHER, machine=MACHINE)

    @pytest.mark.parametrize(
        ("place", "expected"),
        [(OTHER, {"machine": MACHINE}), (PLACE, {})],
        ids=["tagged", "untagged"],
    )
    def test_each_place_answers_its_own_tags(self, place, expected):
        tags = labgrid_adapter.tags()

        assert tags[place] == expected, f"{place} has the tags {expected}: {tags}"


class ReservingCase:
    """Two held places, so what is reserved on them keeps waiting, and a way to reserve."""

    @pytest.fixture(autouse=True)
    def _places(self, coordinator):
        self.coordinator = coordinator
        for place in (PLACE, OTHER):
            coordinator.create_place(place)
            coordinator.hold(place)

    def reserve(self, place, user, prio=0):
        """Reserve `place` as `user` at `prio`; the reservation's token."""
        before = {each.token for each in self.coordinator.reservations()}
        self.coordinator.client("reserve", "--prio", str(prio), f"name={place}", user=user)
        (token,) = {each.token for each in self.coordinator.reservations()} - before
        return token


class TestWaiting(ReservingCase):
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    `waiting(place)` is that place's line.

    Its waiting and allocated reservations, in serving order.
    """

    def test_a_place_with_no_reservation_has_an_empty_line(self):
        line = labgrid_adapter.waiting(PLACE)

        assert line == [], f"nothing waits for the place: {line}"

    def test_it_lists_only_that_places_reservations_highest_priority_first_then_oldest(self):
        older = self.reserve(PLACE, "older", prio=0)
        urgent = self.reserve(PLACE, "urgent", prio=1)
        newer = self.reserve(PLACE, "newer", prio=0)
        self.reserve(OTHER, "elsewhere", prio=5)

        line = labgrid_adapter.waiting(PLACE)

        assert [(each.token, each.user) for each in line] == [
            (urgent, "urgent"),
            (older, "older"),
            (newer, "newer"),
        ], f"this place's line only, by priority and then age: {line}"
        made = [each.created for each in line]
        assert made[1] < made[2], f"each carries when it was made, Unix time: {made}"

    def test_an_allocated_reservation_is_still_in_the_line(self):
        self.coordinator.release(PLACE)
        token = self.reserve(PLACE, "next")
        self.coordinator.reservations_once(lambda found: found[0].state == "allocated")

        line = labgrid_adapter.waiting(PLACE)

        assert [each.token for each in line] == [token], f"the allocated one is listed: {line}"

    def test_the_reservation_of_a_line_that_holds_the_place_is_not_in_it(self):
        self.coordinator.release(PLACE)

        with labgrid_adapter.line(PLACE, 0):
            line = labgrid_adapter.waiting(PLACE)

        assert line == [], f"the line holding the place is not waiting for it: {line}"


class TestCancel(ReservingCase):
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    `cancel(token)` is whether the reservation was there.
    """

    def test_a_reservation_that_was_there_is_cancelled_and_answers_true(self):
        token = self.reserve(PLACE, "job")

        cancelled = labgrid_adapter.cancel(token)

        left = [each.token for each in self.coordinator.reservations()]
        assert cancelled is True, f"a reservation that was there answers True, not {cancelled}"
        assert left == [], f"and it is gone: {left}"

    def test_a_reservation_already_gone_answers_false(self):
        token = self.reserve(PLACE, "job")
        self.coordinator.cancel(token)

        cancelled = labgrid_adapter.cancel(token)

        assert cancelled is False, f"a reservation already gone answers False, not {cancelled}"


class TestWhileTheCoordinatorIsDown(ReservingCase):
    """ADR 0005 item 1: an assumption the adapter makes of labgrid.

    A stopped coordinator is `LabgridError`.

    A call made once the coordinator has stopped raises `LabgridError`, not a labgrid error,
    entering a line included; a wait it stops raises `Cancelled`.
    """

    @pytest.mark.parametrize(
        "call",
        [
            pytest.param(lambda: labgrid_adapter.holder(PLACE), id="holder"),
            pytest.param(lambda: labgrid_adapter.waiting(PLACE), id="waiting"),
            pytest.param(lambda: labgrid_adapter.cancel("no-such-token"), id="cancel"),
            pytest.param(labgrid_adapter.tags, id="tags"),
        ],
    )
    def test_the_call_raises_labgrid_error(self, call):
        labgrid_adapter.waiting(PLACE)
        self.coordinator.stop()

        def raised():
            try:
                call()
            except labgrid_adapter.LabgridError as exc:
                return exc
            return None

        error = until(raised, bool, DOWN_FOR)

        assert error is not None, f"a call within {DOWN_FOR} s of the stop raises LabgridError"

    def test_entering_a_line_once_the_coordinator_has_stopped_raises_labgrid_error(self):
        labgrid_adapter.waiting(PLACE)
        self.coordinator.stop()

        with (
            pytest.raises(labgrid_adapter.LabgridError),
            labgrid_adapter.line(OTHER, 0),
        ):
            pytest.fail("the place is held though the coordinator had stopped")

    def test_a_line_waiting_for_the_place_when_the_coordinator_stops_raises_cancelled(self):
        with (
            pytest.raises(labgrid_adapter.Cancelled),
            labgrid_adapter.line(PLACE, 0, on_wait=self.coordinator.stop),
        ):
            pytest.fail("the place is held though the coordinator stopped while the line waited")

    def test_releasing_the_place_once_the_coordinator_has_stopped_raises_labgrid_error(self):
        self.coordinator.release(PLACE)

        with (
            pytest.raises(labgrid_adapter.LabgridError),
            labgrid_adapter.line(PLACE, 0),
        ):
            self.coordinator.stop()
