"""Helpers shared by the runner tests: a throwaway git repo, a bench.toml, suites
and the run's bench.log markers."""

import contextlib
import os
import re
import subprocess
import sys
from pathlib import Path

MACHINE = "raspberrypi0-wifi"
FIXTURES = Path(__file__).parent / "fixtures"


def isolate_home(env, home):
    """Make `home` the HOME every process of the test sees, mise's and uv's included.

    Args:
        env (pytest.MonkeyPatch): Restores every variable at teardown.
        home (pathlib.Path): The directory to use as HOME.
    """
    env.setenv("HOME", str(home))
    # A nested `mise exec` under another HOME strips the PATH entries the parent mise listed
    # there, uv among them; without the parent's diff it strips nothing.
    env.delenv("__MISE_DIFF", raising=False)
    # uv finds the Pythons it installed under HOME; under another HOME it takes the first one on
    # PATH, which may be unable to load the wheels a layer locks. Every environment a test syncs
    # is built on the interpreter running the tests instead.
    version = f"python{sys.version_info.major}.{sys.version_info.minor}"
    env.setenv("UV_PYTHON", str(Path(sys.base_prefix) / "bin" / version))


def clone_root(tmp_path):
    """The fake state folder the `bench_clone` fixture makes under `tmp_path`."""
    return tmp_path / "bench"


def git(repo, *args):
    subprocess.run(["git", *args], cwd=repo, check=True, capture_output=True)


def repo_with_one_commit(path):
    git(path, "init", "-q")
    git(path, "config", "user.email", "bench@example.invalid")
    git(path, "config", "user.name", "bench")
    (path / "tracked.txt").write_text("one\n")
    git(path, "add", "tracked.txt")
    git(path, "commit", "-q", "-m", "first")


def source_repo(path, subject="unpushed work"):
    """A repo at `path` with a first commit and a tip commit `subject` that no other repo holds.

    Returns:
        str: The tip commit's sha.
    """
    path.mkdir(parents=True)
    repo_with_one_commit(path)
    (path / "unpushed.txt").write_text(f"{subject}\n")
    git(path, "add", "unpushed.txt")
    git(path, "commit", "-q", "-m", subject)
    return head_sha(path)


def head_sha(repo):
    """The commit `repo`'s HEAD names."""
    return subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=repo, check=True, capture_output=True, text=True
    ).stdout.strip()


