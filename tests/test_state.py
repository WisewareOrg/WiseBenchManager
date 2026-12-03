"""`state`: the bench's state folder's layout; nothing locates the folder from the install."""

from wisebench.lab import state


def test_state_has_no_locator_from_the_install_path():
    """The folder comes from the settings file only; `state` offers no `root()` to find it."""
    assert not hasattr(state, "root"), "state.root() derives the folder from the install path"
