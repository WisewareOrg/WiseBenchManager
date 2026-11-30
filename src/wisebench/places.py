"""Place: a board as a labgrid place -- its tags, and holding it for a stretch of a run.

Every call is a `labgrid-client` command run under the caller's `LG_USERNAME` and `LG_HOSTNAME`,
which name the holder to the coordinator.
"""

import os
import socket
import subprocess
import sys
from contextlib import contextmanager

from wisebench.bench_test import BenchFailure


class Place:
    """One labgrid place, named as its board is."""

    def __init__(self, name):
        """Bind one Place to a place name.

        Args:
            name (str): The place's name, which is the board's name.
        """
        self.name = name

    def _client(self, *args):
        """Run one `labgrid-client` command and return its standard output.

        Raises:
            BenchFailure: The command failed, or `labgrid-client` could not be started.
        """
        command = [sys.executable, "-m", "labgrid.remote.client", *args]
        try:
            done = subprocess.run(command, capture_output=True, text=True, check=True)
        except (OSError, subprocess.CalledProcessError) as exc:
            detail = getattr(exc, "stderr", None) or str(exc)
            lines = detail.strip().splitlines()
            raise BenchFailure(
                f"labgrid-client {' '.join(args)}: {lines[-1] if lines else 'failed'}"
            ) from exc
        return done.stdout

    def tags(self):
        """The place's tags, such as `machine` and `ci`.

        Returns:
            dict[str, str]: Tag to value.

        Raises:
            BenchFailure: labgrid is unreachable or has no such place.
        """
        for line in self._client("-p", self.name, "show").splitlines():
            if line.strip().startswith("tags:"):
                pairs = line.partition(":")[2].split(",")
                return dict(pair.strip().split("=", 1) for pair in pairs)
        return {}

    def release_stale(self):
        """Release the place if the board's own name holds it; a hold by anyone else stays.

        Raises:
            BenchFailure: labgrid is unreachable or has no such place.
        """
        host = os.environ.get("LG_HOSTNAME", socket.gethostname())
        self._client("-p", self.name, "release-from", f"{host}/{self.name}")

    @contextmanager
    def hold(self, priority):
        """Reserve the place, wait for it, acquire it, and release it after, whatever happens.

        Args:
            priority (int): The reservation's priority; a higher one is served first.

        Yields:
            None: Once the place is held.

        Raises:
            BenchFailure: labgrid failed to reserve, acquire or release the place.
        """
        out = self._client(
            "reserve", "--wait", "--shell", f"--prio={priority}", f"name={self.name}"
        )
        token = out.partition("LG_TOKEN=")[2].split()[0]
        try:
            self._client("-p", self.name, "acquire")
            try:
                yield
            finally:
                self._client("-p", self.name, "release")
        finally:
            self._client("cancel-reservation", token)
