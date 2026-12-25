"""labgrid_adapter: the bench's one interface to labgrid; the only module calling its internals.

The coordinator is read from `LG_COORDINATOR`, default `127.0.0.1:20408`, as labgrid's own client
and exporter do. The process keeps one session open. A place held, or a reservation waiting,
belongs to its owner's name (`<host>/<user>`, `LG_USERNAME` for the user), not to a connection, so
the name a process sets before its first call is the owner of everything it reserves and holds.
"""

import asyncio
import contextlib
import os
import threading
from collections.abc import Callable, Coroutine, Generator
from contextlib import contextmanager
from dataclasses import dataclass

import grpc
from labgrid.remote.client import ClientSession, ServerError
from labgrid.remote.common import Reservation, ReservationState
from labgrid.remote.generated import labgrid_coordinator_pb2 as pb
from labgrid.util.proxy import proxymanager

POLL_EVERY = 1.0
_OPENING = threading.Lock()
_loop: asyncio.AbstractEventLoop | None = None
_session: ClientSession | None = None


class LabgridError(Exception):
    """labgrid could not be reached, or refused the call."""


class ReservationCancelledError(Exception):
    """The reservation being waited on no longer exists: it was cancelled."""


@dataclass(frozen=True)
class Place:
    """A place as the coordinator lists it.

    Attributes:
        tags: Its tags.
        holder: Its holder's name, `<host>/<user>`; None when it is free.
    """

    tags: dict
    holder: str | None


@dataclass(frozen=True)
class Waiter:
    """A reservation waiting for a place.

    Attributes:
        token: The reservation's token.
        user: The user part of its owner.
        created: When it was made, as a Unix time.
    """

    token: str
    user: str
    created: float


def _address() -> str:
    """The coordinator's address.

    Returns:
        `LG_COORDINATOR`, or `127.0.0.1:20408` when it is unset.
    """
    return os.environ.get("LG_COORDINATOR", "127.0.0.1:20408")


def _open() -> ClientSession:
    """The process's one session, started on a thread of its own; a new one if its stream ended.

    The coordinator tells every connection of a process apart by one peer, so a process has one
    session, kept open: a read is then one round trip, not a new connection.

    Returns:
        The open session.

    Raises:
        labgrid.remote.client.ServerError: The coordinator could not be reached.
    """
    global _loop, _session
    with _OPENING:
        if _session is not None and not _session.stopping.is_set():
            return _session
        if _loop is None:
            _loop = asyncio.new_event_loop()
            threading.Thread(target=_loop.run_forever, daemon=True).start()
        loop = _loop

        async def start() -> ClientSession:
            """Start a session against the coordinator.

            Returns:
                The started session.
            """
            address = proxymanager.get_grpc_address(_address(), default_port=20408)
            session = ClientSession(
                address,  # ty: ignore[too-many-positional-arguments] -- labgrid's attr.s __init__ is unreadable to ty
                loop,
            )
            await session.start()
            return session

        _session = asyncio.run_coroutine_threadsafe(start(), loop).result()
        return _session


def close() -> None:
    """End the process's session, if it has one; the next call opens another."""
    global _session
    with _OPENING:
        session, _session = _session, None
        if session is None:
            return

        async def end() -> None:
            """Stop and close the session."""
            await session.stop()
            await session.close()

        assert _loop is not None, "a session is open only once its loop exists"
        asyncio.run_coroutine_threadsafe(end(), _loop).result()


def _call[T](operation: Callable[..., Coroutine[object, object, T]], *args: object) -> T:
    """Run `operation(session, *args)` on the session's loop; its result.

    Args:
        operation: The coroutine function to run, given the session first.
        *args: The operation's arguments after the session.

    Returns:
        The operation's result.

    Raises:
        LabgridError: The coordinator could not be reached, or refused the call.
        BaseException: Whatever ended the wait for the result, after the operation is cancelled.
    """
    try:
        session = _open()
        assert _loop is not None, "_open makes the loop"
        future = asyncio.run_coroutine_threadsafe(operation(session, *args), _loop)
        try:
            return future.result()
        except BaseException:
            future.cancel()
            raise
    except (ServerError, grpc.aio.AioRpcError) as exc:
        raise LabgridError(str(exc)) from exc


def _user(owner: str) -> str:
    """The user part of an owner, `<host>/<user>`.

    Args:
        owner: The owner's name.

    Returns:
        The user part.
    """
    return owner.split("/", 1)[1]


async def _reservations(session: ClientSession) -> list[Reservation]:
    """Every reservation the coordinator holds.

    Args:
        session: The open session.

    Returns:
        The reservations.
    """
    response = await session.stub.GetReservations(pb.GetReservationsRequest())
    return [Reservation.from_pb2(each) for each in response.reservations]


