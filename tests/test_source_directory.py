"""`bench test --board <name> -C <dir> <ref>`: the ref resolves in `<dir>`, and its commit is fetched.

The commit is fetched into the project clone.
"""

import contextlib
import subprocess
from collections.abc import Iterator
from pathlib import Path
from types import SimpleNamespace

import pytest
from bench_host import MACHINE, BenchHost, Coordinator, ToyLayer, ToyWorld
from helpers import add_settings, git, has_commit, run_unit_settings, source_repo

from wisebench import cli
from wisebench.lab import bench_test


@pytest.fixture
def bench(
    bench_clone: SimpleNamespace,
    coordinator: Coordinator,
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    toy_world: ToyWorld,
) -> Iterator[BenchHost]:
    """A bench with the builder held by someone else and one board, `prod`; its jobs are killed at teardown.

    Args:
        bench_clone: The fake state folder.
        coordinator: The real coordinator the places are made on.
        tmp_path: The test's own temporary directory.
        monkeypatch: Restores the environment at teardown.
        toy_world: The session's world.

    Yields:
        BenchHost: The bench, with `layer` the project's origin.
    """
    coordinator.create_place("build")
    coordinator.create_place("prod", machine=MACHINE)
    coordinator.hold("build")
    layer = ToyLayer(tmp_path / "layer", toy_world)
    host = BenchHost(bench_clone.root, tmp_path, monkeypatch, toy_world)
    host.add_builder(layer)
    host.add_board("prod", layer)
    host.layer = layer
    add_settings(run_unit_settings())
    with contextlib.ExitStack() as cleanup:
        cleanup.callback(host.kill_jobs)
        yield host


@pytest.fixture
def source(tmp_path: Path, bench: BenchHost) -> tuple[Path, str]:
    """A repo holding an unpushed commit the bench's clone lacks.

    Args:
        tmp_path: The test's own temporary directory.
        bench: Orders this fixture after the bench exists.

    Returns:
        The repo and its tip commit.
    """
    path = tmp_path / "src"
    return path, source_repo(path)


def test_an_unpushed_commit_in_the_directory_is_started_and_present_in_the_clone(
    source: tuple[Path, str], bench: BenchHost, capsys: pytest.CaptureFixture[str]
) -> None:
    """A hand run of `-C <dir>` starts the directory's commit, fetches it into the clone, and leaves origin unfetched.

    Args:
        source: The source repository and its tip commit.
        bench: The bench under test.
        capsys: Captures what the code under test prints.
    """
    path, sha = source
    assert not has_commit(bench.clone, sha)
    pushed_since = bench.layer.commit("pushed after the clone")

    assert cli.main(["test", "--board", "prod", "HEAD", "-C", str(path)]) == 0

    assert capsys.readouterr().out == f"started hand-prod-{sha[:7]} {sha}\n"
    assert has_commit(bench.clone, sha)
    assert not has_commit(bench.clone, pushed_since), "origin is not fetched for -C"


def test_a_ref_that_resolves_only_in_the_checkout_is_refused_for_a_directory(
    source: tuple[Path, str], bench: BenchHost, capsys: pytest.CaptureFixture[str]
) -> None:
    """`-C` names where the ref resolves: a tag the checkout alone holds does not.

    Args:
        source: The source repository and its tip commit.
        bench: The bench under test.
        capsys: Captures what the code under test prints.
    """
    path, _ = source
    git(bench.board("prod") / "checkout", "tag", "only-here")

    assert cli.main(["test", "--board", "prod", "only-here", "-C", str(path)]) == 2

    captured = capsys.readouterr()
    assert captured.err.strip() == "BENCH ERROR: only-here does not resolve to a commit"
    assert captured.out == ""
    assert bench.jobs() == []


def test_a_relative_directory_resolves_against_the_callers_directory(
    tmp_path: Path, source: tuple[Path, str], bench: BenchHost, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A relative `-C` resolves against the working directory the caller is in.

    Args:
        tmp_path: The test's own temporary directory.
        source: The source repository and its tip commit.
        bench: The bench under test.
        monkeypatch: Restores what the test changes at teardown.
    """
    _, sha = source
    work = tmp_path / "work"
    work.mkdir()
    monkeypatch.chdir(work)

    assert cli.main(["test", "--board", "prod", "HEAD", "-C", "../src"]) == 0

    assert has_commit(bench.clone, sha)


def refs_and_fetch_head(checkout: Path) -> tuple[str, bool]:
    """The checkout's refs, and whether `FETCH_HEAD` exists there.

    Args:
        checkout: The checkout.

    Returns:
        The `git for-each-ref` output, and whether `FETCH_HEAD` exists.
    """
    refs = subprocess.run(["git", "for-each-ref"], cwd=checkout, check=True, capture_output=True, text=True).stdout
    return refs, (checkout / ".git" / "FETCH_HEAD").exists()


class TestPreview:
    """`bench_test.preview` of a ref in a directory other than the checkout."""

    def test_the_commit_and_subject_are_the_directorys_and_clean_is_the_checkouts(
        self, source: tuple[Path, str], bench: BenchHost
    ) -> None:
        """With the checkout dirty, the preview names the directory's commit and subject and reports not clean.

        Args:
            source: The source repository and its tip commit.
            bench: The bench under test.
        """
        path, sha = source
        checkout = bench.board("prod") / "checkout"
        (checkout / "tracked.txt").write_text("changed\n")

        preview = bench_test.preview(checkout, "HEAD", str(path))

        assert preview == {"sha": sha, "subject": "unpushed work", "clean": False}

    def test_a_leading_tilde_names_the_home_directory(self, source: tuple[Path, str], bench: BenchHost) -> None:
        """A `~/` directory resolves against HOME.

        Args:
            source: The source repository and its tip commit.
            bench: The bench under test.
        """
        _, sha = source

        preview = bench_test.preview(bench.board("prod") / "checkout", "HEAD", "~/src")

        assert preview["sha"] == sha


class TestFetchFromADirectory:
    """The fetch of a directory's commit into the project clone."""

    def test_the_fetch_leaves_no_ref_and_no_fetch_head(self, source: tuple[Path, str], bench: BenchHost) -> None:
        """The fetch of the directory's commit adds no ref and no `FETCH_HEAD`.

        Args:
            source: The source repository and its tip commit.
            bench: The bench under test.
        """
        path, sha = source
        before = refs_and_fetch_head(bench.clone)

        cli.main(["test", "--board", "prod", "HEAD", "-C", str(path)])

        assert has_commit(bench.clone, sha)
        assert refs_and_fetch_head(bench.clone) == before

    def test_a_fetch_the_directory_cannot_serve_exits_2_and_starts_no_job(
        self, source: tuple[Path, str], bench: BenchHost, capsys: pytest.CaptureFixture[str]
    ) -> None:
        """With the `file` protocol refused, the fetch fails, `main` exits 2 and no job starts.

        Args:
            source: The source repository and its tip commit.
            bench: The bench under test.
            capsys: Captures what the code under test prints.
        """
        path, _ = source
        git(bench.clone, "config", "protocol.file.allow", "never")

        assert cli.main(["test", "--board", "prod", "HEAD", "-C", str(path)]) == 2

        assert capsys.readouterr().err.startswith("BENCH ERROR: git fetch: ")
        assert bench.jobs() == []
