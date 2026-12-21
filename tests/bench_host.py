"""A bench host for whole jobs: a real labgrid coordinator, a layer mock, the bench's state folder.

Nothing labgrid-shaped is faked. The coordinator is labgrid's own, on a free local port, read and
driven through `labgrid-client` as the owner would. The layer mock is a git repository whose hooks
and suites append one JSON line per step to a log outside every tree. The bench runs as its
installed `bench` command against a copy of the package outside the state folder, so the
detached job it starts runs the code under test.
"""

import contextlib
import functools
import inspect
import json
import os
import shutil
import signal
import socket
import subprocess
import sys
import time
import uuid
from dataclasses import dataclass
from pathlib import Path

from helpers import MACHINE, git, head_sha, repo_with_one_commit, worktrees
from tenacity import (
    Retrying,
    retry_if_exception_type,
    retry_if_result,
    stop_after_delay,
    wait_fixed,
)

import wisebench
from wisebench.lab import bench_run, check, labgrid_adapter

BIN = Path(sys.executable).parent
GITHUB_REPO = "acme/layer"


def eventually(seconds=30):
    """A tenacity loop that retries an `AssertionError` every 0.1 s for `seconds`, then reraises."""
    return Retrying(
        stop=stop_after_delay(seconds),
        wait=wait_fixed(0.1),
        retry=retry_if_exception_type(AssertionError),
        reraise=True,
    )


def until(read, holds, seconds):
    """Call `read` every 0.1 s until its result `holds`, for at most `seconds`; the last result."""
    waiting = Retrying(
        stop=stop_after_delay(seconds),
        wait=wait_fixed(0.1),
        retry=retry_if_result(lambda result: not holds(result)),
        retry_error_callback=lambda state: state.outcome.result(),
    )
    return waiting(read)


@dataclass(frozen=True)
class Reservation:
    """One reservation as `labgrid-client reservations` lists it.

    Args:
        token (str): The reservation's token.
        user (str): The user part of its owner, `<host>/<user>`.
        state (str): `waiting`, `allocated`, `acquired`, ...
        prio (float): Its priority; labgrid lists it only when it is not 0.
        filters (dict[str, str]): Its `main` filter, key to value.
        created (str): When it was made, as labgrid prints it; sorts in time order.
    """

    token: str
    user: str
    state: str
    prio: float
    filters: dict
    created: str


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
            running.process = process
            try:
                for attempt in eventually(20):
                    with attempt:
                        assert running.answers(), f"the coordinator at {running.address} answers"
                yield running
            finally:
                labgrid_adapter.close()
                took = running.terminate()
            assert took < 1, (
                f"the coordinator took {took:.1f} s to stop: a client still holds a session"
            )

    def terminate(self):
        """Stop the coordinator as its owner does, with SIGTERM; the seconds it took to exit.

        The coordinator waits up to 5 s for an open session to end; past 10 s it is killed.
        """
        since = time.monotonic()
        self.process.terminate()
        try:
            self.process.wait(10)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()
        return time.monotonic() - since

    def stop(self):
        """Stop the coordinator, as a crash would."""
        self.process.kill()
        self.process.wait()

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
            elif key in ("owner", "token", "state", "prio", "created"):
                fields[key] = value
        return [
            Reservation(
                token=each["token"],
                user=each["owner"].split("/", 1)[1],
                state=each["state"],
                prio=float(each.get("prio", "0")),
                filters=each["filters"],
                created=each["created"],
            )
            for each in found
        ]

    def reservations_once(self, holds, seconds=30):
        """Wait up to `seconds` for the reservations to satisfy `holds`; the last ones read."""
        return until(self.reservations, holds, seconds)

    def cancel(self, token):
        """Cancel a reservation by its token, as the owner cancels a job."""
        self.client("cancel-reservation", token)


_LAYER_MOCK_PYPROJECT = """[project]
name = "layer"
version = "0"
requires-python = ">=3.13"

[dependency-groups]
dev = ["wisebench", "pytest"]

[tool.uv]
package = false

[tool.uv.sources]
wisebench = {{ path = "{checkout}" }}
"""


