"""`bench test <ref> -C <dir>`: the ref resolves in `<dir>`; its commit is fetched here."""

import subprocess

import pytest
from helpers import git, has_commit, source_repo, stub_merge_queue

from wisebench import cli, queue
from wisebench.bench_test import BenchFailure


@pytest.fixture
def source(tmp_path, monkeypatch, bench_clone):
    """A repo holding an unpushed commit the bench's checkout lacks; the merge queue is stubbed.

    Returns:
        tuple[pathlib.Path, str]: The repo and its tip commit.
    """
    stub_merge_queue(monkeypatch, bench_clone.checkout)
    path = tmp_path / "src"
    return path, source_repo(path)


def entries(bench_clone):
    """The hand entries queued in the clone."""
    return queue.Queue(bench_clone.checkout, bench_clone.records).entries()


def test_an_unpushed_commit_in_the_directory_is_queued_and_present_in_the_checkout(
    source, bench_clone, capsys
):
    path, sha = source
    assert not has_commit(bench_clone.checkout, sha)

    assert cli.main(["test", "--board", "zero-1", "HEAD", "-C", str(path)]) == 0

    assert capsys.readouterr().out == f"queued 1 {sha} place 1\n"
    assert [(e["ref"], e["sha"]) for e in entries(bench_clone)] == [("HEAD", sha)]
    assert has_commit(bench_clone.checkout, sha)


def test_a_ref_that_resolves_only_in_the_checkout_is_refused_for_a_directory(
    source, bench_clone, capsys
):
    """`-C` names where the ref resolves: a tag the checkout alone holds does not."""
    path, _ = source
    git(bench_clone.checkout, "tag", "only-here")

    assert cli.main(["test", "--board", "zero-1", "only-here", "-C", str(path)]) == 2

    captured = capsys.readouterr()
    assert captured.err.strip() == "BENCH ERROR: only-here does not resolve to a commit"
    assert captured.out == ""
    assert entries(bench_clone) == []


def test_a_relative_directory_resolves_against_the_callers_directory(
    tmp_path, source, bench_clone, monkeypatch
):
    _, sha = source
    work = tmp_path / "work"
    work.mkdir()
    monkeypatch.chdir(work)

    assert cli.main(["test", "--board", "zero-1", "HEAD", "-C", "../src"]) == 0

    assert [e["sha"] for e in entries(bench_clone)] == [sha]
    assert has_commit(bench_clone.checkout, sha)


def refs_and_fetch_head(checkout):
    """The checkout's refs, and whether `FETCH_HEAD` exists there."""
    refs = subprocess.run(
        ["git", "for-each-ref"], cwd=checkout, check=True, capture_output=True, text=True
    ).stdout
    return refs, (checkout / ".git" / "FETCH_HEAD").exists()


class TestPreview:
    def test_the_commit_and_subject_are_the_directorys_and_clean_is_the_checkouts(
        self, source, bench_clone
    ):
        path, sha = source
        (bench_clone.checkout / "tracked.txt").write_text("changed\n")

        preview = queue.Queue(bench_clone.checkout, bench_clone.records).preview("HEAD", str(path))

        assert preview == {"sha": sha, "subject": "unpushed work", "clean": False}

    def test_a_leading_tilde_names_the_home_directory(self, source, bench_clone):
        _, sha = source

        preview = queue.Queue(bench_clone.checkout, bench_clone.records).preview("HEAD", "~/src")

        assert preview["sha"] == sha


class TestAddFromADirectory:
    def test_the_fetch_leaves_no_ref_and_no_fetch_head(self, source, bench_clone):
        path, sha = source
        before = refs_and_fetch_head(bench_clone.checkout)

        queue.Queue(bench_clone.checkout, bench_clone.records).add(
            "HEAD", None, False, [], str(path)
        )

        assert has_commit(bench_clone.checkout, sha)
        assert refs_and_fetch_head(bench_clone.checkout) == before

    def test_a_fetch_the_directory_cannot_serve_raises_bench_failure_and_queues_nothing(
        self, source, bench_clone, monkeypatch
    ):
        path, _ = source
        missing = "0" * 40
        monkeypatch.setattr(queue.Queue, "_resolve", lambda self, ref, source=None: missing)
        waiting = queue.Queue(bench_clone.checkout, bench_clone.records)

        with pytest.raises(BenchFailure):
            waiting.add("HEAD", None, False, [], str(path))

        assert entries(bench_clone) == []
