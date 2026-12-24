"""Helpers shared by the tests of every tier.

Throwaway git repositories and the bench's clone of one, a bench.toml, suites, the host's
settings, a job's `Candidate`, `until` for every synchronous wait, and the `GitHub` mock of the
tick's checks.
"""

import contextlib
import functools
import inspect
import json
import subprocess
import sys
from collections.abc import Callable
from pathlib import Path
from types import FunctionType
from typing import Any, Protocol

import pytest
from tenacity import (
    RetryCallState,
    Retrying,
    retry_if_result,
    stop_after_delay,
    wait_fixed,
)

from wisebench.lab import candidate, check, state

MACHINE = "raspberrypi0-wifi"
OTHER_MACHINE = "raspberrypi3"
A_SHA = "5585caf" + "0" * 33
FIXTURES = Path(__file__).parent / "fixtures"
GITHUB_REPO = "acme/layer"


def isolate_home(env: pytest.MonkeyPatch, home: Path) -> None:
    """Make `home` the HOME every process of the test sees, mise's and uv's included.

    Args:
        env: Restores every variable at teardown.
        home: The directory to use as HOME.
    """
    env.setenv("HOME", str(home))
    # A nested `mise exec` under another HOME strips the PATH entries the parent mise listed
    # there, uv among them; without the parent's diff it strips nothing.
    env.delenv("__MISE_DIFF", raising=False)
    # Every environment a test syncs is built on the interpreter running the tests.
    version = f"python{sys.version_info.major}.{sys.version_info.minor}"
    env.setenv("UV_PYTHON", str(Path(sys.base_prefix) / "bin" / version))


def clone_root(tmp_path: Path) -> Path:
    """The mock state folder the `bench_clone` fixture makes under `tmp_path`.

    Args:
        tmp_path: The directory the fixture works under.

    Returns:
        The state folder.
    """
    return tmp_path / "bench"


def git(repo: Path, *args: str) -> None:
    """Run `git` with `args` in `repo`, failing on a non-zero exit.

    Args:
        repo: The working directory.
        *args: The arguments to `git`.
    """
    subprocess.run(["git", *args], cwd=repo, check=True, capture_output=True)


def repo_with_one_commit(path: Path) -> None:
    """Make `path` a git repository holding one commit of `tracked.txt`.

    Args:
        path: An existing, empty directory.
    """
    git(path, "init", "-q")
    git(path, "config", "user.email", "bench@example.invalid")
    git(path, "config", "user.name", "bench")
    (path / "tracked.txt").write_text("one\n")
    git(path, "add", "tracked.txt")
    git(path, "commit", "-q", "-m", "first")


def clone_into_state(root: Path, origin: Path) -> Path:
    """Clone `origin` into state folder `root` as the bench keeps its clone: no checkout.

    Args:
        root: The state folder.
        origin: The repository cloned, e.g. one `repo_with_one_commit` made.

    Returns:
        The clone, `state.clone(root)`.
    """
    clone = state.clone(root)
    clone.parent.mkdir(parents=True, exist_ok=True)
    git(clone.parent, "clone", "-q", "--no-checkout", str(origin), str(clone))
    return clone


def source_repo(path: Path, subject: str = "unpushed work") -> str:
    """A repo at `path` with a first commit and a tip commit `subject` that no other repo holds.

    Args:
        path: The directory to create.
        subject: The tip commit's subject.

    Returns:
        The tip commit's sha.
    """
    path.mkdir(parents=True)
    repo_with_one_commit(path)
    return commit_work(path, subject)


def commit_work(repo: Path, subject: str = "work in progress") -> str:
    """Commit `subject` to `work.txt` in `repo` alone, as its owner does; the commit's sha.

    Args:
        repo: The repository.
        subject: The commit's subject and the text of `work.txt`.

    Returns:
        The commit's sha.
    """
    git(repo, "config", "user.email", "bench@example.invalid")
    git(repo, "config", "user.name", "bench")
    (repo / "work.txt").write_text(f"{subject}\n")
    git(repo, "add", "work.txt")
    git(repo, "commit", "-q", "-m", subject)
    return head_sha(repo)


def head_sha(repo: Path) -> str:
    """The commit `repo`'s HEAD names.

    Args:
        repo: The repository.

    Returns:
        The sha.
    """
    return subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=repo, check=True, capture_output=True, text=True
    ).stdout.strip()