class LayerProject:
    """The locked uv project every layer mock commits, with the uv cache its jobs sync from.

    Made once per test session: the session's only network phase. The project pins `wisebench`
    from this checkout as a non-editable uv path source, with pytest in its `dev` group. `uv lock`
    and one `uv sync --locked` read PyPI once and fill `cache` with every wheel and the build
    environment, so each job syncs `UV_OFFLINE=1` from it. That environment must be built on the
    interpreter running the tests, or the session fails here.

    Args:
        root (pathlib.Path): An empty directory the project is made in.

    Attributes:
        cache (pathlib.Path): The uv cache the jobs read.
        pyproject (str): The `pyproject.toml` text, which `LayerMock` commits.
        lock (str): The `uv.lock` text, which `LayerMock` commits.
    """

    def __init__(self, root):
        self.cache = root / "uv-cache"
        template = root / "template"
        template.mkdir()
        checkout = Path(wisebench.__spec__.origin).parent.parent
        self.pyproject = _LAYER_MOCK_PYPROJECT.format(checkout=checkout)
        (template / "pyproject.toml").write_text(self.pyproject)
        env = {**os.environ, "UV_CACHE_DIR": str(self.cache)}
        for args in (("lock",), ("sync", "--locked")):
            subprocess.run(
                ["mise", "exec", "--", "uv", *args],
                cwd=template,
                env=env,
                check=True,
                capture_output=True,
            )
        self.lock = (template / "uv.lock").read_text()
        built_on = _venv_home(template / ".venv")
        assert built_on == Path(sys.base_prefix) / "bin", (
            f"the layer's environment is built on {built_on}, not the interpreter running the "
            f"tests, {sys.base_prefix}: a test's HOME hid the one uv would pick"
        )


def _venv_home(venv):
    """The directory of the interpreter `venv` was built on, from its `pyvenv.cfg`."""
    for line in (venv / "pyvenv.cfg").read_text().splitlines():
        key, _, value = line.partition("=")
        if key.strip() == "home":
            return Path(value.strip())
    raise RuntimeError(f"{venv}/pyvenv.cfg names no home")


class LayerMock:
    """A layer repository whose hooks and suites log each step and do what a control file says.

    Every step appends `{step, cwd, head, env, args}` to `log`: `env` holds the `BENCH_*`
    variables it saw, `args` the pytest arguments of a suite. `control` maps a step to `fail`
    (a hook exits 1, a suite's test fails), `fault` (a suite's pytest exits 3) or `overrun` (a
    suite's test sends the job, its pytest's parent, the `SIGALRM` a hold past its limit gets,
    then sleeps), `killed` (a suite's test kills the job with `SIGKILL`, then passes), `hang`
    (a suite's test sleeps a minute) or `overrun with a child` (the first time only: the step
    starts a child that logs `term <time>` and, a second later, `exit <time>` to `child.log` on
    `SIGTERM`, then sends the job `SIGALRM` and sleeps); every other step passes. The bundle hook
    publishes `update-bundle-<machine>.raucb` under `build/deploy/images/<machine>` in its own
    working directory and knows nothing of where the bench keeps images; a suite logs its
    `bench_image` fixture. The layer is a locked uv project whose `dev` group pins
    `wisebench` from the checkout under test.

    Args:
        directory (pathlib.Path): Where the repository, `origin`, and the log and control files go.
        project (LayerProject): The session's locked project, which the layer commits.

    Attributes:
        origin (pathlib.Path): The repository.
        sha (str): Its first commit with the layer mock's hooks and suites.
    """

    def __init__(self, directory, project):
        self.origin = directory / "origin"
        self.log = directory / "steps.jsonl"
        self.control = directory / "control.json"
        self.origin.mkdir(parents=True)
        repo_with_one_commit(self.origin)
        tools = self.origin / "tools"
        tools.mkdir()
        (tools / "step.py").write_text(
            _STEP.format(log=str(self.log), control=str(self.control), job=bench_run.__name__)
        )
        hook = f"{sys.executable} tools/step.py"
        published, bundle = f"build/deploy/images/{MACHINE}", f"update-bundle-{MACHINE}.raucb"
        (self.origin / "bench.toml").write_text(
            "[hooks]\n"
            f'precondition = "{hook} precondition"\n'
            f'build = "{hook} build"\n'
            f'bundle = "{hook} bundle && mkdir -p {published} && touch {published}/{bundle}"\n'
            "[tests]\n"
            'host_suite = "host_suite"\n'
            'target_suite = "target_suite"\n'
        )
        (self.origin / "mise.toml").write_text('[env]\nLAYER_MOCK_MISE = "applied"\n')
        (self.origin / "pyproject.toml").write_text(project.pyproject)
        (self.origin / "uv.lock").write_text(project.lock)
        (self.origin / ".gitignore").write_text(".venv/\n")
        for suite in ("host_suite", "target_suite"):
            (self.origin / suite).mkdir()
            (self.origin / suite / f"test_{suite}.py").write_text(_SUITE.format(step=suite))
        git(self.origin, "add", ".")
        git(self.origin, "commit", "-q", "-m", "layer mock")
        self.sha = head_sha(self.origin)

    def commit(self, subject):
        """Add a commit to the layer; its sha."""
        with (self.origin / "commits.txt").open("a") as commits:
            commits.write(f"{subject}\n")
        git(self.origin, "add", "commits.txt")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def set_hook(self, name, command, subject):
        """Replace hook `name`'s command in `bench.toml` and commit it as `subject`; its sha."""
        toml = self.origin / "bench.toml"
        lines = toml.read_text().splitlines(keepends=True)
        replaced = [
            f'{name} = "{command}"\n' if line.startswith(f"{name} = ") else line for line in lines
        ]
        assert replaced != lines, f"bench.toml has no hook {name}"
        toml.write_text("".join(replaced))
        git(self.origin, "add", "bench.toml")
        git(self.origin, "commit", "-q", "-m", subject)
        return head_sha(self.origin)

    def clone_to(self, path):
        """Clone the layer to `path`: a working copy of the owner's, apart from the bench's."""
        path.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["git", "clone", "-q", str(self.origin), str(path)], check=True, capture_output=True
        )

    def make(self, **outcomes):
        """Make the named steps `fail` or `fault` in every run from here on."""
        self.control.write_text(json.dumps(outcomes))

    def child_events(self):
        """The `(event, time)` lines the `overrun with a child` step's child logged."""
        log = self.log.with_name("child.log")
        if not log.exists():
            return []
        lines = [line.split() for line in log.read_text().splitlines()]
        return [(event, float(when)) for event, when in lines]

    def steps(self):
        """Every step logged so far, in order, as `Step`s."""
        if not self.log.exists():
            return []
        return [Step(**json.loads(line)) for line in self.log.read_text().splitlines()]


