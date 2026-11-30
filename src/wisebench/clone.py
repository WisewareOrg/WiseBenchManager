"""The WiseBenchManager clone that is the bench: its state folder, found from the package itself."""

from pathlib import Path

import wisebench


def root():
    """Find the bench from the installed package's own location, never from the working directory.

    Returns:
        pathlib.Path: The WiseBenchManager clone the package is installed in.
    """
    return Path(wisebench.__file__).resolve().parents[2]


def builder(root):
    """The builder's clone of the layer.

    Args:
        root (pathlib.Path): The clone `root()` finds.

    Returns:
        pathlib.Path: `<root>/builder`.
    """
    return root / "builder"


def image(root, sha, machine):
    """Where the finished image of a commit for a machine is kept.

    Args:
        root (pathlib.Path): The clone `root()` finds.
        sha (str): The commit's full sha.
        machine (str): The board type's `machine=` tag.

    Returns:
        pathlib.Path: `<root>/images/<sha>/<machine>`.
    """
    return root / "images" / sha / machine


def board(root, name):
    """A board's folder: its `env.yaml`, its `checkout/` and its `records/`.

    Args:
        root (pathlib.Path): The clone `root()` finds.
        name (str): The board's name, which is also its labgrid place's name.

    Returns:
        pathlib.Path: `<root>/boards/<name>`.
    """
    return root / "boards" / name


def boards(root):
    """The boards the owner has opened: those whose folder holds an `env.yaml`.

    Args:
        root (pathlib.Path): The clone `root()` finds.

    Returns:
        list[str]: Their names, sorted.
    """
    found = (root / "boards").glob("*/env.yaml")
    return sorted(each.parent.name for each in found)
