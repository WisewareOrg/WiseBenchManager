"""A bench over a toy layer, driven through its real command line against a real coordinator.

The toy layer's hooks and suites only record what they see (their working tree, environment,
who holds which place, whether the image folder exists) into `events.jsonl`, and obey two kinds of
file the test drops in the event directory:

- `hold-<stage>-<sha7>`: the stage waits while the file exists;
- `fail-<stage>-<sha7>`: the stage fails.

A stage is `precondition-builder`, `precondition-board`, `build`, `bundle`, `host_suite` or
`target_suite`. The layer's bundle hook writes `image.bin` into `BENCH_IMAGE_DIR`.
"""

import contextlib
import json
import os
import re
import signal
import subprocess
import sys
import time
from pathlib import Path

from helpers import MACHINE, git, head_sha, repo_with_one_commit
from labgrid_helpers import BIN, eventually

LIB = '''"""What the toy layer's hooks and suites record, and obey."""
import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

LOG = Path(os.environ["TOY_LOG"])
FIELDS = ("BENCH_IMAGE_DIR", "BENCH_HOLDS_BUILD", "BENCH_MACHINE", "BENCH_PRIORITY", "BENCH_SHA",
          "BENCH_SKIP_BUILD", "LG_USERNAME")


def holders():
    out = subprocess.run(["labgrid-client", "who"], capture_output=True, text=True).stdout
    found = {}
    for line in out.splitlines()[1:]:
        parts = line.split()
        if len(parts) >= 3:
            found[parts[2]] = parts[0]
    return found


def stage_name(stage):
    if stage == "precondition":
        return "precondition-" + ("builder" if Path.cwd().name == "builder" else "board")
    return stage


def read_image(image):
    path = Path(image) / "image.bin" if image else None
    return path.read_text() if path and path.is_file() else None


def record(stage):
    name = stage_name(stage)
    sha7 = os.environ["BENCH_SHA"][:7]
    image = os.environ.get("BENCH_IMAGE_DIR")
    head = subprocess.run(
        ["git", "rev-parse", "HEAD"], capture_output=True, text=True
    ).stdout.strip()
    entry = {
        "stage": name,
        "cwd": str(Path.cwd()),
        "head": head,
        "env": {key: os.environ.get(key) for key in FIELDS},
        "holders": holders(),
        "image_dir_exists": bool(image) and Path(image).is_dir(),
        "final_exists": bool(image) and Path(image.removesuffix(".partial")).is_dir(),
        "image": read_image(image),
    }
    with open(LOG / "events.jsonl", "a") as events:
        events.write(json.dumps(entry) + "\\n")
    while (LOG / f"hold-{name}-{sha7}").exists():
        time.sleep(0.05)
    if (LOG / f"fail-{name}-{sha7}").exists():
        return False
    return True
'''

HOOK = """import os
import sys
from pathlib import Path

sys.path.insert(0, os.getcwd())
import toylib

stage = sys.argv[1]
ok = toylib.record(stage)
if stage == "bundle":
    out = Path(os.environ["BENCH_IMAGE_DIR"])
    out.mkdir(parents=True, exist_ok=True)
    (out / ("image.bin" if ok else "half.bin")).write_text(os.environ["BENCH_SHA"])
sys.exit(0 if ok else 1)
"""

SUITE = """import os
import sys

sys.path.insert(0, os.getcwd())
import toylib


def test_{stage}():
    assert toylib.record("{stage}")
"""


def toy_files(python):
    """The layer's tracked files, by path."""
    return {
        "bench.toml": f"""[hooks]
precondition = '"{python}" toyhook.py precondition'
build = '"{python}" toyhook.py build'
bundle = '"{python}" toyhook.py bundle'

[tests]
host_suite = "host_suite"
target_suite = "target_suite"
""",
        "toylib.py": LIB,
        "toyhook.py": HOOK,
        "pyproject.toml": '[project]\nname = "toy"\nversion = "0"\n',
        "host_suite/test_host.py": SUITE.format(stage="host_suite"),
        "target_suite/test_target.py": SUITE.format(stage="target_suite"),
    }