@dataclass(frozen=True)
class Step:
    """One logged step of the layer mock.

    Args:
        step (str): `precondition`, `build`, `bundle`, `host_suite` or `target_suite`.
        cwd (str): The directory it ran in.
        head (str): The commit checked out there.
        env (dict[str, str]): The `BENCH_*` variables it saw, and `LAYER_MOCK_MISE` if the layer's
            `mise.toml` applied.
        args (list[str]): A suite's pytest arguments; empty for a hook.
        time (float): When it ran, in seconds since the epoch.
        module (str): For a suite, the file the `wisebench` pytest plugin was imported from.
        image (str | None): The suite's `bench_image` fixture, the image file it was given; None
            when it was given none, and for a hook.
    """

    step: str
    cwd: str
    head: str
    env: dict
    args: list
    time: float
    module: str = ""
    image: str | None = None


_STEP = '''"""Log one step of the layer mock, and do what the control file says."""
import json
import os
import signal
import subprocess
import sys
import time
import time
from pathlib import Path

LOG = Path({log!r})
CONTROL = Path({control!r})


def record(step, args=(), module="", image=None):
    head = subprocess.run(
        ["git", "rev-parse", "HEAD"], capture_output=True, text=True
    ).stdout.strip()
    seen = ("LAYER_MOCK_MISE",)
    env = {{
        key: value for key, value in os.environ.items() if key.startswith("BENCH_") or key in seen
    }}
    with LOG.open("a") as log:
        line = {{
            "step": step, "cwd": os.getcwd(), "head": head, "env": env, "args": list(args),
            "time": time.time(), "module": module,
            "image": None if image is None else str(image),
        }}
        log.write(json.dumps(line) + "\\n")
    outcome = json.loads(CONTROL.read_text()).get(step, "pass") if CONTROL.exists() else "pass"
    if outcome == "overrun":
        os.kill(os.getppid(), signal.SIGALRM)
        time.sleep(60)
    if outcome == "killed":
        os.kill(os.getppid(), signal.SIGKILL)
    if outcome == "hang":
        time.sleep(60)
    if outcome == "overrun with a child":
        outcome = "pass"
        once = LOG.with_name("overran")
        if not once.exists():
            once.touch()
            subprocess.Popen(["sh", "-c", CHILD.format(log=LOG.with_name("child.log"))])
            time.sleep(0.5)
            os.kill(job(), signal.SIGALRM)
            time.sleep(60)
    return outcome


CHILD = (
    "trap 'echo term $(date +%s.%N) >> {{log}}; sleep 1; echo exit $(date +%s.%N) >> {{log}}; "
    "exit 0' TERM; while :; do sleep 0.1; done"
)


def job():
    """The pid of the job above this step: the nearest ancestor running the job module."""
    pid = os.getppid()
    while pid > 1:
        if b"{job}" in Path(f"/proc/{{pid}}/cmdline").read_bytes():
            return pid
        pid = int(Path(f"/proc/{{pid}}/stat").read_text().rsplit(")", 1)[1].split()[1])
    raise RuntimeError("no job above this step")


if __name__ == "__main__":
    sys.exit(0 if record(sys.argv[1]) == "pass" else 1)
'''

