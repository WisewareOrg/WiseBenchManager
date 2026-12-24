"""`labgrid_adapter` against a real coordinator: what it answers and the notice it gives."""

import asyncio
import contextlib
import threading
import time
from collections.abc import Callable, Iterator
from typing import Any
from unittest import mock

import grpc
import pytest
from grpc.aio import AioRpcError, Metadata
from labgrid.remote.common import ReservationState
from labgrid.remote.generated import labgrid_coordinator_pb2 as pb

from tests.bench_host import Coordinator
from tests.helpers import MACHINE, until
from wisebench.lab import labgrid_adapter

PLACE = "build"
RESERVATION = "reservation-1"
OTHER = "zero"
DOWN_FOR = 10
HELD_FOR = 2.0
POLLED_EVERY = 0.05


class TestTheWaitingNotice:
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    `line` notices a wait once.

    `line(place, prio, on_wait)` calls `on_wait` once, on the first poll that comes back waiting.
    The poll interval is shortened, so a place held for `HELD_FOR` seconds is polled about
    `HELD_FOR / POLLED_EVERY` times before it is free.
    """

    @pytest.fixture(autouse=True)
    def _place(self, coordinator: Coordinator, monkeypatch: pytest.MonkeyPatch) -> Iterator[None]:
        """Create the place, shorten the poll interval and open the stack the test's timers clean up with.

        Args:
            coordinator: The running labgrid coordinator.
            monkeypatch: Patches the environment and restores it at teardown.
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
            seconds: How long the other owner holds the place.
        """
        self.coordinator.hold(PLACE)
        releasing = threading.Timer(seconds, self.coordinator.release, args=(PLACE,))
        self.cleanup.callback(releasing.join)
        self.cleanup.callback(releasing.cancel)
        releasing.start()

    def test_the_notice_is_given_once_across_every_poll_while_another_owner_holds_the_place(self) -> None:
        """The notice is given once across every poll while another owner holds the place."""
        since = time.monotonic()
        self.held_by_another_owner_for(HELD_FOR)

        with labgrid_adapter.line(PLACE, 0, on_wait=self.notice):
            waited = time.monotonic() - since
        notices = self.notices

        assert waited >= HELD_FOR, f"the line waits {HELD_FOR} s for the place, not {waited:.2f} s"
        assert notices == 1, f"one notice across every waiting poll, not {notices}"

    def test_no_notice_is_given_when_the_place_is_free(self) -> None:
        """No notice is given when the place is free."""
        with labgrid_adapter.line(PLACE, 0, on_wait=self.notice):
            pass
        notices = self.notices

        assert notices == 0, f"a free place is taken with no notice, not {notices}"


class TestClose:
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    `close()` ends the process's session.

    The next call opens another.
    """

    @pytest.fixture(autouse=True)
    def _session(self, coordinator: Coordinator) -> None:
        """Create the place and open the session.

        Args:
            coordinator: The running labgrid coordinator.
        """
        self.coordinator = coordinator
        coordinator.create_place(PLACE)
        labgrid_adapter.waiting(PLACE)

    def test_a_coordinator_stops_at_once_once_the_session_is_closed(self) -> None:
        """A coordinator stops at once once the session is closed."""
        labgrid_adapter.close()

        took = self.coordinator.terminate()

        grace = self.coordinator.GRACE
        assert took < grace, f"the coordinator stops inside its {grace} s grace, not {took:.1f} s"

    def test_a_call_after_close_opens_a_session_and_answers(self) -> None:
        """A call after close opens a session and answers."""
        labgrid_adapter.close()

        waiting = labgrid_adapter.waiting(PLACE)

        assert waiting == [], f"a new session reads the free place's line: {waiting}"


class TestHolder:
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    `holder(place)` is the user holding a place.

    The user part of the holder's `<host>/<user>`, None for a free place, and `KeyError` for a
    place labgrid does not have.
    """

    @pytest.fixture(autouse=True)
    def _place(self, coordinator: Coordinator) -> None:
        """Create the place.

        Args:
            coordinator: The running labgrid coordinator.
        """
        self.coordinator = coordinator
        coordinator.create_place(PLACE)

    def test_a_free_place_has_no_holder(self) -> None:
        """A free place has no holder."""
        holder = labgrid_adapter.holder(PLACE)

        assert holder is None, f"a free place has no holder, not {holder!r}"

    def test_a_held_place_answers_the_user_part_of_its_holder(self) -> None:
        """A held place answers the user part of its holder."""
        labgrid_adapter.holder(PLACE)
        self.coordinator.hold(PLACE, user="alice")

        holder = until(lambda: labgrid_adapter.holder(PLACE), bool, 10)

        assert holder == "alice", f"the user, without its host: {holder!r}"

    def test_a_place_labgrid_does_not_have_raises_key_error(self) -> None:
        """A place labgrid does not have raises key error."""
        with pytest.raises(KeyError):
            labgrid_adapter.holder("no-such-place")


class TestTags:
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    `tags()` is every place's tags by its name.

    An untagged place's are empty.
    """

    @pytest.fixture(autouse=True)
    def _places(self, coordinator: Coordinator) -> None:
        """Create an untagged place and a place tagged with its machine.

        Args:
            coordinator: The running labgrid coordinator.
        """
        coordinator.create_place(PLACE)
        coordinator.create_place(OTHER, machine=MACHINE)

    @pytest.mark.parametrize(
        ("place", "expected"),
        [(OTHER, {"machine": MACHINE}), (PLACE, {})],
        ids=["tagged", "untagged"],
    )
    def test_each_place_answers_its_own_tags(self, place: str, expected: dict[str, str]) -> None:
        """Each place answers its own tags.

        Args:
            place: The place asked about.
            expected: The tags it has.
        """
        tags = labgrid_adapter.tags()

        assert tags[place] == expected, f"{place} has the tags {expected}: {tags}"


