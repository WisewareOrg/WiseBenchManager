"""`bench test --board <name> <ref>`: what it refuses, resolves, and that it touches no tree."""

import subprocess

import pytest
from helpers import BOARD, git, head_sha
from labgrid_helpers import eventually
from toy import name_of, started_prefix


def git_out(tree, *args):
    """What `git <args>` prints in `tree`."""
    return subprocess.run(
        ["git", *args], cwd=tree, capture_output=True, text=True, check=True
    ).stdout


def snapshot(*trees):
    """HEAD, every ref and the presence of FETCH_HEAD of each tree."""
    return {
        tree: (
            git_out(tree, "rev-parse", "HEAD"),
            git_out(tree, "for-each-ref"),
            (tree / ".git" / "FETCH_HEAD").exists(),
        )
        for tree in trees
    }


def refused(bench, *args):
    """`bench test <args>` exits 2, starts nothing and reserves nothing."""
    done = bench.cli("test", *args)
    assert done.returncode == 2, (done.stdout, done.stderr)
    assert bench.processes() == []
    assert bench.coordinator.reservations() == []
    return done


def test_it_refuses_with_exit_2_while_the_boards_env_yaml_is_absent(bench):
    sha = bench.commit()
    (bench.boards[BOARD] / "env.yaml").unlink()

    refused(bench, "--board", BOARD, sha)


def test_it_refuses_with_exit_2_while_the_board_is_disabled(bench):
    sha = bench.commit()
    (bench.boards[BOARD] / "records" / "DISABLED").write_text("stamp\nreason\n")

    refused(bench, "--board", BOARD, sha)


def test_it_refuses_with_exit_2_a_ref_that_resolves_nowhere(bench):
    refused(bench, "--board", BOARD, "no-such-branch")


def test_it_refuses_with_exit_2_a_ref_that_does_not_resolve_in_the_directory_it_is_given(
    bench, tmp_path
):
    source = tmp_path / "source"
    subprocess.run(["git", "clone", "-q", bench.layer, source], check=True)

    refused(bench, "--board", BOARD, "-C", str(source), "no-such-branch")


def test_a_branch_name_resolves_on_the_remote_and_names_the_run_for_its_commit(bench):
    branch = subprocess.run(
        ["git", "symbolic-ref", "--short", "HEAD"], cwd=bench.layer, capture_output=True, text=True
    ).stdout.strip()
    sha = bench.commit()
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli("test", "--board", BOARD, branch)

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)


def test_a_ref_in_a_directory_resolves_there(bench, tmp_path):
    source = tmp_path / "source"
    subprocess.run(["git", "clone", "-q", bench.layer, source], check=True)
    git(source, "checkout", "-q", "-b", "topic")
    (source / "topic.txt").write_text("topic\n")
    git(source, "add", "-A")
    git(source, "-c", "user.name=x", "-c", "user.email=x@x", "commit", "-q", "-m", "topic")
    sha = head_sha(source)
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli("test", "--board", BOARD, "-C", str(source), "topic")

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)


@pytest.mark.parametrize("by", ["full commit", "branch"])
def test_resolving_touches_neither_the_builder_nor_the_boards_clone(bench, by):
    branch = subprocess.run(
        ["git", "symbolic-ref", "--short", "HEAD"], cwd=bench.layer, capture_output=True, text=True
    ).stdout.strip()
    sha = bench.commit()
    bench.coordinator.acquire("build", "interactive")
    trees = (bench.builder, bench.boards[BOARD] / "checkout")
    before = snapshot(*trees)

    done = bench.cli("test", "--board", BOARD, sha if by == "full commit" else branch)
    assert done.returncode == 0, done.stderr
    eventually(
        lambda: bench.waiting("build") == [name_of("hand", BOARD, sha)],
        "the run waits for build, so no tree has been used yet",
    )

    assert snapshot(*trees) == before


def source_with_topic(bench, tmp_path):
    """A clone of the layer with a commit on `topic` the layer lacks; returns its path and sha."""
    source = tmp_path / "source"
    subprocess.run(["git", "clone", "-q", bench.layer, source], check=True)
    git(source, "checkout", "-q", "-b", "topic")
    (source / "topic.txt").write_text("topic\n")
    git(source, "add", "-A")
    git(source, "-c", "user.name=x", "-c", "user.email=x@x", "commit", "-q", "-m", "topic")
    return source, head_sha(source)


def test_a_relative_directory_is_taken_against_the_working_directory(bench, tmp_path):
    source, sha = source_with_topic(bench, tmp_path)
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli(
        "test", "--board", BOARD, "-C", "../source", "topic", cwd=bench.clone.elsewhere
    )

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)


def test_a_tilde_directory_is_expanded(bench, tmp_path):
    source, sha = source_with_topic(bench, tmp_path)
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli("test", "--board", BOARD, "-C", "~/source", "topic")

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)


def test_a_directory_that_is_not_a_repository_is_refused_and_starts_no_run(bench, tmp_path):
    (tmp_path / "plain").mkdir()

    refused(bench, "--board", BOARD, "-C", str(tmp_path / "plain"), "HEAD")


def test_a_short_sha_without_a_directory_is_refused_naming_the_directory_option(bench):
    sha = bench.commit()

    done = refused(bench, "--board", BOARD, sha[:7])

    assert "-C" in done.stderr, done.stderr


@pytest.mark.parametrize("ref", ["HEAD~1", "main^", "origin/main", "@{u}"])
def test_revision_syntax_without_a_directory_is_refused_naming_the_directory_option(bench, ref):
    bench.commit()

    done = refused(bench, "--board", BOARD, ref)

    assert "-C" in done.stderr, done.stderr


def test_head_without_a_directory_resolves_on_the_remote(bench):
    sha = bench.commit()
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli("test", "--board", BOARD, "HEAD")

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)


def test_a_short_sha_with_a_directory_resolves_there(bench, tmp_path):
    source, sha = source_with_topic(bench, tmp_path)
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli("test", "--board", BOARD, "-C", str(source), sha[:7])

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)


def test_revision_syntax_with_a_directory_resolves_there(bench, tmp_path):
    source, sha = source_with_topic(bench, tmp_path)
    bench.coordinator.acquire("build", "interactive")

    done = bench.cli("test", "--board", BOARD, "-C", str(source), "topic~0")

    assert done.returncode == 0, done.stderr
    assert started_prefix(done) == name_of("hand", BOARD, sha)
