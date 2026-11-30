"""The WiseBenchManager clone that is the bench, and the folder it keeps for each board."""

from pathlib import Path

import wisebench


def root():
    """Find the bench from the installed package's own location, never from the working directory.

    Returns:
        pathlib.Path: The WiseBenchManager clone the package is installed in.
    """
    return Path(wisebench.__file__).resolve().parents[2]


def builder_dir():
    """The builder's clone of the layer: `<clone>/builder`.

    Returns:
        pathlib.Path: The folder.
    """
    return root() / "builder"


def images_dir():
    """Where finished images are kept, by commit and machine: `<clone>/images`.

    Returns:
        pathlib.Path: The folder.
    """
    return root() / "images"


def board_dir(board):
    """The folder of one board: `<clone>/boards/<board>`.

    Args:
        board (str): The board's name.

    Returns:
        pathlib.Path: The folder.

    Raises:
        ValueError: `board` is not the name of a folder under `<clone>/boards`.
    """
    folder = root() / "boards" / board
    if Path(board).name != board or not folder.is_dir():
        raise ValueError(f"no board {board!r}: there is no folder {folder}")
    return folder


def locate(board):
    """Name a board's layer checkout and its records directory.

    Args:
        board (str): The board's name.

    Returns:
        tuple[pathlib.Path, pathlib.Path]: The layer checkout (`boards/<board>/checkout`) and the
        records directory (`boards/<board>/records`).

    Raises:
        ValueError: `board` is not a board.
    """
    folder = board_dir(board)
    return folder / "checkout", folder / "records"


def env_path(board):
    """A board's access file, its labgrid env file; it may not exist.

    Args:
        board (str): The board's name.

    Returns:
        pathlib.Path: `boards/<board>/env.yaml`.

    Raises:
        ValueError: `board` is not a board.
    """
    return board_dir(board) / "env.yaml"


def accessible_boards():
    """The boards whose access file is in, in name order.

    Returns:
        list[str]: Their names.
    """
    return sorted(
        folder.name for folder in (root() / "boards").glob("*") if (folder / "env.yaml").is_file()
    )
