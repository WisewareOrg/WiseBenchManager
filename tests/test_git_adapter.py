"""`git_adapter`: what a hand run of a ref would run, and the bounds on git's network calls."""

import contextlib
import os
import signal
import subprocess

import pytest
from helpers import TIMES_OUT, git, head_sha, repo_with_one_commit, stub_popen
from tenacity import Retrying, stop_after_delay, wait_fixed

from wisebench import errors


@pytest.fixture
def origin(tmp_path):
    """The layer's remote, with one commit."""
    path = tmp_path / "origin"
    path.mkdir()
    repo_with_one_commit(path)
    return path


@pytest.fixture
def builder(bench_clone, origin):
    """The builder's clone of `origin`, `builder/` in the fake bench."""
    path = bench_clone.root / "builder"
    subprocess.run(["git", "clone", "-q", str(origin), str(path)], check=True)
    git(path, "config", "user.email", "bench@example.invalid")
    git(path, "config", "user.name", "bench")
    return path


def preview(ref, source=None):
    """`git_adapter.preview`, imported when called so each test fails on its own."""
    from wisebench import git_adapter

    return git_adapter.preview(ref, source)


def test_preview_returns_the_commit_its_subject_and_whether_the_builder_is_clean(builder):
    assert preview("HEAD") == {"sha": head_sha(builder), "subject": "first", "clean": True}


def test_preview_reports_the_subject_of_the_commit_the_ref_names_not_of_head(builder):
    first = head_sha(builder)
    (builder / "tracked.txt").write_text("two\n")
    git(builder, "commit", "-q", "-am", "second")

    found = preview(first)

    assert (found["sha"], found["subject"]) == (first, "first")


def test_preview_resolves_an_annotated_tag_to_the_commit(builder, origin):
    git(origin, "tag", "-a", "-m", "release", "v1")

    assert preview("v1")["sha"] == head_sha(origin)


def test_a_branch_pushed_after_the_builder_was_cloned_previews_the_sha_the_run_would_test(
    builder, origin
):
    git(origin, "checkout", "-q", "-b", "topic")
    (origin / "topic.txt").write_text("topic\n")
    git(origin, "add", "topic.txt")
    git(origin, "commit", "-q", "-m", "topic")

    assert preview("topic")["sha"] == head_sha(origin)


def test_a_commit_the_builder_lacks_previews_with_no_subject_and_is_no_error(builder, origin):
    git(origin, "checkout", "-q", "-b", "topic")
    (origin / "topic.txt").write_text("topic\n")
    git(origin, "add", "topic.txt")
    git(origin, "commit", "-q", "-m", "topic")

    found = preview("topic")

    assert found["subject"] is None
    assert found["clean"] is True


def test_preview_is_not_clean_when_a_tracked_file_of_the_builder_is_modified(builder):
    (builder / "tracked.txt").write_text("changed\n")

    assert preview("HEAD")["clean"] is False


def test_preview_is_not_clean_when_a_change_in_the_builder_is_staged(builder):
    (builder / "tracked.txt").write_text("changed\n")
    git(builder, "add", "tracked.txt")

    assert preview("HEAD")["clean"] is False


def test_preview_ignores_an_untracked_file_in_the_builder(builder):
    (builder / "untracked.txt").write_text("x\n")

    assert preview("HEAD")["clean"] is True


def test_clean_is_the_builders_not_the_boards_checkout(builder, bench_clone):
    (bench_clone.checkout / "tracked.txt").write_text("changed in a board's clone\n")

    assert preview("HEAD")["clean"] is True


