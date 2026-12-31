"""Reads BitBake's pickled events without running anything they name.

Every class a pickle asks for is replaced by an empty holder, so unpickling can neither import a module nor call a
function from the pickle; what is left is the data the event carried.
"""

import base64
import io
import pickle

MAX_BYTES = 64 * 1024 * 1024


class Holder:
    """Stands in for any class: keeps constructor arguments and state, does nothing else."""

    def __init__(self, *args: object, **kwargs: object) -> None:
        """Keep the constructor arguments.

        Args:
            *args: The positional arguments, kept.
            **kwargs: The keyword arguments, dropped.
        """
        self.__dict__["_args"] = args

    def __setstate__(self, state: object) -> None:
        """Keep the pickled state: a dict's items become attributes, anything else is held as `_state`.

        Args:
            state: The pickled state.
        """
        if isinstance(state, dict):
            self.__dict__.update(state)
        else:
            self.__dict__["_state"] = state

    def __setitem__(self, key: object, value: object) -> None:
        """Keep an item the pickle sets.

        Args:
            key: The item's key.
            value: The item's value.
        """
        self.__dict__.setdefault("_items", {})[key] = value

    def append(self, value: object) -> None:
        """Keep a value the pickle appends.

        Args:
            value: The appended value.
        """
        self.__dict__.setdefault("_list", []).append(value)

    def extend(self, values: object) -> None:
        """Keep the values the pickle extends the list with.

        Args:
            values: The values.
        """
        self.__dict__.setdefault("_list", []).extend(values)

    def update(self, *args: object, **kwargs: object) -> None:
        """Ignore an update.

        Args:
            *args: Ignored.
            **kwargs: Ignored.
        """


class _Unpickler(pickle.Unpickler):
    """An unpickler that imports nothing."""

    def find_class(self, module: str, name: str) -> type:
        """Replace the class the pickle names.

        Args:
            module: The module the pickle names.
            name: The class the pickle names.

        Returns:
            A new holder class carrying the original name.
        """
        return type(name, (Holder,), {"_origin": f"{module}.{name}"})

    def persistent_load(self, pid: object) -> None:
        """Resolve no persistent reference.

        Args:
            pid: The persistent id, ignored.
        """
        return None


def load(encoded: str) -> object:
    """The object in a base64 pickle, with every class replaced by a holder.

    Args:
        encoded: The base64 text of the pickle.

    Returns:
        The loaded object.

    Raises:
        ValueError: The pickle is larger than `MAX_BYTES`.
    """
    raw = base64.b64decode(encoded)
    if len(raw) > MAX_BYTES:
        raise ValueError("pickle too large")
    return _Unpickler(io.BytesIO(raw)).load()


def fields(obj: object) -> dict:
    """The attributes of a loaded event.

    Args:
        obj: The loaded event.

    Returns:
        Its attributes, without the kept constructor arguments.
    """
    return {k: v for k, v in vars(obj).items() if not k.startswith("_args")} if hasattr(obj, "__dict__") else {}
