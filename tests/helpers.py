"""Helpers shared by the tests of every tier.

A throwaway git repo, a bench.toml, suites, the host's settings and a job's `Candidate`.
"""

import contextlib
import functools
import inspect
import json
import subprocess
import sys
from pathlib import Path

from tenacity import (
    Retrying,
    retry_if_exception_type,
    retry_if_result,
    stop_after_delay,
    wait_fixed,
)

from wisebench.lab import check, state

MACHINE = "raspberrypi0-wifi"
OTHER_MACHINE = "raspberrypi3"
A_SHA = "5585caf" + "0" * 33
FIXTURES = Path(__file__).parent / "fixtures"
GITHUB_REPO = "acme/layer"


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
    # Every environment a test syncs is built on the interpreter running the tests.
    version = f"python{sys.version_info.major}.{sys.version_info.minor}"
    env.setenv("UV_PYTHON", str(Path(sys.base_prefix) / "bin" / version))


def clone_root(tmp_path):
    """The mock state folder the `bench_clone` fixture makes under `tmp_path`."""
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


def clone_into_state(root, origin):
    """Clone `origin` into state folder `root` as the bench keeps its clone: no checkout.

    Args:
        root (pathlib.Path): The state folder.
        origin (pathlib.Path): The repository cloned, e.g. one `repo_with_one_commit` made.

    Returns:
        pathlib.Path: The clone, `state.clone(root)`.
    """
    clone = state.clone(root)
    clone.parent.mkdir(parents=True, exist_ok=True)
    git(clone.parent, "clone", "-q", "--no-checkout", str(origin), str(clone))
    return clone


def source_repo(path, subject="unpushed work"):
    """A repo at `path` with a first commit and a tip commit `subject` that no other repo holds.

    Returns:
        str: The tip commit's sha.
    """
    path.mkdir(parents=True)
    repo_with_one_commit(path)
    return commit_work(path, subject)


def commit_work(repo, subject="work in progress"):
    """Commit `subject` to `work.txt` in `repo` alone, as its owner does; the commit's sha."""
    git(repo, "config", "user.email", "bench@example.invalid")
    git(repo, "config", "user.name", "bench")
    (repo / "work.txt").write_text(f"{subject}\n")
    git(repo, "add", "work.txt")
    git(repo, "commit", "-q", "-m", subject)
    return head_sha(repo)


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
    """Leave in `tree` the bundle a build for `machine` publishes; its path."""
    published = tree / "build" / "tmp" / "deploy" / "images" / machine
    published.mkdir(parents=True, exist_ok=True)
    bundle = published / f"update-bundle-{machine}.raucb"
    bundle.touch()
    return bundle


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


def remove_settings(table):
    """Take `table`, as `add_settings` wrote it, out of the settings file; the file's text then."""
    left = settings_file().read_text().replace(table, "")
    settings_file().write_text(left)
    return left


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


def stop_argv(unit):
    """The argv that stops `unit`'s timer."""
    return ["systemctl", "--user", "stop", f"{unit}.timer"]


def start_argv(unit):
    """The argv that starts `unit`'s timer."""
    return ["systemctl", "--user", "start", f"{unit}.timer"]


def touching(path):
    """A command that creates `path`."""
    return ["touch", str(path)]


def already_held(phase):
    """A `holding` that waits for nothing: the place is the test's already."""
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
            default it is replaced by a mock returning the test's own interpreter, as the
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


def serve_as_github(origin):
    """Make `origin` the project's repository on GitHub, `GITHUB_REPO`, as the settings name it.

    The bench clones `git@github.com:<repo>.git`; git's own `url.insteadOf`, set in the test's
    HOME, sends that URL to `origin`.
    """
    gitconfig = Path.home() / ".gitconfig"
    gitconfig.write_text(f'[url "{origin}"]\n\tinsteadOf = git@github.com:{GITHUB_REPO}.git\n')
    add_settings(f'[github]\nrepo = "{GITHUB_REPO}"\n')


def github_app(directory):
    """Name a GitHub App in the settings: `GITHUB_REPO`, app 7, check `bench`.

    Its key is a file in `directory` holding no key; `GitHub` mocks every call that would read it.
    """
    key = directory / "app.pem"
    key.write_text("not-a-real-key")
    add_settings(
        f'[github]\nrepo = "{GITHUB_REPO}"\napp_id = 7\nprivate_key = "{key}"\ncheck = "bench"\n'
    )


REAL_CHECK = type("RealCheck", (), dict(vars(check.Check)))


class GitHub:
    """The merge queue and the check runs on its commits, as the tick's `Check` sees them.

    In this process; `serve_jobs` mocks `complete` in the jobs the bench starts too.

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

        for mock in (__init__, merge_queue, posted, start, complete):
            monkeypatch.setattr(check.Check, mock.__name__, _bound_to_the_real(mock), raising=False)

    def serve_jobs(self, directory, pause=0, fails=None):
        """Mock GitHub inside the jobs the bench starts from here on, as `job_process` describes.

        Args:
            directory (pathlib.Path): Where the rules file and the record of completions go.
            pause (float): Seconds each `complete` waits before it answers.
            fails (str | None): What a `complete` raises after its pause; None answers.
        """
        self.rules = directory / "github.json"
        self.rules.write_text(json.dumps({"pause": pause, "fails": fails}))
        self.monkeypatch.setenv("WISEBENCH_MOCK_GITHUB", str(self.rules))

    def completed_in_jobs(self):
        """`(check name, check_id, conclusion, title, summary)` of every `complete` a job made."""
        log = Path(f"{self.rules}.completed")
        if not log.exists():
            return []
        return [tuple(json.loads(line)) for line in log.read_text().splitlines()]


def _bound_to_the_real(mock):
    """`mock`, refusing any call the real `Check` method of its name would refuse."""
    real = inspect.signature(getattr(REAL_CHECK, mock.__name__))

    @functools.wraps(mock)
    def bound(*args, **kwargs):
        real.bind(*args, **kwargs)
        return mock(*args, **kwargs)

    return bound
