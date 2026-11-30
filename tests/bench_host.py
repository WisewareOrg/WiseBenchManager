"""A bench host for whole jobs: a real labgrid coordinator, a toy layer, the bench's state folder.

Nothing labgrid-shaped is faked. The coordinator is labgrid's own, on a free local port, read and
driven through `labgrid-client` as the owner would. The toy layer is a git repository whose hooks
and suites append one JSON line per step to a log outside every tree. The bench runs as its
installed `bench` command against a copy of the package in the fake clone, so the detached job
it starts finds the same clone.
"""

import contextlib
import inspect
import json
import os
import shutil
import signal
import socket
import subprocess
import sys
import uuid
from dataclasses import dataclass
from pathlib import Path

from helpers import git, head_sha, repo_with_one_commit
from tenacity import (
    Retrying,
    retry_if_exception_type,
    retry_if_result,
    stop_after_delay,
    wait_fixed,
)

import wisebench
from wisebench import check

BIN = Path(sys.executable).parent
MACHINE = "raspberrypi0-wifi"


def eventually(seconds=30):
    """A tenacity loop that retries an `AssertionError` every 0.1 s for `seconds`, then reraises."""
    return Retrying(
        stop=stop_after_delay(seconds),
        wait=wait_fixed(0.1),
        retry=retry_if_exception_type(AssertionError),
        reraise=True,
    )


@dataclass(frozen=True)
class Reservation:
    """One reservation as `labgrid-client reservations` lists it.

    Args:
        token (str): The reservation's token.
        user (str): The user part of its owner, `<host>/<user>`.
        state (str): `waiting`, `allocated`, `acquired`, ...
        prio (float): Its priority; labgrid lists it only when it is not 0.
        filters (dict[str, str]): Its `main` filter, key to value.
    """

    token: str
    user: str
    state: str
    prio: float
    filters: dict


