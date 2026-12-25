"""`labgrid_adapter`'s own handling of what the coordinator answers, with the coordinator's gRPC stub mocked."""

import asyncio
from unittest import mock

import grpc
import pytest
from grpc.aio import AioRpcError, Metadata
from labgrid.remote.common import ReservationState
from labgrid.remote.generated import labgrid_coordinator_pb2 as pb

from wisebench.lab import labgrid_adapter

RESERVATION = "reservation-1"


class TestAnAnswerTheCoordinatorGives:
    """ADR 0005 rev 4 item 1: the adapter's own handling: it ends a wait or raises on an answer that is neither allocated nor waiting.

    The answers are mocked: no real coordinator is observed to give them.
    """

    @pytest.fixture(autouse=True)
    def _session(self) -> None:
        """Make a mock session whose coordinator answers each call as the test sets."""
        self.poll = mock.AsyncMock()
        self.session = mock.MagicMock()
        self.session.stub.PollReservation = self.poll

    def wait(self) -> None:
        """Wait on the reservation, as `line` does, through the mock session."""
        asyncio.run(labgrid_adapter._wait(self.session, RESERVATION))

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


class TestACancelThatFails:
    """ADR 0005 rev 4 item 1: the adapter's own handling of a cancel the coordinator fails.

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
