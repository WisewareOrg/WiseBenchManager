"""`bench test --board <name> -C <dir> <ref>`: the ref resolves in `<dir>`; its commit is fetched
into `builder/` and the board's checkout."""

import contextlib
import subprocess

import pytest
from bench_host import MACHINE, BenchHost, ToyLayer
from helpers import add_settings, git, has_commit, run_unit_settings, source_repo

from wisebench import cli
from wisebench.lab import bench_test


@pytest.fixture
def bench(bench_clone, coordinator, tmp_path, monkeypatch):
    """A bench with the builder held by someone else and one board, `prod`.

    Returns:
        BenchHost: The bench; its jobs are killed at teardown.
    """
    coordinator.create_place("build")
    coordinator.create_place("prod", machine=MACHINE)
    coordinator.hold("build")
    layer = ToyLayer(tmp_path / "layer")
    host = BenchHost(bench_clone.root, tmp_path, monkeypatch)
    host.add_builder(layer)
    host.add_board("prod", layer)
    add_settings(run_unit_settings())
    with contextlib.ExitStack() as cleanup:
        cleanup.callback(host.kill_jobs)
        yield host


@pytest.fixture
def source(tmp_path, bench):
    """A repo holding an unpushed commit the bench's trees lack.

    Returns:
        tuple[pathlib.Path, str]: The repo and its tip commit.
    """
    path = tmp_path / "src"
    return path, source_repo(path)


def trees(bench):
    """The builder's clone and the board's checkout."""
    return bench.root / "builder", bench.board("prod") / "checkout"


def test_an_unpushed_commit_in_the_directory_is_started_and_present_in_both_trees(
    source, bench, capsys
):
    path, sha = source
    assert not any(has_commit(tree, sha) for tree in trees(bench))

    assert cli.main(["test", "--board", "prod", "HEAD", "-C", str(path)]) == 0

    assert capsys.readouterr().out == f"started hand-prod-{sha[:7]} {sha}\n"
    assert all(has_commit(tree, sha) for tree in trees(bench))


def test_a_ref_that_resolves_only_in_the_checkout_is_refused_for_a_directory(source, bench, capsys):
    """`-C` names where the ref resolves: a tag the checkout alone holds does not."""
    path, _ = source
    git(bench.board("prod") / "checkout", "tag", "only-here")

    assert cli.main(["test", "--board", "prod", "only-here", "-C", str(path)]) == 2

    captured = capsys.readouterr()
    assert captured.err.strip() == "BENCH ERROR: only-here does not resolve to a commit"
    assert captured.out == ""
    assert bench.jobs() == []


def test_a_relative_directory_resolves_against_the_callers_directory(
    tmp_path, source, bench, monkeypatch
):
    _, sha = source
    work = tmp_path / "work"
    work.mkdir()
    monkeypatch.chdir(work)

    assert cli.main(["test", "--board", "prod", "HEAD", "-C", "../src"]) == 0

    assert all(has_commit(tree, sha) for tree in trees(bench))


def refs_and_fetch_head(checkout):
    """The checkout's refs, and whether `FETCH_HEAD` exists there."""
    refs = subprocess.run(
        ["git", "for-each-ref"], cwd=checkout, check=True, capture_output=True, text=True
    ).stdout
    return refs, (checkout / ".git" / "FETCH_HEAD").exists()


class TestPreview:
    def test_the_commit_and_subject_are_the_directorys_and_clean_is_the_checkouts(
        self, source, bench
    ):
        path, sha = source
        checkout = bench.board("prod") / "checkout"
        (checkout / "tracked.txt").write_text("changed\n")

        preview = bench_test.preview(checkout, "HEAD", str(path))

        assert preview == {"sha": sha, "subject": "unpushed work", "clean": False}

    def test_a_leading_tilde_names_the_home_directory(self, source, bench):
        _, sha = source

        preview = bench_test.preview(bench.board("prod") / "checkout", "HEAD", "~/src")

        assert preview["sha"] == sha


class TestFetchFromADirectory:
    def test_the_fetch_leaves_no_ref_and_no_fetch_head(self, source, bench):
        path, sha = source
        before = [refs_and_fetch_head(tree) for tree in trees(bench)]

        cli.main(["test", "--board", "prod", "HEAD", "-C", str(path)])

        assert all(has_commit(tree, sha) for tree in trees(bench))
        assert [refs_and_fetch_head(tree) for tree in trees(bench)] == before

    def test_a_fetch_the_directory_cannot_serve_exits_2_and_starts_no_job(
        self, source, bench, capsys
    ):
        path, _ = source
        git(bench.root / "builder", "config", "protocol.file.allow", "never")

        assert cli.main(["test", "--board", "prod", "HEAD", "-C", str(path)]) == 2

        assert capsys.readouterr().err.startswith("BENCH ERROR: git fetch: ")
        assert bench.jobs() == []
