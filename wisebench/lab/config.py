"""Config: the layer's `bench.toml` in a frozen dataclass.

`state_folder` and `host_settings` read the bench's own settings file.
"""

import tomllib
from dataclasses import dataclass
from pathlib import Path


def settings_path():
    """The bench's own settings file, `~/.config/wisebench/bench.toml`.

    Returns:
        pathlib.Path: Where `[state]`, `[github]` and `[run]` are read from; the file may not exist.
    """
    return Path.home() / ".config" / "wisebench" / "bench.toml"


def state_folder():
    """The bench's state folder, the `[state] folder` key of the settings file, made if missing.

    Returns:
        pathlib.Path: The folder, absolute, with a leading `~` expanded and no symlink resolved.

    Raises:
        ValueError: The key is unreadable (the file is missing, unreadable or not TOML, or has no
            `[state] folder`), or is not an absolute path; the message names the key and the
            settings file.
    """
    settings = settings_path()
    try:
        with open(settings, "rb") as f:
            value = tomllib.load(f)["state"]["folder"]
    except (OSError, tomllib.TOMLDecodeError, KeyError, TypeError) as exc:
        raise ValueError(f"{settings} has no readable [state] folder: {exc!r}") from exc
    try:
        folder = Path(value).expanduser()
    except (TypeError, RuntimeError) as exc:
        raise ValueError(
            f"[state] folder in {settings} is not an absolute path: {value!r}"
        ) from exc
    if not folder.is_absolute():
        raise ValueError(f"[state] folder in {settings} is not an absolute path: {value!r}")
    folder.mkdir(parents=True, exist_ok=True)
    return folder


def host_settings(settings):
    """The bench's own settings: `[github]` and `[run]` of its settings file.

    Args:
        settings (pathlib.Path): The bench's own settings file; see `settings_path()`.

    Returns:
        dict: `github_repo`, `github_app_id`, `github_private_key`, `github_check` and `run_unit`,
        each None where the file, or its table or key, is missing.

    Raises:
        OSError: An existing settings file could not be read.
        tomllib.TOMLDecodeError: The settings file is not valid TOML.
    """
    try:
        with open(settings, "rb") as f:
            bench = tomllib.load(f)
    except FileNotFoundError:
        bench = {}
    github = bench.get("github", {})
    return {
        "github_repo": github.get("repo"),
        "github_app_id": github.get("app_id"),
        "github_private_key": github.get("private_key"),
        "github_check": github.get("check"),
        "run_unit": bench.get("run", {}).get("unit"),
    }


@dataclass(frozen=True)
class Config:
    """The layer's configuration, read once from its `bench.toml`: its hooks and suites.

    Args:
        hooks (dict[str, str]): Command line for "precondition", "build" and "bundle".
        host_suite (str): Path to the host-side pytest suite, relative to the checkout.
        target_suite (str): Path to the target-side pytest suite, relative to the checkout.
        image_files (tuple[str, ...]): The files that make the image, relative to the builder's
            tree, `{machine}` unexpanded.
    """

    hooks: dict
    host_suite: str
    target_suite: str
    image_files: tuple

    @classmethod
    def load(cls, path):
        """Read and parse the layer's `bench.toml`: its `[hooks]`, `[tests]` and `[image]`.

        Args:
            path (pathlib.Path): Path to `bench.toml` in the checkout.

        Returns:
            Config: The parsed configuration.

        Raises:
            OSError: `path` could not be read.
            tomllib.TOMLDecodeError: `path` is not valid TOML.
            KeyError: A required table or key is missing.
            ValueError: `[image] files` is empty, or an entry is not a non-empty string.
        """
        with open(path, "rb") as f:
            return cls.parse(f.read().decode())

    @classmethod
    def parse(cls, text):
        """Parse the text of a layer's `bench.toml`.

        Args:
            text (str): The file's contents.

        Returns:
            Config: The parsed configuration.

        Raises:
            tomllib.TOMLDecodeError: `text` is not valid TOML.
            KeyError: A required table or key is missing.
            ValueError: `[image] files` is empty, or an entry is not a non-empty string.
        """
        raw = tomllib.loads(text)
        hooks, tests = raw["hooks"], raw["tests"]
        host_suite, target_suite = tests["host_suite"], tests["target_suite"]
        files = raw["image"]["files"]
        if (
            not isinstance(files, list)
            or not files
            or not all(isinstance(name, str) and name for name in files)
        ):
            raise ValueError(
                f"[image] files must be a non-empty list of non-empty strings: {files!r}"
            )
        return cls(
            hooks=hooks,
            host_suite=host_suite,
            target_suite=target_suite,
            image_files=tuple(files),
        )
