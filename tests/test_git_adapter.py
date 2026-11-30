"""`git_adapter.preview`: what a hand job of a ref would run, read without touching a tree."""

import subprocess

import pytest
from helpers import git, head_sha, repo_with_one_commit


@pytest.fixture
def builder(bench_clone):
    """The builder's clone, `builder/` in the fake bench, with one commit."""
    path = bench_clone.root / "builder"
    path.mkdir()
    repo_with_one_commit(path)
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


def test_preview_resolves_an_annotated_tag_to_the_commit(builder):
    git(builder, "tag", "-a", "-m", "release", "v1")

    assert preview("v1")["sha"] == head_sha(builder)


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


def test_clean_is_the_builders_not_the_source_directorys(builder, tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    repo_with_one_commit(source)
    (source / "tracked.txt").write_text("changed in the source\n")

    found = preview("HEAD", str(source))

    assert found["sha"] == head_sha(source)
    assert found["clean"] is True


def test_preview_resolves_in_the_directory_it_is_given(builder, tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    repo_with_one_commit(source)
    (source / "more.txt").write_text("more\n")
    git(source, "add", "more.txt")
    git(source, "commit", "-q", "-m", "only in the source")

    found = preview("HEAD", str(source))

    assert (found["sha"], found["subject"]) == (head_sha(source), "only in the source")


def test_preview_of_an_unresolvable_ref_raises_called_process_error(builder):
    with pytest.raises(subprocess.CalledProcessError):
        preview("no-such-ref")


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


def test_the_hand_queue_is_gone(bench_clone):
    with pytest.raises(ImportError):
        import wisebench.queue  # noqa: F401


def test_places_py_is_now_labgrid_adapter_py(bench_clone):
    with pytest.raises(ImportError):
        import wisebench.places  # noqa: F401