class Bench:
    """The fake clone of `bench_clone`, made a working bench over a toy layer.

    Args:
        clone (types.SimpleNamespace): `bench_clone`.
        coordinator (labgrid_helpers.Coordinator): The real coordinator.
        tmp_path (pathlib.Path): The test's directory.
        monkeypatch (pytest.MonkeyPatch): For the environment every started process inherits.
    """

    def __init__(self, clone, coordinator, tmp_path, monkeypatch):
        self.clone, self.coordinator, self.root = clone, coordinator, clone.root
        self.layer = tmp_path / "layer"
        self.log = tmp_path / "toy-log"
        self.log.mkdir()
        self.tag = f"bench-test-{os.getpid()}-{tmp_path.name}"
        shim = tmp_path / "shim"
        shim.mkdir()
        self.systemctl_log = tmp_path / "systemctl.log"
        script = shim / "systemctl"
        script.write_text(f'#!/bin/sh\necho "$@" >> "{self.systemctl_log}"\nexit 0\n')
        script.chmod(0o755)
        monkeypatch.setenv("PATH", f"{shim}{os.pathsep}{BIN}{os.pathsep}{os.environ['PATH']}")
        monkeypatch.setenv("TOY_LOG", str(self.log))
        monkeypatch.setenv("PYTHONPATH", str(clone.root / "src"))
        monkeypatch.setenv("BENCH_TEST_TAG", self.tag)
        self.layer.mkdir()
        repo_with_one_commit(self.layer)
        for path, text in toy_files(sys.executable).items():
            (self.layer / path).parent.mkdir(parents=True, exist_ok=True)
            (self.layer / path).write_text(text)
        git(self.layer, "add", "-A")
        git(self.layer, "commit", "-q", "-m", "toy layer")
        coordinator.create_place("build")
        subprocess.run(["git", "clone", "-q", self.layer, clone.root / "builder"], check=True)
        self.builder = clone.root / "builder"
        self.images = clone.root / "images"
        self.boards = {}
        self.add_board(clone.board, MACHINE, ci=True)

    def add_board(self, name, machine=MACHINE, ci=False):
        """A board: its place, its folder and checkout; its env.yaml is in."""
        tags = {"machine": machine, **({"ci": "yes"} if ci else {})}
        self.coordinator.create_place(name, **tags)
        folder = self.root / "boards" / name
        checkout = folder / "checkout"
        if checkout.exists():
            subprocess.run(["rm", "-rf", str(checkout)], check=True)
        (folder / "records").mkdir(parents=True, exist_ok=True)
        subprocess.run(["git", "clone", "-q", self.layer, checkout], check=True)
        env = folder / "env.yaml"
        env.write_text(
            f"targets:\n  main:\n    resources:\n      RemotePlace:\n        name: {name}\n"
        )
        self.boards[name] = folder
        return folder

    def commit(self, message="change"):
        """A new commit in the layer repository; returns its sha."""
        path = self.layer / "tracked.txt"
        path.write_text(path.read_text() + message + "\n")
        git(self.layer, "commit", "-q", "-am", message)
        return head_sha(self.layer)

    def cli(self, *args, cwd=None):
        """Run `bench <args>` as a process of its own against this bench's folders."""
        return subprocess.run(
            [sys.executable, "-m", "wisebench.cli", *args],
            cwd=cwd or self.clone.elsewhere,
            capture_output=True,
            text=True,
            timeout=60,
        )

    def spawn(self, *args):
        """Start `bench <args>` in the background, output to `spawned.log`; returns the process."""
        out = (self.log / "spawned.log").open("ab")
        return subprocess.Popen(
            [sys.executable, "-m", "wisebench.cli", *args],
            cwd=self.clone.elsewhere,
            stdout=out,
            stderr=subprocess.STDOUT,
            start_new_session=True,
        )

    def waiting(self, place):
        """The runs waiting for `place`, by name without pid, in the line's order."""
        return [without_pid(name) for name in self.coordinator.waiting(place)]

    def holder(self, place):
        """The name holding `place`, without a trailing pid; None when nobody holds it."""
        return without_pid(self.coordinator.holder(place))

    def reservation(self, prefix):
        """The reservation of the one run whose name without pid is `prefix`, or None."""
        found = [r for r in self.coordinator.reservations() if without_pid(r["name"]) == prefix]
        assert len(found) <= 1, found
        return found[0] if found else None

    def cancel(self, prefix):
        """Cancel the reservation of the run named `prefix`, from outside."""
        self.coordinator.cancel(self.reservation(prefix)["name"])

    def events(self):
        """What the toy layer recorded so far, in order."""
        path = self.log / "events.jsonl"
        if not path.exists():
            return []
        return [json.loads(line) for line in path.read_text().splitlines()]

    def stages(self, sha=None):
        """The recorded stage names, in order, for commit `sha` or all."""
        return [e["stage"] for e in self.events() if sha is None or e["env"]["BENCH_SHA"] == sha]

    def event(self, stage, sha=None):
        """The one event of `stage` (for `sha`)."""
        found = [
            e for e in self.events() if e["stage"] == stage and sha in (None, e["env"]["BENCH_SHA"])
        ]
        assert len(found) == 1, f"{stage}: {len(found)} events in {self.stages()}"
        return found[0]

    def hold(self, stage, sha):
        """Make `stage` of `sha` wait until `release`."""
        (self.log / f"hold-{stage}-{sha[:7]}").touch()

    def release(self, stage, sha):
        """Let `stage` of `sha` go on."""
        (self.log / f"hold-{stage}-{sha[:7]}").unlink()

    def fail(self, stage, sha):
        """Make `stage` of `sha` fail."""
        (self.log / f"fail-{stage}-{sha[:7]}").touch()

    def reached(self, stage, sha):
        """Wait until the toy layer's `stage` for `sha` has been entered."""
        eventually(lambda: stage in self.stages(sha), f"{stage} of {sha[:7]} entered")

    def processes(self):
        """pids of the processes this test started that are alive; the coordinator is not one."""
        found = []
        for entry in Path("/proc").iterdir():
            if not entry.name.isdigit() or int(entry.name) == os.getpid():
                continue
            try:
                environ = (entry / "environ").read_bytes()
                state = (entry / "stat").read_text().rsplit(")", 1)[1].split()[0]
            except OSError:
                continue
            if state != "Z" and f"BENCH_TEST_TAG={self.tag}".encode() in environ.split(b"\0"):
                found.append(int(entry.name))
        return found

    def idle(self):
        """Wait until every process the test started has ended."""
        eventually(lambda: not self.processes(), "every started process has ended", timeout=60)

    def stop_everything(self):
        """Kill what is left."""
        for pid in self.processes():
            with contextlib.suppress(ProcessLookupError, PermissionError):
                os.killpg(os.getpgid(pid), signal.SIGKILL)
        time.sleep(0.1)
        for pid in self.processes():
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)

    def runs(self, board):
        """The run folders of `board`'s records, oldest first."""
        records = self.boards[board] / "records"
        return sorted(p for p in records.iterdir() if (p / "bench.log").exists())

    def log_text(self, board):
        """The newest run's `bench.log` of `board`."""
        return (self.runs(board)[-1] / "bench.log").read_text()

    def systemctl_calls(self):
        """What the bench asked `systemctl` for, one line per call."""
        if not self.systemctl_log.exists():
            return []
        return self.systemctl_log.read_text().splitlines()


def name_of(kind, board, sha):
    """A run's labgrid name without its pid: `hand-<board>-<sha7>` or `ci-<board>-<sha7>`."""
    return f"{kind}-{board}-{sha[:7]}"


def without_pid(name):
    """`name` without its trailing `-<pid>`; None stays None."""
    return re.sub(r"-\d+$", "", name) if name else name


def started_prefix(done):
    """The name `bench test` printed, without its pid, once its line is `started <name> <sha>`.

    Raises:
        AssertionError: The line is not that, or the name does not end in `-<pid>`.
    """
    word, name, _sha = done.stdout.split()
    assert word == "started", done.stdout
    assert re.search(r"-\d+$", name), f"{name} does not end in a pid"
    return without_pid(name)