def worktrees(clone: Path) -> set[Path]:
    """The resolved paths of every tree `clone` has, itself included.

    Args:
        clone: The repository.

    Returns:
        The resolved tree paths.
    """
    listed = subprocess.run(
        ["git", "-C", str(clone), "worktree", "list", "--porcelain"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    return {
        Path(line.removeprefix("worktree ")).resolve() for line in listed.splitlines() if line.startswith("worktree ")
    }


def has_commit(repo: Path, sha: str) -> bool:
    """Whether `repo` holds the commit `sha`.

    Args:
        repo: The repository.
        sha: The commit to look for.

    Returns:
        Whether the commit is there.
    """
    return subprocess.run(["git", "cat-file", "-e", f"{sha}^{{commit}}"], cwd=repo, capture_output=True).returncode == 0


def write_bench_toml(
    repo: Path,
    *,
    precondition: str = "true",
    build: str = "true",
    bundle: str = "true",
    host_suite: str = "host_suite",
    target_suite: str = "target_suite",
) -> None:
    """Write `repo`'s bench.toml.

    Args:
        repo: The repository.
        precondition: The precondition hook.
        build: The build hook.
        bundle: The bundle hook.
        host_suite: The host suite's path.
        target_suite: The target suite's path.
    """
    (repo / "bench.toml").write_text(f"""
[hooks]
precondition = "{precondition}"
build = "{build}"
bundle = "{bundle}"

[tests]
host_suite = "{host_suite}"
target_suite = "{target_suite}"
""")


def leave_bundle(tree: Path, machine: str = MACHINE) -> Path:
    """Leave in `tree` the bundle a build for `machine` publishes; its path.

    Args:
        tree: The build tree.
        machine: The machine built for.

    Returns:
        The bundle's path.
    """
    published = tree / "build" / "tmp" / "deploy" / "images" / machine
    published.mkdir(parents=True, exist_ok=True)
    bundle = published / f"update-bundle-{machine}.raucb"
    bundle.touch()
    return bundle


def settings_file() -> Path:
    """The bench's own settings file under the test's HOME.

    Returns:
        The file's path.
    """
    return Path.home() / ".config" / "wisebench" / "bench.toml"


def add_settings(table: str) -> None:
    """Add `table` to the settings file, unless a table of that header is there already.

    Args:
        table: The TOML text to add.
    """
    path = settings_file()
    path.parent.mkdir(parents=True, exist_ok=True)
    text = path.read_text() if path.exists() else ""
    if table.strip().splitlines()[0] not in text:
        path.write_text(text + table)


def remove_settings(table: str) -> str:
    """Take `table`, as `add_settings` wrote it, out of the settings file; the file's text then.

    Args:
        table: The text `add_settings` wrote.

    Returns:
        The settings file's text after the removal.
    """
    left = settings_file().read_text().replace(table, "")
    settings_file().write_text(left)
    return left


def writes(text: str) -> Callable[[Path], int]:
    """An arrangement for a table row: write `text` as the file it is given.

    Args:
        text: The text to write.

    Returns:
        The arrangement, taking the file.
    """
    return lambda file: file.write_text(text)


def run_unit_settings(unit: str = "bench-run") -> str:
    """The settings `[run]` table naming `unit`.

    Args:
        unit: The unit's name.

    Returns:
        The table's text.
    """
    return f'\n[run]\nunit = "{unit}"\n'


def write_lg_env(repo: Path) -> str:
    """Write a minimal, valid labgrid env file; no target named `main`.

    Args:
        repo: The directory to write `env.yaml` in.

    Returns:
        The file's path.
    """
    path = repo / "env.yaml"
    path.write_text("targets: {}\n")
    return str(path)


def write_suite(repo: Path, name: str, *, passing: bool = True) -> None:
    """Write a suite at `repo/name` holding one test, passing or failing; rewriting replaces it.

    Args:
        repo: The repository.
        name: The suite directory's name.
        passing: Whether the test passes.
    """
    suite = repo / name
    suite.mkdir(parents=True, exist_ok=True)
    pyproject = repo / "pyproject.toml"
    if not pyproject.exists():
        pyproject.write_text('[project]\nname = "layer"\nversion = "0"\n')
    body = "assert True" if passing else "assert False"
    (suite / "test_one.py").write_text(f"def test_one():\n    {body}\n")


def stop_argv(unit: str) -> list[str]:
    """The argv that stops `unit`'s timer.

    Args:
        unit: The unit's name.

    Returns:
        The argv.
    """
    return ["systemctl", "--user", "stop", f"{unit}.timer"]


def start_argv(unit: str) -> list[str]:
    """The argv that starts `unit`'s timer.

    Args:
        unit: The unit's name.

    Returns:
        The argv.
    """
    return ["systemctl", "--user", "start", f"{unit}.timer"]


def touching(path: Path) -> list[str]:
    """A command that creates `path`.

    Args:
        path: The file to create.

    Returns:
        The argv.
    """
    return ["touch", str(path)]


def already_held(phase: str) -> contextlib.AbstractContextManager[None]:
    """A `holding` that waits for nothing: the place is the test's already.

    Args:
        phase: The phase held for; unused.

    Returns:
        A context manager that does nothing.
    """
    return contextlib.nullcontext()


def a_job(
    checkout: Path,
    ref: str = "HEAD",
    set_name: str | None = None,
    *,
    sha: str | None = None,
    syncs: bool = False,
    skip_build: bool = False,
    kind: str = "test",
    pr: int | None = None,
) -> candidate.Candidate:
    """A `Candidate` as a job builds it, its builder the same repository as `checkout`.

    Both trees exist, so the job makes none; its clone is a path nothing lives at. A bundle for
    its machine is left in the tree, as a build leaves it.

    Args:
        checkout: The board's checkout, and the builder's tree.
        ref: The ref the record shows.
        set_name: The replay set.
        sha: The commit; None takes `checkout`'s HEAD.
        syncs: Whether the job syncs and probes each tree's own environment. By default
            a mock returns the test's own interpreter instead, as the lock-less repositories the
            unit tests make cannot be synced. When it syncs, whether anything is really synced or
            probed depends on what answers the subprocess calls.
        skip_build: Whether the job skips the build.
        kind: The job's kind.
        pr: The pull request the job is for; None for none.

    Returns:
        The run; its records go in `checkout/records`.
    """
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
        skip_build=skip_build,
        kind=kind,
        pr=pr,
    )
    if not syncs:
        job._environment = lambda *args, **kwargs: sys.executable
    return job


def _last_result(attempts: RetryCallState) -> object:
    """The result of the last attempt `attempts` holds.

    Args:
        attempts: The retry state when the wait ran out.

    Returns:
        The last attempt's result.
    """
    assert attempts.outcome is not None, "an attempt was made before the wait ran out"
    return attempts.outcome.result()


def until[T](read: Callable[[], T], holds: Callable[[T], object], seconds: float) -> T:
    """Call `read` every 0.1 s until its result `holds`, for at most `seconds`; the last result.

    Args:
        read: Called for each result.
        holds: Whether a result is the one waited for.
        seconds: The longest wait.

    Returns:
        The last result `read` gave.
    """
    waiting = Retrying(
        stop=stop_after_delay(seconds),
        wait=wait_fixed(0.1),
        retry=retry_if_result(lambda result: not holds(result)),
        retry_error_callback=_last_result,
    )
    return waiting(read)


def serve_as_github(origin: Path) -> None:
    """Make `origin` the project's repository on GitHub, `GITHUB_REPO`, as the settings name it.

    The bench clones `git@github.com:<repo>.git`; git's own `url.insteadOf`, set in the test's
    HOME, sends that URL to `origin`.

    Args:
        origin: The repository served.
    """
    gitconfig = Path.home() / ".gitconfig"
    gitconfig.write_text(f'[url "{origin}"]\n\tinsteadOf = git@github.com:{GITHUB_REPO}.git\n')
    add_settings(f'[github]\nrepo = "{GITHUB_REPO}"\n')


def github_app(directory: Path) -> None:
    """Name a GitHub App in the settings: `GITHUB_REPO`, app 7, check `bench`.

    Its key is a file in `directory` holding no key; `GitHub` mocks every call that would read it.

    Args:
        directory: Where the key file goes.
    """
    key = directory / "app.pem"
    key.write_text("not-a-real-key")
    add_settings(f'[github]\nrepo = "{GITHUB_REPO}"\napp_id = 7\nprivate_key = "{key}"\ncheck = "bench"\n')


REAL_CHECK = type("RealCheck", (), dict(vars(check.Check)))


class GitHub:
    """The merge queue and the check runs on its commits, as the tick's `Check` sees them.

    In this process; `serve_jobs` mocks `complete` in the jobs the bench starts too.

    `entries` is the merge queue, `{pr, title, sha}` each. `runs` holds `(sha, check name)` of every
    check run on a commit. `started` holds `(sha, check name)` of every check run `start` made; its
    id is its place in `runs`, counted from 1. `completed` holds `(check name, check_id, conclusion,
    title, summary)` of every `complete`. `rules` is the rules file `serve_jobs` writes, None until then.
    """

    def __init__(self, monkeypatch: pytest.MonkeyPatch) -> None:
        """Install the mock `Check` methods through `monkeypatch`.

        Args:
            monkeypatch: Restores every patched method at teardown.
        """
        self.entries, self.runs, self.started, self.completed = [], [], [], []
        self.monkeypatch, self.rules = monkeypatch, None
        github = self

        def init(self: _NamedCheck, repo: str, app_id: int, private_key: str, check: str, machine: str) -> None:
            """Mock `Check.__init__`: only the check's name is kept.

            Args:
                self: The `Check` being built.
                repo: The repository; unused.
                app_id: The app's id; unused.
                private_key: The key's path; unused.
                check: The check's name.
                machine: The machine's name.
            """
            self.name = f"{check} ({machine})"

        def merge_queue(self: _NamedCheck) -> list[dict]:
            """Mock `Check.merge_queue`: a copy of the entries.

            Args:
                self: The `Check`.

            Returns:
                The merge queue.
            """
            return [dict(entry) for entry in github.entries]

        def posted(self: _NamedCheck, sha: str) -> bool:
            """Mock `Check.posted`: whether a run of this check is on `sha`.

            Args:
                self: The `Check`.
                sha: The commit.

            Returns:
                Whether a run is recorded.
            """
            return (sha, self.name) in github.runs

        def start(self: _NamedCheck, sha: str) -> int:
            """Mock `Check.start`: record a run on `sha`.

            Args:
                self: The `Check`.
                sha: The commit.

            Returns:
                The run's id.
            """
            github.runs.append((sha, self.name))
            github.started.append((sha, self.name))
            return len(github.runs)

        def complete(self: _NamedCheck, check_id: int, conclusion: str, title: str, summary: str) -> None:
            """Mock `Check.complete`: record the completion.

            Args:
                self: The `Check`.
                check_id: The run's id.
                conclusion: The conclusion.
                title: The output title.
                summary: The output summary.
            """
            github.completed.append((self.name, check_id, conclusion, title, summary))

        mocks = {"__init__": init, "merge_queue": merge_queue, "posted": posted, "start": start, "complete": complete}
        for name, mock in mocks.items():
            monkeypatch.setattr(check.Check, name, _bound_to_the_real(name, mock), raising=False)

    def serve_jobs(self, directory: Path, pause: float = 0, fails: str | None = None) -> None:
        """Mock GitHub inside the jobs the bench starts from here on, as `job_process` describes.

        Args:
            directory: Where the rules file and the record of completions go.
            pause: Seconds each `complete` waits before it answers.
            fails: What a `complete` raises after its pause; None answers.
        """
        self.rules = directory / "github.json"
        self.rules.write_text(json.dumps({"pause": pause, "fails": fails}))
        self.monkeypatch.setenv("WISEBENCH_MOCK_GITHUB", str(self.rules))

    def completed_in_jobs(self) -> list[tuple]:
        """`(check name, check_id, conclusion, title, summary)` of every `complete` a job made.

        Returns:
            The completions.
        """
        log = Path(f"{self.rules}.completed")
        if not log.exists():
            return []
        return [tuple(json.loads(line)) for line in log.read_text().splitlines()]


class _NamedCheck(Protocol):
    """A `Check` as the mock methods see it: the name they keep or read.

    Attributes:
        name: The check's name, `<check> (<machine>)`.
    """

    name: str


def _bound_to_the_real(name: str, mock: FunctionType) -> Callable[..., Any]:
    """`mock`, refusing any call the real `Check` method of its name would refuse.

    Args:
        name: The name of the real `Check` method.
        mock: The mock method.

    Returns:
        `mock`, checked against the real signature.
    """
    real = inspect.signature(getattr(REAL_CHECK, name))

    @functools.wraps(mock)
    def bound(*args: object, **kwargs: object) -> object:
        """Check the call against the real signature, then make it.

        Args:
            *args: The call's positional arguments.
            **kwargs: The call's keyword arguments.

        Returns:
            What `mock` returns.
        """
        real.bind(*args, **kwargs)
        return mock(*args, **kwargs)

    return bound