class Coordinator:
    """A running `labgrid-coordinator`, driven through `labgrid-client`.

    Args:
        address (str): `host:port` it listens on.
    """

    def __init__(self, address):
        self.address = address

    @classmethod
    @contextlib.contextmanager
    def started(cls, directory):
        """Start a coordinator in `directory` on a free port; stop it on exit."""
        directory.mkdir(parents=True)
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        running = cls(f"127.0.0.1:{port}")
        with (directory / "coordinator.log").open("w") as log:
            process = subprocess.Popen(
                [BIN / "labgrid-coordinator", "-l", running.address],
                cwd=directory,
                stdout=log,
                stderr=subprocess.STDOUT,
            )
            try:
                for attempt in eventually(20):
                    with attempt:
                        assert running.answers(), f"the coordinator at {running.address} answers"
                yield running
            finally:
                process.terminate()
                try:
                    process.wait(5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()

    def client(self, *args, user="owner"):
        """Run `labgrid-client <args>` as `user`; its stdout. Fails the test on a nonzero exit."""
        env = {**os.environ, "LG_COORDINATOR": self.address, "LG_USERNAME": user}
        return subprocess.run(
            [BIN / "labgrid-client", *args], env=env, capture_output=True, text=True, check=True
        ).stdout

    def answers(self):
        """Whether the coordinator answers a `places` call."""
        try:
            self.client("places")
        except subprocess.CalledProcessError:
            return False
        return True

    def create_place(self, name, **tags):
        """Create a place, tagged as given, as the owner does with `create` and `set-tags`."""
        self.client("-p", name, "create")
        if tags:
            self.client("-p", name, "set-tags", *(f"{key}={value}" for key, value in tags.items()))

    def hold(self, place, user="someone"):
        """Acquire `place` as `user`, someone who is not the bench."""
        self.client("-p", place, "acquire", user=user)

    def release(self, place, user="someone"):
        """Release `place`, held by `user`."""
        self.client("-p", place, "release", user=user)

    def holder(self, place):
        """The `<host>/<user>` holding `place`, or None."""
        for line in self.client("-p", place, "show").splitlines():
            key, _, value = line.strip().partition(": ")
            if key == "acquired":
                return None if value == "None" else value
        raise RuntimeError(f"`show` of {place} has no acquired line")

    def reservations(self):
        """Every reservation the coordinator holds, as `Reservation`s."""
        found, fields, section = [], None, None
        for line in self.client("reservations").splitlines():
            if line.startswith("Reservation '"):
                fields, section = {"filters": {}}, None
                found.append(fields)
                continue
            key, _, value = line.strip().partition(":")
            value = value.strip()
            if line.startswith("  ") and not line.startswith("    "):
                section = key
            if key == "main" and section == "filters":
                fields["filters"] = dict(pair.split("=", 1) for pair in value.split())
            elif key in ("owner", "token", "state", "prio"):
                fields[key] = value
        return [
            Reservation(
                token=each["token"],
                user=each["owner"].split("/", 1)[1],
                state=each["state"],
                prio=float(each.get("prio", "0")),
                filters=each["filters"],
            )
            for each in found
        ]

    def reservations_once(self, holds, seconds=30):
        """Wait up to `seconds` for the reservations to satisfy `holds`; the last ones read."""
        waiting = Retrying(
            stop=stop_after_delay(seconds),
            wait=wait_fixed(0.1),
            retry=retry_if_result(lambda found: not holds(found)),
            retry_error_callback=lambda state: state.outcome.result(),
        )
        return waiting(self.reservations)

    def cancel(self, token):
        """Cancel a reservation by its token, as the owner cancels a job."""
        self.client("cancel-reservation", token)


class ToyLayer:
    """A layer repository whose hooks and suites log each step and do what a control file says.

    Every step appends `{step, cwd, head, env, args}` to `log`: `env` holds the `BENCH_*`
    variables it saw, `args` the pytest arguments of a suite. `control` maps a step to `fail`
    (a hook exits 1, a suite's test fails), `fault` (a suite's pytest exits 3) or `overrun` (a
    suite's test sends the job, its pytest's parent, the `SIGALRM` a hold past its limit gets,
    then sleeps) or `killed` (a suite's test kills the job with `SIGKILL`, then passes); every
    other step passes. The bundle hook writes `candidate.raucb` into
    `BENCH_IMAGE_DIR`.

    Args:
        origin (pathlib.Path): The repository.
        sha (str): Its one commit.
    """

    def __init__(self, directory):
        self.origin = directory / "origin"
        self.log = directory / "steps.jsonl"
        self.control = directory / "control.json"
        self.origin.mkdir(parents=True)
        repo_with_one_commit(self.origin)
        tools = self.origin / "tools"
        tools.mkdir()
        (tools / "step.py").write_text(_STEP.format(log=str(self.log), control=str(self.control)))
        hook = f"{sys.executable} tools/step.py"
        (self.origin / "bench.toml").write_text(
            "[hooks]\n"
            f'precondition = "{hook} precondition"\n'
            f'build = "{hook} build"\n'
            f'bundle = "{hook} bundle && touch \\"$BENCH_IMAGE_DIR/candidate.raucb\\""\n'
            "[tests]\n"
            'host_suite = "host_suite"\n'
            'target_suite = "target_suite"\n'
        )
        (self.origin / "pyproject.toml").write_text('[project]\nname = "layer"\nversion = "0"\n')
        for suite in ("host_suite", "target_suite"):
            (self.origin / suite).mkdir()
            (self.origin / suite / f"test_{suite}.py").write_text(_SUITE.format(step=suite))
        git(self.origin, "add", ".")
        git(self.origin, "commit", "-q", "-m", "toy layer")
        self.sha = head_sha(self.origin)

    def commit(self, subject):
        """Add a commit to the layer; its sha."""
        with (self.origin / "commits.txt").open("a") as commits:
            commits.write(f"{subject}\n")
        git(self.origin, "add", "commits.txt")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def clone_to(self, path):
        """Clone the layer to `path`, as the owner makes a tree of the bench."""
        path.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["git", "clone", "-q", str(self.origin), str(path)], check=True, capture_output=True
        )

    def make(self, **outcomes):
        """Make the named steps `fail` or `fault` in every run from here on."""
        self.control.write_text(json.dumps(outcomes))

    def steps(self):
        """Every step logged so far, in order, as `Step`s."""
        if not self.log.exists():
            return []
        return [Step(**json.loads(line)) for line in self.log.read_text().splitlines()]


