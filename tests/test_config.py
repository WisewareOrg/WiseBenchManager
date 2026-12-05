"""`Config.load` reads the layer's `bench.toml`; `host_settings` the host's own file.

`state_folder` reads its state key.
"""

from pathlib import Path
from types import SimpleNamespace

import pytest
from helpers import settings_file

from wisebench.lab import config


def test_config_load_reads_the_hooks_and_suites_from_the_layer(tmp_path: Path) -> None:
    """Config.load reads the hooks and suites from the layer's file.

    Args:
        tmp_path: The directory the layer's `bench.toml` goes in.
    """
    (tmp_path / "bench.toml").write_text(
        """
        [hooks]
        precondition = "true"
        build = "just build"
        bundle = "just bundle"

        [tests]
        host_suite = "tests/host_suite"
        target_suite = "tests/target_suite"
        """
    )

    loaded = config.Config.load(tmp_path / "bench.toml")

    assert loaded.hooks == {"precondition": "true", "build": "just build", "bundle": "just bundle"}
    assert loaded.host_suite == "tests/host_suite"
    assert loaded.target_suite == "tests/target_suite"


def test_host_settings_reads_github_and_the_run_unit_from_the_settings_file() -> None:
    """`[github]` and `[run]` come from the settings file."""
    settings_file().parent.mkdir(parents=True, exist_ok=True)
    settings_file().write_text(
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

    assert config.host_settings(settings_file()) == {
        "github_repo": "acme/layer",
        "github_app_id": 1,
        "github_private_key": "/outside/the/tree/app.pem",
        "github_check": "bench",
        "run_unit": "bench-run",
    }


def test_host_settings_leaves_every_field_none_when_the_settings_file_has_none() -> None:
    """Every field is None when the settings file is absent, or holds no `[github]` or `[run]`."""
    nones = dict.fromkeys(["github_repo", "github_app_id", "github_private_key", "github_check", "run_unit"])
    absent = config.host_settings(settings_file())
    settings_file().parent.mkdir(parents=True, exist_ok=True)
    settings_file().write_text("[other]\nkey = 1\n")

    empty = config.host_settings(settings_file())

    assert absent == nones, f"no settings file: {absent}"
    assert empty == nones, f"no tables: {empty}"


def test_config_load_raises_keyerror_on_a_missing_table(tmp_path: Path) -> None:
    """Config.load raises KeyError when a required table is missing.

    Args:
        tmp_path: The directory the layer's `bench.toml` goes in.
    """
    (tmp_path / "bench.toml").write_text('[hooks]\nprecondition = "true"\n')
    with pytest.raises(KeyError):
        config.Config.load(tmp_path / "bench.toml")


def test_config_load_raises_keyerror_on_a_missing_target_suite(tmp_path: Path) -> None:
    """Config.load raises KeyError when [tests] target_suite is missing.

    Args:
        tmp_path: The directory the layer's `bench.toml` goes in.
    """
    (tmp_path / "bench.toml").write_text(
        """
        [hooks]
        precondition = "true"
        build = "just build"
        bundle = "just bundle"

        [tests]
        host_suite = "tests/host_suite"
        """
    )
    with pytest.raises(KeyError, match="target_suite"):
        config.Config.load(tmp_path / "bench.toml")


class TestStateFolder:
    """`state_folder()`: the `[state] folder` key of the bench's settings file."""

    @pytest.fixture(autouse=True)
    def _settings(self, bench_clone: SimpleNamespace, tmp_path: Path) -> None:
        """Remember the test's directory and its settings file.

        Args:
            bench_clone: The fake state folder, whose settings file the test rewrites.
            tmp_path: The test's own temporary directory, which is HOME.
        """
        self.tmp_path = tmp_path
        self.file = settings_file()

    def assert_refused_naming_key_and_file(self) -> str:
        """Expect `state_folder()` to refuse with a message naming the key and the settings file.

        Returns:
            The refusal's message.
        """
        with pytest.raises(ValueError) as refused:
            config.state_folder()

        message = str(refused.value)
        assert "[state] folder" in message, f"the message names the key: {message!r}"
        assert str(self.file) in message, f"the message names the settings file: {message!r}"
        return message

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

    def test_a_missing_settings_file_is_refused(self) -> None:
        """With no settings file, `state_folder()` refuses."""
        self.file.unlink()

        self.assert_refused_naming_key_and_file()

    def test_a_settings_file_that_cannot_be_read_is_refused(self) -> None:
        """With a directory where the settings file should be, `state_folder()` refuses."""
        self.file.unlink()
        self.file.mkdir()

        self.assert_refused_naming_key_and_file()

    def test_a_settings_file_that_is_not_toml_is_refused(self) -> None:
        """A settings file that does not parse makes `state_folder()` refuse."""
        self.file.write_text("[state\nfolder = =\n")

        self.assert_refused_naming_key_and_file()

    @pytest.mark.parametrize(
        "text",
        ['[run]\nunit = "bench-run"\n', 'state = "x"\n'],
        ids=["no state key", "state is not a table"],
    )
    def test_a_settings_file_with_no_state_table_is_refused(self, text: str) -> None:
        """A settings file with no `[state]` table makes `state_folder()` refuse.

        Args:
            text: The settings file's text.
        """
        self.file.write_text(text)

        self.assert_refused_naming_key_and_file()

    def test_a_state_table_with_no_folder_is_refused(self) -> None:
        """A `[state]` table with no `folder` key makes `state_folder()` refuse."""
        self.file.write_text("[state]\n")

        self.assert_refused_naming_key_and_file()

    @pytest.mark.parametrize(
        "value",
        ["42", '""', '"relative/state"', '"~no-such-user-wisebench/state"'],
        ids=["not a string", "empty", "relative", "unknown ~user"],
    )
    def test_a_folder_that_is_not_an_absolute_path_is_refused(self, value: str) -> None:
        """A `folder` that is not a string, or is empty, relative or names an unknown `~user`, is refused.

        Args:
            value: The TOML text of the folder's value.
        """
        self.file.write_text(f"[state]\nfolder = {value}\n")

        self.assert_refused_naming_key_and_file()

    def test_an_absolute_path_that_does_not_exist_is_created_with_its_parents(self) -> None:
        """An absolute folder that is not there yet is returned, made with its parents."""
        missing = self.tmp_path / "missing" / "state"
        self.file.write_text(f'[state]\nfolder = "{missing}"\n')

        found = config.state_folder()

        assert found == missing, f"state_folder() is {found}, not {missing}"
        assert missing.is_dir(), f"the folder and its parents are made: {missing}"