async def _reserve(session: ClientSession, place: str, prio: float) -> str:
    """Reserve `place` at `prio`; the reservation's token.

    Args:
        session: The open session.
        place: The place's name.
        prio: The reservation's priority.

    Returns:
        The reservation's token.
    """
    filters = {"main": pb.Reservation.Filter(filter={"name": place})}
    response = await session.stub.CreateReservation(pb.CreateReservationRequest(filters=filters, prio=prio))
    return response.reservation.token


async def _wait(session: ClientSession, token: str, on_wait: Callable[[], None] | None = None) -> None:
    """Poll the reservation until it is no longer waiting.

    `on_wait` is called once, on the first poll that comes back waiting.

    Args:
        session: The open session.
        token: The reservation's token.
        on_wait: Called once, on the first poll that comes back waiting.

    Raises:
        ReservationCancelledError: The reservation does not exist, or the coordinator went away.
        RuntimeError: The reservation ended as anything but allocated.
        grpc.aio.AioRpcError: The poll failed for any other reason.
    """
    while True:
        try:
            response = await session.stub.PollReservation(pb.PollReservationRequest(token=token))
        except grpc.aio.AioRpcError as exc:
            if exc.code() == grpc.StatusCode.FAILED_PRECONDITION:
                raise ReservationCancelledError(f"reservation {token} was cancelled") from exc
            if exc.code() == grpc.StatusCode.UNAVAILABLE:
                raise ReservationCancelledError("the coordinator went away while waiting") from exc
            raise
        state = Reservation.from_pb2(response.reservation).state
        if state is ReservationState.allocated:
            return
        if state is not ReservationState.waiting:
            raise RuntimeError(f"reservation {token} is {state.name}")
        if on_wait is not None:
            on_wait()
            on_wait = None
        await asyncio.sleep(POLL_EVERY)


async def _acquire(session: ClientSession, place: str) -> None:
    """Acquire `place` as this session's owner.

    Args:
        session: The open session.
        place: The place's name.
    """
    await session.stub.AcquirePlace(pb.AcquirePlaceRequest(placename=place))


async def _release(session: ClientSession, place: str) -> None:
    """Release `place`.

    Args:
        session: The open session.
        place: The place's name.
    """
    await session.stub.ReleasePlace(pb.ReleasePlaceRequest(placename=place))


async def _cancel(session: ClientSession, token: str) -> bool:
    """Cancel a reservation; whether it was there.

    Args:
        session: The open session.
        token: The reservation's token.

    Returns:
        Whether it was there.

    Raises:
        grpc.aio.AioRpcError: The call failed for any reason but the reservation being absent.
    """
    try:
        await session.stub.CancelReservation(pb.CancelReservationRequest(token=token))
    except grpc.aio.AioRpcError as exc:
        if exc.code() == grpc.StatusCode.FAILED_PRECONDITION:
            return False
        raise
    return True


async def _places(session: ClientSession) -> dict[str, Place]:
    """Every place's name, tags and holder, as this session last heard them from the coordinator.

    Args:
        session: The open session.

    Returns:
        Place name to the place.
    """
    return {name: Place(dict(place.tags), place.acquired) for name, place in session.places.items()}


@contextmanager
def line(place: str, prio: float, on_wait: Callable[[], None] | None = None) -> Generator[None]:
    """Wait in `place`'s line at `prio`, hold the place, and release it and cancel on the way out.

    Args:
        place: The place's name.
        prio: The reservation's priority; labgrid serves the highest first.
        on_wait: Called once, on the first poll that finds the place
            taken. It runs on the adapter's loop thread and must not call back into the adapter:
            `holder()` from there deadlocks.

    Yields:
        None: While the place is held.

    Raises:
        ReservationCancelledError: The reservation was cancelled, or the coordinator went away, while waiting.
    """
    token = _call(_reserve, place, prio)
    try:
        _call(_wait, token, on_wait)
        _call(_acquire, place)
        try:
            yield
        finally:
            _call(_release, place)
    finally:
        with contextlib.suppress(LabgridError):
            _call(_cancel, token)


def tags() -> dict[str, dict[str, str]]:
    """The tags of every place.

    Returns:
        Place name to its tags.
    """
    return {name: place.tags for name, place in _call(_places).items()}


def holder(place: str) -> str | None:
    """The user holding `place`.

    Args:
        place: The place's name.

    Returns:
        The user part of the holder's name; None when the place is free.
    """
    owner = _call(_places)[place].holder
    return _user(owner) if owner else None


def waiting(place: str) -> list[Waiter]:
    """The reservations waiting for `place`, in the order labgrid serves them.

    Args:
        place: The place's name.

    Returns:
        Highest priority first, then oldest.
    """
    waits = [
        each
        for each in _call(_reservations)
        if each.state in (ReservationState.waiting, ReservationState.allocated)
        and each.filters["main"].get("name") == place
    ]
    waits.sort(key=lambda each: (-each.prio, each.created))
    return [Waiter(each.id, _user(each.owner), each.created) for each in waits]


def cancel(token: str) -> bool:
    """Cancel a reservation by its token.

    Args:
        token: The reservation's token.

    Returns:
        Whether it was there.
    """
    return _call(_cancel, token)