def test_preview_resolves_in_the_directory_it_is_given(builder, tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    repo_with_one_commit(source)
    (source / "more.txt").write_text("more\n")
    git(source, "add", "more.txt")
    git(source, "commit", "-q", "-m", "only in the source")

    found = preview("HEAD", str(source))

    assert (found["sha"], found["subject"]) == (head_sha(source), "only in the source")


def test_preview_of_a_remote_name_that_does_not_resolve_raises_bench_failure(builder):
    with pytest.raises(errors.BenchFailure):
        preview("no-such-ref")


def test_preview_of_a_ref_that_does_not_resolve_in_the_directory_raises_called_process_error(
    builder, tmp_path
):
    source = tmp_path / "source"
    source.mkdir()
    repo_with_one_commit(source)

    with pytest.raises(subprocess.CalledProcessError):
        preview("no-such-ref", str(source))


def test_preview_does_not_touch_the_builder(builder):
    before = subprocess.run(
        ["git", "for-each-ref"], cwd=builder, capture_output=True, text=True, check=True
    ).stdout

    preview("HEAD")

    after = subprocess.run(
        ["git", "for-each-ref"], cwd=builder, capture_output=True, text=True, check=True
    ).stdout
    assert after == before
    assert not (builder / ".git" / "FETCH_HEAD").exists()


def fetch(tree, sha="cafef00d"):
    """`git_adapter.fetch`, imported when called so each test fails on its own."""
    from wisebench import git_adapter

    return git_adapter.fetch(tree, sha)


def test_a_failed_fetch_raises_bench_failure_with_the_first_stderr_line(monkeypatch, tmp_path):
    monkeypatch.setenv("LC_ALL", "C")
    repo_with_one_commit(tmp_path)
    git(tmp_path, "remote", "add", "origin", str(tmp_path / "no-such-remote.git"))

    with pytest.raises(errors.BenchFailure) as failure:
        fetch(tmp_path, head_sha(tmp_path))

    message = str(failure.value)
    assert message.startswith("git fetch: ")
    assert "does not appear to be a git repository" in message
    assert "\n" not in message


def test_a_timed_out_fetch_raises_bench_failure(monkeypatch, tmp_path):
    stub_popen(monkeypatch, lambda command: TIMES_OUT)

    with pytest.raises(errors.BenchFailure) as failure:
        fetch(tmp_path)

    assert str(failure.value).startswith("git fetch: ")


def test_a_failed_fetch_with_no_stderr_names_its_exit_status(monkeypatch, tmp_path):
    stub_popen(monkeypatch, lambda command: ("", "\n", 7))

    with pytest.raises(errors.BenchFailure) as failure:
        fetch(tmp_path)

    assert str(failure.value) == "git fetch: exit status 7"


def alive(pid):
    """Whether `pid` is a running process; a zombie awaiting its reaper is not."""
    try:
        with open(f"/proc/{pid}/stat") as stat:
            return stat.read().rsplit(")", 1)[1].split()[0] != "Z"
    except (FileNotFoundError, ProcessLookupError):
        return False


def test_a_timed_out_fetch_kills_git_and_every_process_it_started(monkeypatch, tmp_path):
    from wisebench import git_adapter

    bin_dir, pid_file = tmp_path / "bin", tmp_path / "grandchild.pid"
    bin_dir.mkdir()
    fake_git = bin_dir / "git"
    fake_git.write_text(f"#!/bin/sh\nsleep 120 >/dev/null 2>&1 &\necho $! > {pid_file}\nwait\n")
    fake_git.chmod(0o755)
    monkeypatch.setenv("PATH", f"{bin_dir}:{os.environ['PATH']}")
    monkeypatch.setattr(git_adapter, "_NETWORK_TIMEOUT", 2)
    try:
        with pytest.raises(errors.BenchFailure, match="timed out"):
            fetch(tmp_path)
        grandchild = int(pid_file.read_text())
        for attempt in Retrying(stop=stop_after_delay(10), wait=wait_fixed(0.02), reraise=True):
            with attempt:
                assert not alive(grandchild)
    finally:
        if pid_file.exists():
            with contextlib.suppress(ProcessLookupError):
                os.kill(int(pid_file.read_text()), signal.SIGKILL)


def test_the_fetch_is_bounded_detached_never_prompting_and_captures_stderr(monkeypatch, tmp_path):
    calls, kwargs_seen, timeouts = [], [], []
    stub_popen(monkeypatch, lambda command: ("", "", 0), calls, kwargs_seen, timeouts)

    fetch(tmp_path)

    (command,) = calls
    assert command[:2] == ["git", "fetch"]
    assert "cafef00d" in command
    assert timeouts == [30]
    for kwargs in kwargs_seen:
        assert kwargs["start_new_session"] is True
        assert kwargs["env"]["GIT_TERMINAL_PROMPT"] == "0"
        assert kwargs["stdout"] == kwargs["stderr"] == subprocess.PIPE


def test_every_git_call_is_detached_and_never_prompts(builder, monkeypatch):
    real_popen, seen = subprocess.Popen, []

    def spy(command, **kwargs):
        seen.append(kwargs)
        return real_popen(command, **kwargs)

    monkeypatch.setattr(subprocess, "Popen", spy)

    preview("HEAD")

    assert len(seen) >= 3
    for kwargs in seen:
        assert kwargs["start_new_session"] is True
        assert kwargs["env"]["GIT_TERMINAL_PROMPT"] == "0"
        assert kwargs["stdout"] == kwargs["stderr"] == subprocess.PIPE


@pytest.fixture
def remote_builder(bench_clone, tmp_path):
    """The builder, a clone of an origin with `main`, `fix/main` and an annotated tag `v1`.

    Returns:
        types.SimpleNamespace: `main` and `fix` (the branch tips) and `v1` (the commit `v1` tags).
    """
    from types import SimpleNamespace

    origin = tmp_path / "origin"
    origin.mkdir()
    repo_with_one_commit(origin)
    git(origin, "branch", "-M", "main")
    tagged = head_sha(origin)
    git(origin, "tag", "-a", "-m", "release", "v1")
    git(origin, "checkout", "-q", "-b", "fix/main")
    (origin / "fix.txt").write_text("fix\n")
    git(origin, "add", "fix.txt")
    git(origin, "commit", "-q", "-m", "fix")
    fix = head_sha(origin)
    git(origin, "checkout", "-q", "main")
    (origin / "main.txt").write_text("main\n")
    git(origin, "add", "main.txt")
    git(origin, "commit", "-q", "-m", "main again")
    subprocess.run(
        ["git", "clone", "-q", str(origin), str(bench_clone.root / "builder")], check=True
    )
    return SimpleNamespace(main=head_sha(origin), fix=fix, v1=tagged)


def resolve(ref):
    """`git_adapter.resolve`, imported when called so each test fails on its own."""
    from wisebench import git_adapter

    return git_adapter.resolve(ref)


def test_a_branch_name_resolves_to_that_branch_not_to_one_that_ends_in_it(remote_builder):
    assert resolve("main") == remote_builder.main
    assert resolve("main") != remote_builder.fix


def test_an_annotated_tag_resolves_to_the_commit_it_tags_not_to_the_tag_object(remote_builder):
    assert resolve("v1") == remote_builder.v1