class ReservingCase:
    """Two held places, so what is reserved on them keeps waiting, and a way to reserve."""

    @pytest.fixture(autouse=True)
    def _places(self, coordinator: Coordinator) -> None:
        """Create two places and hold both.

        Args:
            coordinator: The running labgrid coordinator.
        """
        self.coordinator = coordinator
        for place in (PLACE, OTHER):
            coordinator.create_place(place)
            coordinator.hold(place)

    def reserve(self, place: str, user: str, prio: int = 0) -> str:
        """Reserve `place` as `user` at `prio`; the reservation's token.

        Args:
            place: The place reserved.
            user: The reserving owner.
            prio: The reservation's priority.

        Returns:
            The reservation's token.
        """
        before = {each.token for each in self.coordinator.reservations()}
        self.coordinator.client("reserve", "--prio", str(prio), f"name={place}", user=user)
        (token,) = {each.token for each in self.coordinator.reservations()} - before
        return token


class TestWaiting(ReservingCase):
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    `waiting(place)` is that place's line.

    Its waiting and allocated reservations, in serving order.
    """

    def test_a_place_with_no_reservation_has_an_empty_line(self) -> None:
        """A place with no reservation has an empty line."""
        line = labgrid_adapter.waiting(PLACE)

        assert line == [], f"nothing waits for the place: {line}"

    def test_it_lists_only_that_places_reservations_highest_priority_first_then_oldest(self) -> None:
        """It lists only that places reservations highest priority first then oldest."""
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

    def test_an_allocated_reservation_is_still_in_the_line(self) -> None:
        """An allocated reservation is still in the line."""
        self.coordinator.release(PLACE)
        token = self.reserve(PLACE, "next")
        self.coordinator.reservations_once(lambda found: found[0].state == "allocated")

        line = labgrid_adapter.waiting(PLACE)

        assert [each.token for each in line] == [token], f"the allocated one is listed: {line}"

    def test_the_reservation_of_a_line_that_holds_the_place_is_not_in_it(self) -> None:
        """The reservation of a line that holds the place is not in it."""
        self.coordinator.release(PLACE)

        with labgrid_adapter.line(PLACE, 0):
            line = labgrid_adapter.waiting(PLACE)

        assert line == [], f"the line holding the place is not waiting for it: {line}"


class TestCancel(ReservingCase):
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    `cancel(token)` is whether the reservation was there.
    """

    def test_a_reservation_that_was_there_is_cancelled_and_answers_true(self) -> None:
        """A reservation that was there is cancelled and answers true."""
        token = self.reserve(PLACE, "job")

        cancelled = labgrid_adapter.cancel(token)

        left = [each.token for each in self.coordinator.reservations()]
        assert cancelled is True, f"a reservation that was there answers True, not {cancelled}"
        assert left == [], f"and it is gone: {left}"

    def test_a_reservation_already_gone_answers_false(self) -> None:
        """A reservation already gone answers false."""
        token = self.reserve(PLACE, "job")
        self.coordinator.cancel(token)

        cancelled = labgrid_adapter.cancel(token)

        assert cancelled is False, f"a reservation already gone answers False, not {cancelled}"


