"""`config`: `Config.load` reads the layer's `bench.toml`, `host_settings` the host's own file.

`state_folder` reads the host file's state key.
"""

from pathlib import Path

import pytest
from helpers import holding, settings_file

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
    def _setup(self, tmp_path):
        self.file = tmp_path / "bench.toml"

    def test_config_load_reads_the_hooks_and_suites_from_the_layer(self):
        self.file.write_text(LAYER)

        loaded = config.Config.load(self.file)

        hooks = {"precondition": "true", "build": "just build", "bundle": "just bundle"}
        assert loaded.hooks == hooks, f"the hooks are {hooks}, not {loaded.hooks}"
        assert loaded.host_suite == "tests/host_suite", f"the host suite: {loaded.host_suite}"
        assert loaded.target_suite == "tests/target_suite", (
            f"the target suite: {loaded.target_suite}"
        )

    def test_config_load_raises_keyerror_on_a_missing_table(self):
        self.file.write_text('[hooks]\nprecondition = "true"\n')

        with pytest.raises(KeyError):
            config.Config.load(self.file)

    def test_config_load_raises_keyerror_on_a_missing_target_suite(self):
        self.file.write_text(LAYER.replace('target_suite = "tests/target_suite"\n', ""))

        with pytest.raises(KeyError, match="target_suite"):
            config.Config.load(self.file)


def leave_absent(file):
    """An arrangement that leaves the settings file absent."""


class TestHostSettings:
    """README "What a layer provides": the host's settings file holds `[github]`."""

    @pytest.fixture(autouse=True)
    def _setup(self):
        self.file = settings_file()
        self.file.parent.mkdir(parents=True, exist_ok=True)
        self.file.unlink(missing_ok=True)

    def test_host_settings_reads_the_github_table_from_the_settings_file(self):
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
            pytest.param(leave_absent, id="no file"),
            pytest.param(holding("[other]\nkey = 1\n"), id="no tables"),
        ],
    )
    def test_host_settings_leaves_every_field_none_when_the_settings_file_has_none(self, arrange):
        arrange(self.file)

        read = config.host_settings(self.file)

        nones = dict.fromkeys(
            ["github_repo", "github_app_id", "github_private_key", "github_check"]
        )
        assert read == nones, f"every field is None: {read}"


class TestStateFolder:
    """README "What a layer provides": `state_folder()` reads the settings' `[state] folder`."""

    @pytest.fixture(autouse=True)
    def _settings(self, bench_clone, tmp_path):
        self.tmp_path = tmp_path
        self.file = settings_file()

    def test_it_returns_the_folder_the_key_names(self):
        """An absolute folder is returned as given, with no subfolder required inside it."""
        folder = self.tmp_path / "state"
        folder.mkdir()
        self.file.write_text(f'[state]\nfolder = "{folder}"\n')

        found = config.state_folder()

        assert found == folder, f"state_folder() is {found}, not {folder}"

    def test_it_expands_a_leading_tilde_to_the_home_folder(self):
        """`~` is HOME, which is the test's `tmp_path`."""
        (self.tmp_path / "state").mkdir()
        self.file.write_text('[state]\nfolder = "~/state"\n')

        found = config.state_folder()

        assert found == self.tmp_path / "state", f"~/state expands to {found}"

    def test_it_does_not_resolve_a_symlinked_folder(self):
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
            pytest.param(holding("[state\nfolder = =\n"), id="not toml"),
            pytest.param(holding('[run]\nunit = "bench-run"\n'), id="no state key"),
            pytest.param(holding('state = "x"\n'), id="state is not a table"),
            pytest.param(holding("[state]\n"), id="no folder key"),
            pytest.param(holding("[state]\nfolder = 42\n"), id="not a string"),
            pytest.param(holding('[state]\nfolder = ""\n'), id="empty"),
            pytest.param(holding('[state]\nfolder = "relative/state"\n'), id="relative"),
            pytest.param(
                holding('[state]\nfolder = "~no-such-user-wisebench/state"\n'), id="unknown ~user"
            ),
        ],
    )
    def test_a_key_that_cannot_be_read_as_an_absolute_folder_is_refused(self, arrange):
        """The refusal names the key and the settings file."""
        arrange(self.file)

        with pytest.raises(ValueError) as refused:
            config.state_folder()

        message = str(refused.value)
        assert "[state] folder" in message, f"the message names the key: {message!r}"
        assert str(self.file) in message, f"the message names the settings file: {message!r}"

    def test_an_absolute_path_that_does_not_exist_is_created_with_its_parents(self):
        missing = self.tmp_path / "missing" / "state"
        self.file.write_text(f'[state]\nfolder = "{missing}"\n')

        found = config.state_folder()

        assert found == missing, f"state_folder() is {found}, not {missing}"
        assert missing.is_dir(), f"the folder and its parents are made: {missing}"
