"""Config: the layer's `bench.toml` and the bench's own, parsed once into a frozen dataclass."""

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
            `[state] folder`), is not an absolute path, or names no folder; the message names the
            key and the settings file.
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
    """The host-settings fields of `Config`: `[github]` and `[run]` of the bench's own file.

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
    """The bench's configuration, read once: the layer's hooks and suites, the bench's own settings.

    Args:
        hooks (dict[str, str]): Command line for "precondition", "build" and "bundle".
        host_suite (str): Path to the host-side pytest suite, relative to the checkout.
        target_suite (str): Path to the target-side pytest suite, relative to the checkout.
        github_repo (str | None): The repository the verdict is posted against, as
            "owner/name"; None without a `[github]` table in the settings file, which `bench run`
            requires.
        github_app_id (int | None): The GitHub App's id; None under the same condition.
        github_private_key (str | None): Path to the App's PEM-encoded private key, outside
            the checkout; None under the same condition.
        github_check (str | None): The check run's name, as the layer's ruleset lists it; None
            under the same condition.
        run_unit (str | None): The systemd unit base name (`[run] unit`) `bench run` stops
            on the bench's own failure; None without a `[run]` table in the settings file, which
            `bench run` requires.
    """

    hooks: dict
    host_suite: str
    target_suite: str
    github_repo: str | None = None
    github_app_id: int | None = None
    github_private_key: str | None = None
    github_check: str | None = None
    run_unit: str | None = None

    @classmethod
    def load(cls, path, settings):
        """Read and parse the layer's `bench.toml` and the bench's own settings file.

        `[hooks]` and `[tests]` come from the layer's file; `[github]` and `[run]` come only from
        the settings file, and a missing settings file leaves them None.

        Args:
            path (pathlib.Path): Path to `bench.toml` in the checkout.
            settings (pathlib.Path): The bench's own settings file; see `settings_path()`.

        Returns:
            Config: The parsed configuration.

        Raises:
            OSError: `path`, or an existing settings file, could not be read.
            tomllib.TOMLDecodeError: `path` or the settings file is not valid TOML.
            KeyError: A required table or key is missing.
        """
        with open(path, "rb") as f:
            raw = tomllib.load(f)
        return cls(
            hooks=raw["hooks"],
            host_suite=raw["tests"]["host_suite"],
            target_suite=raw["tests"]["target_suite"],
            **host_settings(settings),
        )
