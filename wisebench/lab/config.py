"""Config: the layer's `bench.toml` in a frozen dataclass.

`state_folder` and `host_settings` read the bench's own settings file.
"""

import tomllib
from dataclasses import dataclass
from pathlib import Path
from typing import Any


def settings_path() -> Path:
    """The bench's own settings file, `~/.config/wisebench/bench.toml`.

    Returns:
        Where `[state]`, `[github]` and `[run]` are read from; the file may not exist.
    """
    return Path.home() / ".config" / "wisebench" / "bench.toml"


def state_folder() -> Path:
    """The bench's state folder, the `[state] folder` key of the settings file, made if missing.

    Returns:
        The folder, absolute, with a leading `~` expanded and no symlink resolved.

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
        raise ValueError(f"[state] folder in {settings} is not an absolute path: {value!r}") from exc
    if not folder.is_absolute():
        raise ValueError(f"[state] folder in {settings} is not an absolute path: {value!r}")
    folder.mkdir(parents=True, exist_ok=True)
    return folder


def host_settings(settings: Path) -> dict[str, Any]:
    """The bench's own settings: `[github]` of its settings file.

    Args:
        settings: The bench's own settings file; see `settings_path()`.

    Returns:
        `github_repo`, `github_app_id`, `github_private_key` and `github_check`,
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
    }


@dataclass(frozen=True)
class Config:
    """The layer's configuration, read once from its `bench.toml`: its hooks and suites.

    Attributes:
        hooks: Command line for "precondition", "build" and "bundle".
        host_suite: Path to the host-side pytest suite, relative to the checkout.
        target_suite: Path to the target-side pytest suite, relative to the checkout.
    """

    hooks: dict
    host_suite: str
    target_suite: str

    @classmethod
    def load(cls, path: Path) -> "Config":
        """Read and parse the layer's `bench.toml`: its `[hooks]` and `[tests]`.

        Args:
            path: Path to `bench.toml` in the checkout.

        Returns:
            The parsed configuration.

        Raises:
            OSError: `path` could not be read.
            tomllib.TOMLDecodeError: `path` is not valid TOML.
            KeyError: A required table or key is missing.
        """
        with open(path, "rb") as f:
            raw = tomllib.load(f)
        return cls(
            hooks=raw["hooks"],
            host_suite=raw["tests"]["host_suite"],
            target_suite=raw["tests"]["target_suite"],
        )