class TestWhileTheCoordinatorIsDown(ReservingCase):
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    A stopped coordinator is `LabgridError`.

    A call made once the coordinator has stopped raises `LabgridError`, not a labgrid error,
    entering a line included; a wait it stops raises `CancelledError`.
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
    def test_the_call_raises_labgrid_error(self, call: Callable[[], Any]) -> None:
        """The call raises labgrid error.

        Args:
            call: The adapter call under test.
        """
        labgrid_adapter.waiting(PLACE)
        self.coordinator.stop()

        def raised() -> labgrid_adapter.LabgridError | None:
            """Make the call, answering the `LabgridError` it raises, or None.

            Returns:
                The error, or None when the call did not raise it.
            """
            try:
                call()
            except labgrid_adapter.LabgridError as exc:
                return exc
            return None

        error = until(raised, bool, DOWN_FOR)

        assert error is not None, f"a call within {DOWN_FOR} s of the stop raises LabgridError"

    def test_entering_a_line_once_the_coordinator_has_stopped_raises_labgrid_error(self) -> None:
        """Entering a line once the coordinator has stopped raises labgrid error."""
        labgrid_adapter.waiting(PLACE)
        self.coordinator.stop()

        with (
            pytest.raises(labgrid_adapter.LabgridError),
            labgrid_adapter.line(OTHER, 0),
        ):
            pytest.fail("the place is held though the coordinator had stopped")

    def test_a_line_waiting_for_the_place_when_the_coordinator_stops_raises_cancelled(self) -> None:
        """A line waiting for the place when the coordinator stops raises cancelled."""
        with (
            pytest.raises(labgrid_adapter.CancelledError),
            labgrid_adapter.line(PLACE, 0, on_wait=self.coordinator.stop),
        ):
            pytest.fail("the place is held though the coordinator stopped while the line waited")

    def test_releasing_the_place_once_the_coordinator_has_stopped_raises_labgrid_error(self) -> None:
        """Releasing the place once the coordinator has stopped raises labgrid error."""
        self.coordinator.release(PLACE)

        with (
            pytest.raises(labgrid_adapter.LabgridError),
            labgrid_adapter.line(PLACE, 0),
        ):
            self.coordinator.stop()


class TestPollingAReservation:
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    What a poll of a reservation answers, other than allocated or waiting, ends the wait.
    """

    @pytest.fixture(autouse=True)
    def _session(self) -> None:
        """Make a mock session whose coordinator answers each poll as the test sets."""
        self.poll = mock.AsyncMock()
        self.session = mock.MagicMock()
        self.session.stub.PollReservation = self.poll

    def wait(self) -> None:
        """Wait on the reservation, as `line` does, through the mock session."""
        asyncio.run(labgrid_adapter._wait(self.session, RESERVATION))

    def test_a_cancelled_reservation_ends_the_wait_with_cancelled(self, coordinator: Coordinator) -> None:
        """A reservation cancelled while its line waits ends the wait with `CancelledError`.

        Args:
            coordinator: The running labgrid coordinator.
        """
        coordinator.create_place(PLACE)
        coordinator.hold(PLACE)

        def cancel_the_line() -> None:
            """Cancel the reservation the line made, once the line waits."""
            (waiting,) = coordinator.reservations()
            coordinator.cancel(waiting.token)

        with (
            pytest.raises(labgrid_adapter.CancelledError, match="was cancelled"),
            labgrid_adapter.line(PLACE, 0, on_wait=cancel_the_line),
        ):
            pytest.fail("the place is held though its reservation was cancelled")

    def test_a_poll_failing_for_any_other_reason_raises_that_error(self) -> None:
        """A poll that fails for a reason other than a cancel or a stop raises its own error."""
        failure = AioRpcError(grpc.StatusCode.INTERNAL, Metadata(), Metadata(), details="broken")
        self.poll.side_effect = failure

        with pytest.raises(AioRpcError) as raised:
            self.wait()

        assert raised.value is failure, f"the poll's own error, not {raised.value!r}"

    @pytest.mark.parametrize("state", [ReservationState.expired, ReservationState.invalid])
    def test_a_reservation_that_ended_neither_allocated_nor_waiting_raises_naming_its_state(
        self, state: ReservationState
    ) -> None:
        """A reservation that ended as anything but allocated raises, naming its state.

        Args:
            state: The state the poll answers.
        """
        reservation = pb.Reservation(token=RESERVATION, state=state.value)
        self.poll.return_value = pb.PollReservationResponse(reservation=reservation)

        with pytest.raises(RuntimeError) as raised:
            self.wait()

        said = str(raised.value)
        assert said == f"reservation {RESERVATION} is {state.name}", f"the state is named: {said!r}"


class TestCancellingFailsForAnotherReason:
    """ADR 0005 rev 4 item 1: an assumption the adapter makes of labgrid.

    A cancel that fails for any reason but the reservation being absent is raised, not answered False.
    """

    def test_the_coordinators_own_error_is_raised(self) -> None:
        """A cancel the coordinator fails with `INTERNAL` raises that error."""
        failure = AioRpcError(grpc.StatusCode.INTERNAL, Metadata(), Metadata(), details="broken")
        session = mock.MagicMock()
        session.stub.CancelReservation = mock.AsyncMock(side_effect=failure)

        with pytest.raises(AioRpcError) as raised:
            asyncio.run(labgrid_adapter._cancel(session, RESERVATION))

        assert raised.value is failure, f"the cancel's own error, not {raised.value!r}"
