"""Place: a board, or the builder, as a labgrid place -- its tags, holders and line, and holding it.

This is the one file that calls labgrid's own client session and its gRPC calls; the holder is the
caller's `LG_USERNAME`, and the coordinator is `LG_COORDINATOR`.
"""

import asyncio
import os
from contextlib import asynccontextmanager, contextmanager, suppress

import grpc
from labgrid.remote.client import ClientSession
from labgrid.remote.client import Error as LabgridError
from labgrid.remote.common import Reservation, ReservationState
from labgrid.remote.generated import labgrid_coordinator_pb2 as pb2

from wisebench.errors import BenchFailure

_POLL_SECONDS = 0.2


class Cancelled(Exception):
    """The reservation a wait stood on was cancelled from outside; not a bench failure."""


@asynccontextmanager
async def _session():
    """A client session on the coordinator, closed after.

    Yields:
        labgrid.remote.client.ClientSession: Started, holding the places as the coordinator lists
        them.
    """
    session = ClientSession(
        os.environ.get("LG_COORDINATOR", "127.0.0.1:20408"), asyncio.get_running_loop()
    )
    await session.start()
    try:
        yield session
    finally:
        await session.stop()
        await session.close()


def _run(call):
    """Run `call(session)` on a fresh session.

    Returns:
        object: What `call` returned.

    Raises:
        BenchFailure: labgrid could not be reached or refused the call.
    """

    async def main():
        async with _session() as session:
            return await call(session)

    try:
        return asyncio.run(main())
    except (grpc.aio.AioRpcError, LabgridError, OSError, RuntimeError) as exc:
        detail = exc.details() if isinstance(exc, grpc.aio.AioRpcError) else str(exc)
        raise BenchFailure(f"labgrid: {detail}") from exc


def _user(name):
    """The user part of a labgrid `host/user` name."""
    return name.partition("/")[2]


class Place:
    """One labgrid place, named as its board is; `build` is the builder's."""

    def __init__(self, name):
        """Bind one Place to a place name.

        Args:
            name (str): The place's name.
        """
        self.name = name

    def tags(self):
        """The place's tags, such as `machine` and `ci`.

        Returns:
            dict[str, str]: Tag to value.

        Raises:
            BenchFailure: labgrid is unreachable or has no such place.
        """

        async def call(session):
            return dict(session.get_place(self.name).tags)

        return _run(call)

    def holder(self):
        """The name that holds the place.

        Returns:
            str | None: The holder's `LG_USERNAME`; None when nobody holds it.

        Raises:
            BenchFailure: labgrid is unreachable or has no such place.
        """

        async def call(session):
            return _user(session.get_place(self.name).acquired or "") or None

        return _run(call)

    async def _line(self, session):
        """The reservations for this place that wait or are allocated, in the order they are served.

        Returns:
            list[labgrid.remote.common.Reservation]: Highest priority first, then oldest.
        """
        response = await session.stub.GetReservations(pb2.GetReservationsRequest())
        line = [Reservation.from_pb2(r) for r in response.reservations]
        line = [
            r
            for r in line
            if r.filters.get("main", {}).get("name") == self.name
            and r.state in (ReservationState.waiting, ReservationState.allocated)
        ]
        return sorted(line, key=lambda r: (-r.prio, r.created))

    def line(self):
        """The holder, then the waiters, each with when its reservation was made.

        Returns:
            list[tuple[str, float | None]]: The `LG_USERNAME` and the reservation's creation time;
            None for the holder, whose reservation, if any, is acquired and no longer in the line.
            The holder is first, and the waiters follow in the order they are served.

        Raises:
            BenchFailure: labgrid is unreachable.
        """

        async def call(session):
            held = _user(session.get_place(self.name).acquired or "")
            line = [(_user(r.owner), r.created) for r in await self._line(session)]
            created = dict(line)
            names = ([held] if held else []) + [name for name, _ in line if name != held]
            return [(name, created.get(name)) for name in names]

        return _run(call)

    def waiters(self):
        """The names waiting for the place, in the order they are served; the holder is not one.

        Returns:
            list[str]: Each waiter's `LG_USERNAME`.

        Raises:
            BenchFailure: labgrid is unreachable.
        """

        async def call(session):
            held = _user(session.get_place(self.name).acquired or "")
            return [_user(r.owner) for r in await self._line(session) if _user(r.owner) != held]

        return _run(call)

    def cancel(self, name):
        """Cancel the reservation `name` waits on for this place; a holder is not released.

        Args:
            name (str): The waiter's `LG_USERNAME`.

        Returns:
            bool: True if a reservation was cancelled.

        Raises:
            BenchFailure: labgrid is unreachable.
        """

        async def call(session):
            found = [r for r in await self._line(session) if _user(r.owner) == name]
            for r in found:
                await session.stub.CancelReservation(pb2.CancelReservationRequest(token=r.token))
            return bool(found)

        return _run(call)

    async def _wait_for_turn(self, session, priority):
        """Reserve the place and wait until it is allocated to this caller.

        Returns:
            str: The reservation's token.

        Raises:
            Cancelled: The reservation was cancelled while it waited.
            BenchFailure: The reservation expired or became invalid.
        """
        fltr = pb2.Reservation.Filter(filter={"name": self.name})
        created = await session.stub.CreateReservation(
            pb2.CreateReservationRequest(filters={"main": fltr}, prio=priority)
        )
        token = created.reservation.token
        while True:
            try:
                polled = await session.stub.PollReservation(pb2.PollReservationRequest(token=token))
            except grpc.aio.AioRpcError as exc:
                if exc.code() == grpc.StatusCode.FAILED_PRECONDITION:
                    raise Cancelled(token) from exc
                raise
            state = Reservation.from_pb2(polled.reservation).state
            if state in (ReservationState.allocated, ReservationState.acquired):
                return token
            if state is not ReservationState.waiting:
                raise BenchFailure(f"labgrid: reservation of {self.name} is {state.name}")
            await asyncio.sleep(_POLL_SECONDS)

    @contextmanager
    def hold(self, priority):
        """Wait in the place's line, hold the place, and release it and the reservation after.

        Args:
            priority (int): The reservation's priority; a higher one is served first.

        Yields:
            None: Once the place is held under the caller's `LG_USERNAME`.

        Raises:
            Cancelled: The reservation was cancelled from outside while it waited.
            BenchFailure: labgrid failed to reserve, acquire or release the place; a failed release
                replaces an exception the body raised.
        """
        token = _run(lambda session: self._wait_for_turn(session, priority))
        try:
            _run(self._acquire)
            try:
                yield
            finally:
                _run(self._release)
        finally:
            with suppress(BenchFailure):
                _run(lambda session: self._cancel_token(session, token))

    async def _acquire(self, session):
        await session.stub.AcquirePlace(pb2.AcquirePlaceRequest(placename=self.name))

    async def _release(self, session):
        await session.stub.ReleasePlace(pb2.ReleasePlaceRequest(placename=self.name))

    @staticmethod
    async def _cancel_token(session, token):
        await session.stub.CancelReservation(pb2.CancelReservationRequest(token=token))
