"""The bench's state folder: where its clone, builder, boards and images live under the folder.

`config.state_folder()` finds the folder.
"""


def builder(root):
    """The builder's worktree of the clone.

    Args:
        root (pathlib.Path): The bench's state folder.

    Returns:
        pathlib.Path: `<root>/builder`.
    """
    return root / "builder"


def clone(root):
    """The project's one clone, of which the builder and each board's checkout are worktrees.

    Args:
        root (pathlib.Path): The bench's state folder.

    Returns:
        pathlib.Path: `<root>/clone`.
    """
    return root / "clone"


def image(root, sha, machine):
    """Where the finished image of a commit for a machine is kept.

    Args:
        root (pathlib.Path): The bench's state folder.
        sha (str): The commit's full sha.
        machine (str): The board type's `machine=` tag.

    Returns:
        pathlib.Path: `<root>/images/<sha>/<machine>`.
    """
    return root / "images" / sha / machine


def board(root, name):
    """A board's folder: its `env.yaml`, its `checkout/` and its `records/`.

    Args:
        root (pathlib.Path): The bench's state folder.
        name (str): The board's name, which is also its labgrid place's name.

    Returns:
        pathlib.Path: `<root>/boards/<name>`.
    """
    return root / "boards" / name


def checkout(root, name):
    """A board's working tree, a worktree of the project clone, used by whoever holds the board.

    Args:
        root (pathlib.Path): The bench's state folder.
        name (str): The board's name, which is also its labgrid place's name.

    Returns:
        pathlib.Path: `<root>/boards/<name>/checkout`.
    """
    return board(root, name) / "checkout"


def hold_record(root, place):
    """The record of who holds a place through the bench: the holder's process id.

    Args:
        root (pathlib.Path): The bench's state folder.
        place (str): The place's name.

    Returns:
        pathlib.Path: `<root>/holds/<place>`.
    """
    return root / "holds" / place


def boards(root):
    """The boards the owner has opened: those whose folder holds an `env.yaml`.

    Args:
        root (pathlib.Path): The bench's state folder.

    Returns:
        list[str]: Their names, sorted.
    """
    found = (root / "boards").glob("*/env.yaml")
    return sorted(each.parent.name for each in found)
