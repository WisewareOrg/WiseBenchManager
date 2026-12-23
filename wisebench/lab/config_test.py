"""`config`: `Config.load` reads the layer's `bench.toml`, `host_settings` the host's own file.

`state_folder` reads the host file's state key.
"""

from collections.abc import Callable
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest

from tests.helpers import settings_file, writes
from wisebench.lab import config

LAYER = """
[hooks]
precondition = "true"
build = "just build"
bundle = "just bundle"

[tests]
host_suite = "tests/host_suite"
target_suite = "tests/target_suite"
"""


class TestTheLayersConfig:
    """README "What a layer provides": the layer's `bench.toml` names its hooks and suites."""

    @pytest.fixture(autouse=True)
    def _setup(self, tmp_path: Path) -> None:
        """Name the layer's `bench.toml` under the test's folder.

        Args:
            tmp_path: The test's folder.
        """
        self.file = tmp_path / "bench.toml"

    def test_config_load_reads_the_hooks_and_suites_from_the_layer(self) -> None:
        """`Config.load` returns the layer's hooks and its host and target suites."""
        self.file.write_text(LAYER)

        loaded = config.Config.load(self.file)

        hooks = {"precondition": "true", "build": "just build", "bundle": "just bundle"}
        assert loaded.hooks == hooks, f"the hooks are {hooks}, not {loaded.hooks}"
        assert loaded.host_suite == "tests/host_suite", f"the host suite: {loaded.host_suite}"
        assert loaded.target_suite == "tests/target_suite", f"the target suite: {loaded.target_suite}"

    def test_config_load_raises_keyerror_on_a_missing_table(self) -> None:
        """`Config.load` raises `KeyError` when a required table is missing."""
        self.file.write_text('[hooks]\nprecondition = "true"\n')

        with pytest.raises(KeyError):
            config.Config.load(self.file)

    def test_config_load_raises_keyerror_on_a_missing_target_suite(self) -> None:
        """`Config.load` raises `KeyError` naming the missing `target_suite` key."""
        self.file.write_text(LAYER.replace('target_suite = "tests/target_suite"\n', ""))

        with pytest.raises(KeyError, match="target_suite"):
            config.Config.load(self.file)


class TestHostSettings:
    """README "What a layer provides": the host's settings file holds `[github]`."""

    @pytest.fixture(autouse=True)
    def _setup(self) -> None:
        """Name the host's settings file."""
        self.file = settings_file()

    def test_host_settings_reads_the_github_table_from_the_settings_file(self) -> None:
        """`[github]` comes from the settings file; `[run]` is not read."""
        self.file.write_text(
            """
            [github]
            repo = "acme/layer"
            app_id = 1
            private_key = "/outside/the/tree/app.pem"
            check = "bench"

            [run]
            unit = "bench-run"
            """
        )

        read = config.host_settings(self.file)

        assert read == {
            "github_repo": "acme/layer",
            "github_app_id": 1,
            "github_private_key": "/outside/the/tree/app.pem",
            "github_check": "bench",
        }, f"the [github] table, and nothing of [run]: {read}"

    @pytest.mark.parametrize(
        "arrange",
        [
            pytest.param(Path.unlink, id="no file"),
            pytest.param(writes("[other]\nkey = 1\n"), id="no tables"),
        ],
    )
    def test_host_settings_leaves_every_field_none_when_the_settings_file_has_none(
        self, arrange: Callable[[Path], Any]
    ) -> None:
        """Every field is None when the settings file is missing or holds no `[github]` table.

        Args:
            arrange: Makes the settings file missing or without `[github]`.
        """
        arrange(self.file)

        read = config.host_settings(self.file)

        nones = dict.fromkeys(["github_repo", "github_app_id", "github_private_key", "github_check"])
        assert read == nones, f"every field is None: {read}"


class TestStateFolder:
    """README "What a layer provides": `state_folder()` reads the settings' `[state] folder`."""

    @pytest.fixture(autouse=True)
    def _settings(self, bench_clone: SimpleNamespace, tmp_path: Path) -> None:
        """Name the test's folder and the host's settings file.

        Args:
            bench_clone: The mock state folder, named in the settings file.
            tmp_path: The test's folder, which is HOME.
        """
        self.tmp_path = tmp_path
        self.file = settings_file()

    def test_it_returns_the_folder_the_key_names(self) -> None:
        """An absolute folder is returned as given, with no subfolder required inside it."""
        folder = self.tmp_path / "state"
        folder.mkdir()
        self.file.write_text(f'[state]\nfolder = "{folder}"\n')

        found = config.state_folder()

        assert found == folder, f"state_folder() is {found}, not {folder}"

    def test_it_expands_a_leading_tilde_to_the_home_folder(self) -> None:
        """`~` is HOME, which is the test's `tmp_path`."""
        (self.tmp_path / "state").mkdir()
        self.file.write_text('[state]\nfolder = "~/state"\n')

        found = config.state_folder()

        assert found == self.tmp_path / "state", f"~/state expands to {found}"

    def test_it_does_not_resolve_a_symlinked_folder(self) -> None:
        """The path is returned as written, not as its link target."""
        target = self.tmp_path / "target"
        target.mkdir()
        link = self.tmp_path / "link"
        link.symlink_to(target)
        self.file.write_text(f'[state]\nfolder = "{link}"\n')

        found = config.state_folder()

        assert found == link, f"state_folder() is {found}, the link is {link}"

    @pytest.mark.parametrize(
        "arrange",
        [
            pytest.param(Path.unlink, id="no settings file"),
            pytest.param(lambda file: (file.unlink(), file.mkdir()), id="cannot be read"),
            pytest.param(writes("[state\nfolder = =\n"), id="not toml"),
            pytest.param(writes('[run]\nunit = "bench-run"\n'), id="no state key"),
            pytest.param(writes('state = "x"\n'), id="state is not a table"),
            pytest.param(writes("[state]\n"), id="no folder key"),
            pytest.param(writes("[state]\nfolder = 42\n"), id="not a string"),
            pytest.param(writes('[state]\nfolder = ""\n'), id="empty"),
            pytest.param(writes('[state]\nfolder = "relative/state"\n'), id="relative"),
            pytest.param(writes('[state]\nfolder = "~no-such-user-wisebench/state"\n'), id="unknown ~user"),
        ],
    )
    def test_a_key_that_cannot_be_read_as_an_absolute_folder_is_refused(self, arrange: Callable[[Path], Any]) -> None:
        """The refusal names the key and the settings file.

        Args:
            arrange: Makes the settings file unusable in one way.
        """
        arrange(self.file)

        with pytest.raises(ValueError) as refused:
            config.state_folder()

        message = str(refused.value)
        assert "[state] folder" in message, f"the message names the key: {message!r}"
        assert str(self.file) in message, f"the message names the settings file: {message!r}"

    def test_an_absolute_path_that_does_not_exist_is_created_with_its_parents(self) -> None:
        """`state_folder()` makes a missing absolute folder with its parents."""
        missing = self.tmp_path / "missing" / "state"
        self.file.write_text(f'[state]\nfolder = "{missing}"\n')

        found = config.state_folder()

        assert found == missing, f"state_folder() is {found}, not {missing}"
        assert missing.is_dir(), f"the folder and its parents are made: {missing}"
