"""A real `labgrid-coordinator` on a free port, and what a test reads of it.

Nothing labgrid-shaped is faked. The reads go through labgrid's own generated gRPC client and the
writes through `labgrid-client`, so both are independent of the bench's own labgrid adapter.
"""

import os
import socket
import subprocess
import sys
from pathlib import Path

import grpc
from labgrid.remote.generated import labgrid_coordinator_pb2 as pb
from labgrid.remote.generated import labgrid_coordinator_pb2_grpc as pb_grpc
from tenacity import RetryError, Retrying, retry_if_result, stop_after_delay, wait_fixed

BIN = Path(sys.executable).parent
HOST = socket.gethostname()
STATES = {0: "waiting", 1: "allocated", 2: "acquired", 3: "expired", 4: "invalid"}


def eventually(holds, meaning, timeout=15.0):
    """Wait until `holds()` is truthy; fail with `meaning` after `timeout` seconds.

    Returns:
        object: The first truthy value `holds()` returned.
    """
    waiting = Retrying(
        stop=stop_after_delay(timeout),
        wait=wait_fixed(0.05),
        retry=retry_if_result(lambda value: not value),
    )
    try:
        return waiting(holds)
    except RetryError:
        raise AssertionError(f"timed out waiting for: {meaning}") from None


class Coordinator:
    """One running coordinator, with its places and who holds or waits for them.

    Args:
        address (str): `host:port` the coordinator listens on.
        process (subprocess.Popen): The coordinator.
    """

    def __init__(self, address, process):
        self.address, self.process = address, process
        self._stub = pb_grpc.CoordinatorStub(grpc.insecure_channel(address))

    def client(self, *args, user=None, check=True):
        """Run one `labgrid-client` command as `user`, and return its standard output.

        Raises:
            subprocess.CalledProcessError: The command failed.
        """
        env = {**os.environ, "LG_COORDINATOR": self.address}
        if user:
            env["LG_USERNAME"] = user
        done = subprocess.run(
            [str(BIN / "labgrid-client"), *args],
            env=env,
            capture_output=True,
            text=True,
            check=check,
        )
        return done.stdout

    def create_place(self, name, **tags):
        """Create a place with no hardware, tagged as given."""
        self.client("-p", name, "create")
        if tags:
            self.client("-p", name, "set-tags", *(f"{key}={value}" for key, value in tags.items()))

    def acquire(self, place, user):
        """Hold `place` as `user`."""
        self.client("-p", place, "acquire", user=user)

    def release(self, place, user):
        """Release `place` as `user`."""
        self.client("-p", place, "release", user=user)

    def reserve(self, place, user, priority):
        """Queue a reservation of `place` as `user`; it waits while the place is held."""
        self.client("reserve", f"--prio={priority}", f"name={place}", user=user)

    def _places(self):
        """Every place the coordinator holds, as labgrid's own messages."""
        return self._stub.GetPlaces(pb.GetPlacesRequest()).places

    def holder(self, place):
        """The name that holds `place` (`LG_USERNAME`), or None."""
        for each in self._places():
            if each.name == place and each.acquired:
                return each.acquired.split("/", 1)[1]
        return None

    def reservations(self):
        """Every reservation: `{token, name, state, prio, created, place}`, in listing order."""
        found = []
        for each in self._stub.GetReservations(pb.GetReservationsRequest()).reservations:
            wanted = next((f.filter.get("name") for f in each.filters.values()), None)
            found.append(
                {
                    "token": each.token,
                    "name": each.owner.split("/", 1)[1],
                    "state": STATES[each.state],
                    "prio": float(each.prio),
                    "created": each.created,
                    "place": wanted,
                }
            )
        return found

    def waiting(self, place):
        """Names waiting for `place`, in the line's order: priority high to low, then age."""
        waiting = [
            r for r in self.reservations() if r["place"] == place and r["state"] == "waiting"
        ]
        waiting.sort(key=lambda r: (-r["prio"], r["created"]))
        return [r["name"] for r in waiting]

    def reservation_of(self, name):
        """The one reservation held by `name`, or None."""
        return next((r for r in self.reservations() if r["name"] == name), None)

    def cancel(self, name):
        """Cancel `name`'s reservation from outside, as an operator would."""
        self.client("cancel-reservation", self.reservation_of(name)["token"])

    def clear(self):
        """Cancel every reservation, and release and delete every place."""
        for reservation in self.reservations():
            self.client("cancel-reservation", reservation["token"])
        for each in self._places():
            if each.acquired:
                self.client("-p", each.name, "release", "-k", check=False)
            self.client("-p", each.name, "delete")

    def stop(self):
        """Stop the coordinator."""
        self.process.terminate()
        try:
            self.process.wait(10)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()


def start_coordinator(directory):
    """Start `labgrid-coordinator` on a free port with `directory` as its state directory.

    Args:
        directory (pathlib.Path): Where the coordinator keeps its files.

    Returns:
        Coordinator: Once it answers `labgrid-client places`.
    """
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        port = probe.getsockname()[1]
    address = f"127.0.0.1:{port}"
    directory.mkdir(parents=True, exist_ok=True)
    log = (directory / "coordinator.log").open("wb")
    process = subprocess.Popen(
        [str(BIN / "labgrid-coordinator"), "--listen", address],
        cwd=directory,
        stdout=log,
        stderr=subprocess.STDOUT,
    )
    coordinator = Coordinator(address, process)

    def answers():
        try:
            coordinator.client("places")
        except subprocess.CalledProcessError:
            return False
        return True

    try:
        eventually(answers, "the coordinator answers", timeout=30)
    except AssertionError:
        coordinator.stop()
        raise
    return coordinator
