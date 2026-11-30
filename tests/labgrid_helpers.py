"""A real `labgrid-coordinator` on a free port, and what a test reads of it.

Nothing labgrid-shaped is faked. The reads go through `labgrid-client`'s own output, so they are
independent of the bench's own labgrid adapter.
"""

import os
import re
import socket
import subprocess
import sys
import time
from pathlib import Path

BIN = Path(sys.executable).parent
HOST = socket.gethostname()


def eventually(holds, meaning, timeout=15.0):
    """Wait until `holds()` is truthy; fail with `meaning` after `timeout` seconds.

    Returns:
        object: The first truthy value `holds()` returned.
    """
    deadline = time.monotonic() + timeout
    while True:
        value = holds()
        if value:
            return value
        if time.monotonic() > deadline:
            raise AssertionError(f"timed out waiting for: {meaning}")
        time.sleep(0.05)


class Coordinator:
    """One running coordinator, with its places and who holds or waits for them.

    Args:
        address (str): `host:port` the coordinator listens on.
        process (subprocess.Popen): The coordinator.
    """

    def __init__(self, address, process):
        self.address, self.process = address, process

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

    def holder(self, place):
        """The name that holds `place` (`LG_USERNAME`), or None."""
        shown = self.client("-p", place, "show")
        match = re.search(r"^\s*acquired: (?!None)\S+/(\S+)$", shown, re.MULTILINE)
        return match.group(1) if match else None

    def reservations(self):
        """Every reservation: `{token, name, state, prio, created, place}`, in listing order."""
        found = []
        for block in re.split(r"^Reservation ", self.client("reservations"), flags=re.MULTILINE)[
            1:
        ]:
            fields = dict(re.findall(r"^  (\w+): (.*)$", block, re.MULTILINE))
            wanted = re.search(r"name=(\S+)", block)
            found.append(
                {
                    "token": fields["token"],
                    "name": fields["owner"].split("/", 1)[1],
                    "state": fields["state"],
                    "prio": float(fields.get("prio", 0)),
                    "created": fields["created"],
                    "place": wanted.group(1) if wanted else None,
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
        for line in self.client("places").splitlines():
            if line.strip():
                place = line.split()[0]
                self.client("-p", place, "release", "-k", check=False)
                self.client("-p", place, "delete")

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
