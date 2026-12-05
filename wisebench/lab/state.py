"""The bench's state folder: where its clone, builder, boards and images live under the folder.

`config.state_folder()` finds the folder.
"""

from pathlib import Path


def builder(root: Path) -> Path:
    """The builder's worktree of the clone.

    Args:
        root: The bench's state folder.

    Returns:
        `<root>/builder`.
    """
    return root / "builder"


def clone(root: Path) -> Path:
    """The project's one clone, of which the builder and each board's checkout are worktrees.

    Args:
        root: The bench's state folder.

    Returns:
        `<root>/clone`.
    """
    return root / "clone"


def image(root: Path, sha: str, machine: str) -> Path:
    """Where the finished image of a commit for a machine is kept.

    Args:
        root: The bench's state folder.
        sha: The commit's full sha.
        machine: The board type's `machine=` tag.

    Returns:
        `<root>/images/<sha>/<machine>`.
    """
    return root / "images" / sha / machine


def board(root: Path, name: str) -> Path:
    """A board's folder: its `env.yaml`, its `checkout/` and its `records/`.

    Args:
        root: The bench's state folder.
        name: The board's name, which is also its labgrid place's name.

    Returns:
        `<root>/boards/<name>`.
    """
    return root / "boards" / name


def checkout(root: Path, name: str) -> Path:
    """A board's working tree, a worktree of the project clone, used by whoever holds the board.

    Args:
        root: The bench's state folder.
        name: The board's name, which is also its labgrid place's name.

    Returns:
        `<root>/boards/<name>/checkout`.
    """
    return board(root, name) / "checkout"


def hold_record(root: Path, place: str) -> Path:
    """The record of who holds a place through the bench: the holder's process id.

    Args:
        root: The bench's state folder.
        place: The place's name.

    Returns:
        `<root>/holds/<place>`.
    """
    return root / "holds" / place


def boards(root: Path) -> list[str]:
    """The boards the owner has opened: those whose folder holds an `env.yaml`.

    Args:
        root: The bench's state folder.

    Returns:
        Their names, sorted.
    """
    found = (root / "boards").glob("*/env.yaml")
    return sorted(each.parent.name for each in found)
