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

    def __init__(self, *args, **kwargs):
        self.__dict__["_args"] = args

    def __setstate__(self, state):
        if isinstance(state, dict):
            self.__dict__.update(state)
        else:
            self.__dict__["_state"] = state

    def __setitem__(self, key, value):
        self.__dict__.setdefault("_items", {})[key] = value

    def append(self, value):
        self.__dict__.setdefault("_list", []).append(value)

    def extend(self, values):
        self.__dict__.setdefault("_list", []).extend(values)

    def update(self, *args, **kwargs):
        pass


class _Unpickler(pickle.Unpickler):
    def find_class(self, module, name):
        return type(name, (Holder,), {"_origin": f"{module}.{name}"})

    def persistent_load(self, pid):
        return None


def load(encoded: str):
    """The object in a base64 pickle, with every class replaced by a holder."""
    raw = base64.b64decode(encoded)
    if len(raw) > MAX_BYTES:
        raise ValueError("pickle too large")
    return _Unpickler(io.BytesIO(raw)).load()


def fields(obj) -> dict:
    """The attributes of a loaded event."""
    return {k: v for k, v in vars(obj).items() if not k.startswith("_args")} if hasattr(obj, "__dict__") else {}