_SUITE = """import sys
from pathlib import Path

import pytest

import wisebench.fixtures.plugin

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "tools"))
from step import record


def test_{step}(request, bench_image):
    outcome = record(
        "{step}",
        request.config.invocation_params.args,
        wisebench.fixtures.plugin.__file__,
        bench_image,
    )
    if outcome == "fault":
        pytest.exit("mock fault", returncode=3)
    assert outcome == "pass"
"""


class BenchHost:
    """The bench's state folder, the `bench` command, and the jobs it starts.

    A copy of the package under test, kept apart from the state folder, is found first through
    `PYTHONPATH`, so a job the bench starts in the background runs it. `systemctl` on the bench's
    `PATH` is a stub logging its arguments, so no job reaches the host's timers. Jobs sync the
    layer mock's environment offline from the session's uv cache. Every process
    the bench starts carries a marker in its environment; `jobs()` finds them by it. All three
    are set in this process's environment, so a job the bench starts from inside the test
    process, as a tick does, carries them too.

    Args:
        root (pathlib.Path): The bench's state folder.
        scratch (pathlib.Path): A directory outside the state folder for the stubs, their logs and
            the package copy.
        monkeypatch (pytest.MonkeyPatch): Restores the environment at teardown.
        project (LayerProject): The session's, whose uv cache the jobs read.
    """

    def __init__(self, root, scratch, monkeypatch, project):
        self.root = root
        name, value = "WISEBENCH_TEST_JOB", uuid.uuid4().hex
        self.marker = f"{name}={value}"
        package = Path(wisebench.__spec__.origin).parent
        copy = scratch / "job-package"
        shutil.copytree(
            package,
            copy / "wisebench",
            dirs_exist_ok=True,
            ignore=shutil.ignore_patterns("__pycache__"),
        )
        stubs = scratch / "stub-bin"
        stubs.mkdir()
        self.systemctl = stubs / "systemctl"
        self.systemctl_log = scratch / "systemctl.log"
        self.systemctl.write_text(f'#!/bin/sh\necho "$*" >> {self.systemctl_log}\n')
        self.systemctl.chmod(0o755)
        job_process = Path(__file__).parent / "job_process"
        monkeypatch.setenv("PYTHONPATH", os.pathsep.join([str(copy), str(job_process)]))
        monkeypatch.setenv("PATH", f"{stubs}{os.pathsep}{os.environ['PATH']}")
        monkeypatch.setenv(name, value)
        monkeypatch.setenv("UV_CACHE_DIR", str(project.cache))
        monkeypatch.setenv("UV_OFFLINE", "1")

    def board(self, name):
        """The folder of board `name`."""
        return self.root / "boards" / name

    def open_board(self, name):
        """Give board `name` its access file, naming its place; the bench makes the rest."""
        board = self.board(name)
        board.mkdir(parents=True)
        (board / "env.yaml").write_text(
            f"targets:\n  main:\n    resources:\n      RemotePlace:\n        name: {name}\n"
        )

    def add_board(self, name, layer):
        """Open board `name`, with the project clone and the board's worktree of it made."""
        self.open_board(name)
        self.add_worktree(layer, self.board(name) / "checkout")

    def add_builder(self, layer):
        """Make the project clone and `builder/`, its worktree."""
        self.add_worktree(layer, self.root / "builder")

    @property
    def clone(self):
        """`<state>/clone`, the one clone of the project."""
        return self.root / "clone"

    def add_clone(self, layer):
        """Make the project clone of `layer`, with no tree checked out, unless it is there."""
        if not self.clone.exists():
            subprocess.run(
                ["git", "clone", "-q", "--no-checkout", str(layer.origin), str(self.clone)],
                check=True,
                capture_output=True,
            )

    def add_worktree(self, layer, path):
        """Make the clone of `layer` if it is missing, then a detached worktree of it at `path`."""
        self.add_clone(layer)
        subprocess.run(
            ["git", "-C", str(self.clone), "worktree", "add", "-q", "--detach", str(path)],
            check=True,
            capture_output=True,
        )

    def serve_origin_as_github(self, layer, repo=GITHUB_REPO):
        """Make git read the ssh URL of `repo` on GitHub from `layer`'s origin.

        The bench clones `git@github.com:<repo>.git`; git's own `url.insteadOf`, set in the test's
        HOME, sends that URL to the local origin.
        """
        gitconfig = Path.home() / ".gitconfig"
        gitconfig.write_text(f'[url "{layer.origin}"]\n\tinsteadOf = git@github.com:{repo}.git\n')

    def worktrees(self):
        """The paths of every tree the clone has, itself included, as `git worktree list` says."""
        return worktrees(self.clone)

    def image(self, sha, machine=MACHINE):
        """The folder a finished image of `sha` for `machine` is kept in."""
        return self.root / "images" / sha / machine

    def keep_image(self, sha, machine=MACHINE):
        """Make the kept image of `sha` for `machine`, with the bundle the layer mock publishes."""
        folder = self.image(sha, machine)
        folder.mkdir(parents=True)
        (folder / f"update-bundle-{machine}.raucb").touch()

    def records(self, board):
        """Every run's `bench.log` in board `board`'s records."""
        return sorted((self.board(board) / "records").glob("*/bench.log"))

    def hold_record(self, place):
        """The text of `place`'s hold record, `<state>/holds/<place>`; None when there is none."""
        record = self.root / "holds" / place
        return record.read_text() if record.exists() else None

    def hold_records(self):
        """The places whose hold record is in `<state>/holds/`, sorted."""
        return sorted(path.name for path in (self.root / "holds").glob("*"))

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
        return until(self.jobs, lambda alive: not alive, seconds)

    def job_pids(self):
        """The pids of the live jobs themselves, `python -m <the job module>`."""
        found = []
        for pid in self.jobs():
            try:
                argv = Path(f"/proc/{pid}/cmdline").read_bytes().split(b"\0")
            except OSError:
                continue
            if bench_run.__name__.encode() in argv:
                found.append(pid)
        return found

    def job_arguments(self):
        """The arguments of each live job, decoded from the JSON its command line carries."""
        found = []
        for pid in self.jobs():
            try:
                argv = Path(f"/proc/{pid}/cmdline").read_bytes().split(b"\0")[:-1]
            except OSError:
                continue
            if bench_run.__name__.encode() in argv:
                found.append(json.loads(argv[-1]))
        return found

    def kill_jobs(self):
        """Kill every process the bench started and is still alive."""
        for pid in self.jobs():
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)


