"""`clone`: the WiseBenchManager clone the installed package lives in is the bench."""

from pathlib import Path

import wisebench
from wisebench.lab import clone


def test_root_is_the_clone_the_package_is_installed_in_not_the_working_directory(bench_clone):
    assert clone.root().resolve() == bench_clone.root.resolve()


def test_root_of_the_real_package_is_the_repository_root_that_holds_pyproject_toml(monkeypatch):
    # Restores the real package location that the autouse `bench_clone` fixture replaces.
    monkeypatch.setattr(wisebench, "__file__", wisebench.__spec__.origin)

    root = clone.root()

    repository = Path(__file__).resolve().parents[1]
    assert root == repository, f"clone.root() is {root}, but the repository root is {repository}"
    assert (root / "pyproject.toml").is_file(), f"clone.root() {root} holds no pyproject.toml"