def worktrees(clone):
    """The resolved paths of every tree `clone` has, itself included."""
    listed = subprocess.run(
        ["git", "-C", str(clone), "worktree", "list", "--porcelain"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    return {
        Path(line.removeprefix("worktree ")).resolve()
        for line in listed.splitlines()
        if line.startswith("worktree ")
    }


def has_commit(repo, sha):
    """Whether `repo` holds the commit `sha`."""
    return (
        subprocess.run(
            ["git", "cat-file", "-e", f"{sha}^{{commit}}"], cwd=repo, capture_output=True
        ).returncode
        == 0
    )


def write_bench_toml(
    repo,
    *,
    precondition="true",
    build="true",
    bundle="true",
    host_suite="host_suite",
    target_suite="target_suite",
):
    """Write `repo`'s bench.toml."""
    (repo / "bench.toml").write_text(f"""
[hooks]
precondition = "{precondition}"
build = "{build}"
bundle = "{bundle}"

[tests]
host_suite = "{host_suite}"
target_suite = "{target_suite}"
""")


def leave_bundle(tree, machine=MACHINE):
    """Leave in `tree` the bundle a build for `machine` publishes."""
    published = tree / "build" / "tmp" / "deploy" / "images" / machine
    published.mkdir(parents=True, exist_ok=True)
    (published / f"update-bundle-{machine}.raucb").touch()


def settings_file():
    """The bench's own settings file under the test's HOME."""
    return Path.home() / ".config" / "wisebench" / "bench.toml"


def add_settings(table):
    """Add `table` to the settings file, unless a table of that header is there already."""
    path = settings_file()
    path.parent.mkdir(parents=True, exist_ok=True)
    text = path.read_text() if path.exists() else ""
    if table.strip().splitlines()[0] not in text:
        path.write_text(text + table)


def run_unit_settings(unit="bench-run"):
    """The settings `[run]` table naming `unit`."""
    return f'\n[run]\nunit = "{unit}"\n'


def write_lg_env(repo):
    """Write a minimal, valid labgrid env file; no target named `main`."""
    path = repo / "env.yaml"
    path.write_text("targets: {}\n")
    return str(path)


def write_suite(repo, name, *, passing=True):
    """Write a suite at `repo/name` holding one test, passing or failing; rewriting replaces it."""
    suite = repo / name
    suite.mkdir(parents=True, exist_ok=True)
    pyproject = repo / "pyproject.toml"
    if not pyproject.exists():
        pyproject.write_text('[project]\nname = "layer"\nversion = "0"\n')
    body = "assert True" if passing else "assert False"
    (suite / "test_one.py").write_text(f"def test_one():\n    {body}\n")


def marker_lines(tmp_path):
    """Return the run's `bench:` lines from bench.log, timestamp stripped."""
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    return [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]


TIMES_OUT = object()


class FakePopen:
    """A `subprocess.Popen` stand-in for `candidate._git`: scripted output, a pid no process has.

    `communicate(timeout=...)` returns the scripted `(stdout, stderr)`, or, for `TIMES_OUT`,
    raises `TimeoutExpired` once and then returns empty output, as a reaped child does.
    """

    _pids = iter(range(4_300_000, 5_000_000))

    def __init__(self, command, outcome, timeouts=None):
        """Script `outcome`, a `(stdout, stderr, returncode)` tuple or `TIMES_OUT`."""
        self.args = self.command = command
        self.outcome, self.timeouts = outcome, timeouts
        self.pid = next(self._pids)
        self.returncode = None
        self.expired = False

    def communicate(self, input=None, timeout=None):
        """The scripted output; the timeout asked for is recorded."""
        if self.timeouts is not None:
            self.timeouts.append(timeout)
        if self.outcome is TIMES_OUT:
            if not self.expired:
                self.expired = True
                raise subprocess.TimeoutExpired(self.command, timeout)
            self.returncode = -9
            return "", ""
        stdout, stderr, self.returncode = self.outcome
        return stdout, stderr

    def wait(self, timeout=None):
        """The return code."""
        return self.returncode

    def poll(self):
        """The return code, None until the output was read."""
        return self.returncode

    def kill(self):
        """Nothing to kill."""

    def __enter__(self):
        """Context-manager use, as `subprocess.run` makes of Popen."""
        return self

    def __exit__(self, *exc):
        """Nothing to release."""


def stub_popen(monkeypatch, answer, calls=None, kwargs_seen=None, timeouts=None):
    """Replace `subprocess.Popen` with `FakePopen`s scripted by `answer`.

    `os.killpg` is replaced by a recorder too, so no test can signal a real process group.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores both at teardown.
        answer (callable): Called with the command; returns `(stdout, stderr, returncode)` or
            `TIMES_OUT`, or fails the test for a command it does not expect.
        calls (list | None): Each command is appended.
        kwargs_seen (list | None): Each Popen call's keyword arguments are appended.
        timeouts (list | None): The `timeout` of each `communicate` call is appended.

    Returns:
        list: The `(pgid, signal)` of each `os.killpg` call.
    """
    killed = []

    def popen(command, **kwargs):
        if calls is not None:
            calls.append(command)
        if kwargs_seen is not None:
            kwargs_seen.append(kwargs)
        return FakePopen(command, answer(command), timeouts)

    monkeypatch.setattr(subprocess, "Popen", popen)
    monkeypatch.setattr(os, "killpg", lambda pgid, sig: killed.append((pgid, sig)))
    return killed


def stop_argv(unit):
    """The argv that stops `unit`'s timer."""
    return ["systemctl", "--user", "stop", f"{unit}.timer"]


def start_argv(unit):
    """The argv that starts `unit`'s timer."""
    return ["systemctl", "--user", "start", f"{unit}.timer"]


def hold(phase):
    """A `holding` that holds nothing: the place is the test's, as a job's would be."""
    return contextlib.nullcontext()


def a_job(
    checkout, ref="HEAD", set_name=None, *, sha=None, runs_environment_method=False, **options
):
    """A `Candidate` as a job builds it, its builder the same repository as `checkout`.

    Both trees exist, so the job makes none; its clone is a path nothing lives at. A bundle for
    its machine is left in the tree, as a build leaves it.

    Args:
        checkout (pathlib.Path): The board's checkout, and the builder's tree.
        ref (str): The ref the record shows.
        set_name (str | None): The replay set.
        sha (str | None): The commit; None takes `checkout`'s HEAD.
        runs_environment_method (bool): Whether the job's own `_environment` method runs. By
            default it is replaced by a stand-in returning the test's own interpreter, as the
            lock-less repositories the unit tests make cannot be synced. When it runs, whether
            anything is really synced or probed depends on what answers the subprocess calls.
        **options: `skip_build`, `kind` or `pr`, as the job passes them.

    Returns:
        wisebench.lab.candidate.Candidate: The run; its records go in `checkout/records`.
    """
    from wisebench.lab import candidate

    leave_bundle(checkout)
    sha = sha or head_sha(checkout)
    job = candidate.Candidate(
        checkout,
        ref,
        set_name,
        result_dir=checkout / "records",
        builder=checkout,
        clone=checkout / "no-clone",
        image_dir=checkout / "images" / sha / MACHINE,
        machine=MACHINE,
        priority=-1,
        name=f"hand-zero-{sha[:7]}",
        sha=sha,
        **options,
    )
    if not runs_environment_method:
        job._environment = lambda *args, **kwargs: sys.executable
    return job