REAL_CHECK = type("RealCheck", (), dict(vars(check.Check)))


class GitHub:
    """The merge queue and the check runs on its commits, as the tick's `Check` sees them.

    In this process; `serve_jobs` fakes `complete` in the jobs the bench starts too.

    Args:
        entries (list[dict]): The merge queue, `{pr, title, sha}` each.
        runs (list[tuple[str, str]]): `(sha, check name)` of every check run on a commit.
        started (list[tuple[str, str]]): `(sha, check name)` of every check run `start` made; its
            id is its place in `runs`, counted from 1.
        completed (list[tuple]): `(check name, check_id, conclusion, title, summary)` of every
            `complete`.
    """

    def __init__(self, monkeypatch):
        self.entries, self.runs, self.started, self.completed = [], [], [], []
        self.monkeypatch, self.rules = monkeypatch, None
        github = self

        def __init__(self, repo, app_id, private_key, check, machine):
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
            github.completed.append((self.name, check_id, conclusion, title, summary))

        for fake in (__init__, merge_queue, posted, start, complete):
            monkeypatch.setattr(check.Check, fake.__name__, _bound_to_the_real(fake), raising=False)

    def serve_jobs(self, directory, pause=0, fails=None):
        """Fake GitHub inside the jobs the bench starts from here on, as `job_process` describes.

        Args:
            directory (pathlib.Path): Where the rules file and the record of completions go.
            pause (float): Seconds each `complete` waits before it answers.
            fails (str | None): What a `complete` raises after its pause; None answers.
        """
        self.rules = directory / "github.json"
        self.rules.write_text(json.dumps({"pause": pause, "fails": fails}))
        self.monkeypatch.setenv("WISEBENCH_FAKE_GITHUB", str(self.rules))

    def completed_in_jobs(self):
        """`(check name, check_id, conclusion, title, summary)` of every `complete` a job made."""
        log = Path(f"{self.rules}.completed")
        if not log.exists():
            return []
        return [tuple(json.loads(line)) for line in log.read_text().splitlines()]


def _bound_to_the_real(fake):
    """`fake`, refusing any call the real `Check` method of its name would refuse."""
    real = inspect.signature(getattr(REAL_CHECK, fake.__name__))

    @functools.wraps(fake)
    def bound(*args, **kwargs):
        real.bind(*args, **kwargs)
        return fake(*args, **kwargs)

    return bound
