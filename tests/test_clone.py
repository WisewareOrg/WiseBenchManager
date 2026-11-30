"""`clone`: the WiseBenchManager clone the installed package lives in holds a folder per board."""

import pytest
from helpers import BOARD

from wisebench import clone


def test_root_is_the_clone_the_package_is_installed_in_not_the_working_directory(bench_clone):
    assert clone.root().resolve() == bench_clone.root.resolve()


def test_locate_names_a_boards_checkout_and_records_inside_its_folder(bench_clone):
    folder = clone.root() / "boards" / BOARD
    assert clone.locate(BOARD) == (folder / "checkout", folder / "records")


def test_env_path_is_the_boards_access_file(bench_clone):
    assert clone.env_path(BOARD) == clone.root() / "boards" / BOARD / "env.yaml"


@pytest.mark.parametrize("name", ["nope", "../bench", "zero-1/records"])
def test_a_name_that_is_not_a_board_folder_is_refused(name):
    with pytest.raises(ValueError, match="no board"):
        clone.locate(name)


def test_accessible_boards_lists_only_boards_whose_env_yaml_is_in_by_name(bench_clone):
    for name, access in (("prod", False), ("a-board", True)):
        folder = bench_clone.root / "boards" / name
        folder.mkdir()
        if access:
            (folder / "env.yaml").write_text("targets: {}\n")
    assert clone.accessible_boards() == ["a-board", BOARD]


def test_the_builders_clone_is_builder_in_the_bench(bench_clone):
    assert clone.builder_dir() == clone.root() / "builder"


def test_finished_images_are_kept_in_images_in_the_bench(bench_clone):
    assert clone.images_dir() == clone.root() / "images"