@dataclass(frozen=True)
class Step:
    """One logged step of the toy layer.

    Args:
        step (str): `precondition`, `build`, `bundle`, `host_suite` or `target_suite`.
        cwd (str): The directory it ran in.
        head (str): The commit checked out there.
        env (dict[str, str]): The `BENCH_*` variables it saw.
        args (list[str]): A suite's pytest arguments; empty for a hook.
    """

    step: str
    cwd: str
    head: str
    env: dict
    args: list


_STEP = '''"""Log one step of the toy layer, and do what the control file says."""
import json
import os
import signal
import subprocess
import sys
import time
from pathlib import Path

LOG = Path({log!r})
CONTROL = Path({control!r})


def record(step, args=()):
    head = subprocess.run(
        ["git", "rev-parse", "HEAD"], capture_output=True, text=True
    ).stdout.strip()
    env = {{key: value for key, value in os.environ.items() if key.startswith("BENCH_")}}
    with LOG.open("a") as log:
        line = {{"step": step, "cwd": os.getcwd(), "head": head, "env": env, "args": list(args)}}
        log.write(json.dumps(line) + "\\n")
    outcome = json.loads(CONTROL.read_text()).get(step, "pass") if CONTROL.exists() else "pass"
    if outcome == "overrun":
        os.kill(os.getppid(), signal.SIGALRM)
        time.sleep(60)
    if outcome == "killed":
        os.kill(os.getppid(), signal.SIGKILL)
    return outcome


if __name__ == "__main__":
    sys.exit(0 if record(sys.argv[1]) == "pass" else 1)
'''

_SUITE = """import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "tools"))
from step import record


def test_{step}(request):
    outcome = record("{step}", request.config.invocation_params.args)
    if outcome == "fault":
        pytest.exit("toy fault", returncode=3)
    assert outcome == "pass"
"""


