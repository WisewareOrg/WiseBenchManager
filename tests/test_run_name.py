"""A run's labgrid name: built from its kind, board and commit, and read back."""

import pytest

from wisebench import bench_run


@pytest.mark.parametrize("kind", ["test", "run"])
@pytest.mark.parametrize("board", ["prod", "zero-1", "pi-3-a"])
def test_a_name_parses_back_to_the_kind_and_the_short_commit_it_was_built_from(kind, board):
    sha = "5585caf" + "0" * 33

    name = bench_run.run_name(kind, board, sha, 4242)

    assert bench_run.parse_run_name(name) == (kind, "5585caf")
    assert name.endswith("-5585caf-4242")


@pytest.mark.parametrize("name", ["interactive", "hand-prod", "agent-3333333", ""])
def test_a_name_that_is_not_a_runs_parses_to_none(name):
    assert bench_run.parse_run_name(name) is None
