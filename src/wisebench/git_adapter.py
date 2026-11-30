"""The bench's git: reading what a ref names without touching a tree."""

import contextlib
import os
import re
import signal
import subprocess
from pathlib import Path
from subprocess import PIPE

from wisebench import clone
from wisebench.errors import BenchFailure

_NETWORK_TIMEOUT = 30
FULL_SHA = re.compile(r"[0-9a-f]{40}")
_REVISION = re.compile(r"[~^@:]|\.\.|^[0-9a-f]{4,39}$|^origin/")


def _git(args, cwd, network=False, log=None):
    """Run one git command, silent and detached from the terminal.

    Args:
        args (list[str]): The command line after `git`.
        cwd (pathlib.Path): Where to run it.
        network (bool): Whether the command reaches another repository. A network call is bounded
            by `_NETWORK_TIMEOUT`; a timeout kills git and every process it started. Its failure
            or timeout is raised as `BenchFailure("git <command>: <first stderr line>")`.
        log (BinaryIO | None): Where standard output and error go; None captures standard output.

    Returns:
        str: The command's standard output; empty when `log` is given.

    Raises:
        BenchFailure: A network call failed or timed out.
        subprocess.CalledProcessError: Any other call failed.
    """
    sink = {"stdout": log, "stderr": subprocess.STDOUT} if log else {"stdout": PIPE, "stderr": PIPE}
    with subprocess.Popen(
        ["git", *args],
        cwd=cwd,
        text=not log,
        start_new_session=True,
        env={**os.environ, "GIT_TERMINAL_PROMPT": "0"},
        **sink,
    ) as process:
        try:
            out, err = process.communicate(timeout=_NETWORK_TIMEOUT if network else None)
        except subprocess.TimeoutExpired as exc:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(process.pid, signal.SIGKILL)
            process.communicate()
            raise BenchFailure(f"git {args[0]}: timed out after {_NETWORK_TIMEOUT}s") from exc
    if process.returncode:
        if network:
            lines = (err or "").strip().splitlines()
            raise BenchFailure(
                f"git {args[0]}: {lines[0] if lines else f'exit status {process.returncode}'}"
            )
        raise subprocess.CalledProcessError(process.returncode, ["git", *args], out, err)
    return out or ""


def _directory(source):
    """The directory `source` names: `~` expanded, made absolute against the working directory."""
    return Path(os.path.abspath(os.path.expanduser(source)))


def resolve(ref, source=None):
    """The commit `ref` names, found without touching the builder's clone or a board's.

    Args:
        ref (str): The git ref, as typed.
        source (str | None): A directory to resolve `ref` in, as typed. None: a full commit is
            taken as given, and any other name is looked up on the builder's remote by its exact
            name: a tag (peeled to its commit), else a branch, else a full ref name or `HEAD`.

    Returns:
        str: The commit sha.

    Raises:
        subprocess.CalledProcessError: `ref` does not resolve to a commit in `source`.
        BenchFailure: The remote could not be read, or has no such name.
    """
    if source:
        return _git(["rev-parse", "--verify", f"{ref}^{{commit}}"], _directory(source)).strip()
    if FULL_SHA.fullmatch(ref):
        return ref
    names = [f"refs/tags/{ref}^{{}}", f"refs/tags/{ref}", f"refs/heads/{ref}", ref]
    lines = _git(["ls-remote", "origin", *names], clone.builder_dir(), network=True).splitlines()
    found = dict(line.split("\t")[::-1] for line in lines)
    for name in names:
        if name in found:
            return found[name]
    message = f"{ref} does not resolve to a commit"
    if _REVISION.search(ref):
        message += (
            ": without -C, give a full commit or a branch or tag name of origin;"
            " -C <dir> takes any revision"
        )
    raise BenchFailure(message)


def fetch(tree, sha, source=None, log=None):
    """Bring commit `sha` into `tree` from `source` or the tree's remote; no ref is written.

    Args:
        tree (pathlib.Path): The clone to fetch into.
        sha (str): The commit.
        source (str | None): A directory to fetch from, as typed; None fetches from `origin`.
        log (BinaryIO | None): Where git's output goes.

    Raises:
        BenchFailure: The fetch failed or timed out.
    """
    where = str(_directory(source)) if source else "origin"
    _git(["fetch", "--no-write-fetch-head", "--no-auto-maintenance", where, sha], tree, True, log)


def preview(ref, source=None):
    """Describe what a hand run of `ref` would run, fetching nothing and touching no tree.

    Args:
        ref (str): The git ref, as typed.
        source (str | None): A directory to resolve `ref` in, as typed (`~` is expanded and a
            relative path is taken against the working directory); None resolves as `resolve`
            does, on the builder's remote.

    Returns:
        dict: `{sha, subject, clean}`: the commit `ref` resolves to, its subject line (None when
        the repository the subject is read in lacks the commit), and whether the builder's clone
        has no uncommitted change to a tracked file (untracked files are ignored).

    Raises:
        subprocess.CalledProcessError: `ref` does not resolve to a commit in `source`.
        BenchFailure: The remote could not be read, or has no such name.
    """
    builder = clone.builder_dir()
    sha = resolve(ref, source)
    try:
        subject = _git(["log", "-1", "--format=%s", sha], _directory(source) if source else builder)
    except subprocess.CalledProcessError:
        subject = None
    status = _git(["--no-optional-locks", "status", "--porcelain", "--untracked-files=no"], builder)
    return {"sha": sha, "subject": subject and subject.strip(), "clean": not status.strip()}