class BenchHost:
    """The bench's clone and state folder, the `bench` command, and the jobs it starts.

    The clone gets a copy of the package under test, found first through `PYTHONPATH`, so a job
    the bench starts in the background resolves the same clone. `systemctl` on the bench's
    `PATH` is a stub logging its arguments, so no job reaches the host's timers. Every process
    the bench starts carries a marker in its environment; `jobs()` finds them by it. All three
    are set in this process's environment, so a job the bench starts from inside the test
    process, as a tick does, carries them too.

    Args:
        root (pathlib.Path): The fake clone, the bench's state folder.
        scratch (pathlib.Path): A directory outside the clone for the stubs and their logs.
        monkeypatch (pytest.MonkeyPatch): Restores the environment at teardown.
    """

    def __init__(self, root, scratch, monkeypatch):
        self.root = root
        name, value = "WISEBENCH_TEST_JOB", uuid.uuid4().hex
        self.marker = f"{name}={value}"
        package = Path(wisebench.__spec__.origin).parent
        shutil.copytree(
            package,
            root / "src" / "wisebench",
            dirs_exist_ok=True,
            ignore=shutil.ignore_patterns("__pycache__"),
        )
        stubs = scratch / "stub-bin"
        stubs.mkdir()
        self.systemctl_log = scratch / "systemctl.log"
        (stubs / "systemctl").write_text(f'#!/bin/sh\necho "$*" >> {self.systemctl_log}\n')
        (stubs / "systemctl").chmod(0o755)
        monkeypatch.setenv("PYTHONPATH", str(root / "src"))
        monkeypatch.setenv("PATH", f"{stubs}{os.pathsep}{os.environ['PATH']}")
        monkeypatch.setenv(name, value)

    def board(self, name):
        """The folder of board `name`."""
        return self.root / "boards" / name

    def add_board(self, name, layer):
        """Give board `name` its access file, naming its place, and its checkout of `layer`."""
        board = self.board(name)
        board.mkdir(parents=True)
        (board / "env.yaml").write_text(
            f"targets:\n  main:\n    resources:\n      RemotePlace:\n        name: {name}\n"
        )
        layer.clone_to(board / "checkout")

    def add_builder(self, layer):
        """Make `builder/`, the builder's clone of `layer`."""
        layer.clone_to(self.root / "builder")

    def image(self, sha, machine=MACHINE):
        """The folder a finished image of `sha` for `machine` is kept in."""
        return self.root / "images" / sha / machine

    def records(self, board):
        """Every run's `bench.log` in board `board`'s records."""
        return sorted((self.board(board) / "records").glob("*/bench.log"))

    def disabled(self, board):
        """Board `board`'s `DISABLED` file."""
        return self.board(board) / "records" / "DISABLED"

    def systemctl_calls(self):
        """The arguments of every `systemctl` call a job made, one string each."""
        if not self.systemctl_log.exists():
            return []
        return self.systemctl_log.read_text().splitlines()

    def run(self, *args):
        """Run the installed `bench` command with `args`; the finished `CompletedProcess`."""
        return subprocess.run(
            [BIN / "bench", *args],
            cwd=self.root.parent,
            capture_output=True,
            text=True,
            timeout=60,
        )

    def jobs(self):
        """The pids of every live process the bench started."""
        needle = self.marker.encode() + b"\0"
        found = []
        for proc in Path("/proc").iterdir():
            if not proc.name.isdigit():
                continue
            try:
                if needle in (proc / "environ").read_bytes():
                    found.append(int(proc.name))
            except OSError:
                continue
        return found

    def jobs_after_waiting(self, seconds=60):
        """Wait up to `seconds` for every process the bench started to end; those still alive."""
        waiting = Retrying(
            stop=stop_after_delay(seconds),
            wait=wait_fixed(0.1),
            retry=retry_if_result(bool),
            retry_error_callback=lambda state: state.outcome.result(),
        )
        return waiting(self.jobs)

    def kill_jobs(self):
        """Kill every process the bench started and is still alive."""
        for pid in self.jobs():
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)


REAL_INIT = check.Check.__init__


class GitHub:
    """The merge queue and the check runs on its commits, as the tick's `Check` sees them.

    Args:
        entries (list[dict]): The merge queue, `{pr, title, sha}` each.
        runs (list[tuple[str, str]]): `(sha, check name)` of every check run on a commit.
        started (list[tuple[str, str]]): `(sha, check name)` of every check run `start` made.
    """

    def __init__(self, monkeypatch):
        self.entries, self.runs, self.started = [], [], []
        github = self

        def __init__(self, repo, app_id, private_key, check, machine):
            inspect.signature(REAL_INIT).bind(self, repo, app_id, private_key, check, machine)
            self.name = f"{check} ({machine})"

        def merge_queue(self):
            return [dict(entry) for entry in github.entries]

        def posted(self, sha):
            return (sha, self.name) in github.runs

        def start(self, sha):
            github.runs.append((sha, self.name))
            github.started.append((sha, self.name))
            return len(github.runs)

        def complete(self, check_id, conclusion, title, summary):
            pass

        for fake in (__init__, merge_queue, posted, start, complete):
            monkeypatch.setattr(check.Check, fake.__name__, fake, raising=False)
