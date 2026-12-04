"""`Config.load` reads `bench.toml` into the frozen dataclass; `state_folder` the state key."""

import pytest
from helpers import settings_file

from wisebench.lab import config


def test_config_load_reads_the_hooks_and_suites_from_the_layer_and_github_from_the_settings(
    tmp_path,
):
    """Config.load reads the hooks and suites from the layer's file, [github] from the settings."""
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
    settings_file().parent.mkdir(parents=True, exist_ok=True)
    settings_file().write_text(
        """
        [github]
        repo = "acme/layer"
        app_id = 1
        private_key = "/outside/the/tree/app.pem"
        check = "bench"
        """
    )
    loaded = config.Config.load(tmp_path / "bench.toml", settings_file())
    assert loaded.hooks == {"precondition": "true", "build": "just build", "bundle": "just bundle"}
    assert loaded.host_suite == "tests/host_suite"
    assert loaded.target_suite == "tests/target_suite"
    assert loaded.github_repo == "acme/layer"
    assert loaded.github_app_id == 1
    assert loaded.github_private_key == "/outside/the/tree/app.pem"
    assert loaded.github_check == "bench"
    assert loaded.run_unit is None


def test_config_load_reads_the_run_unit_from_the_settings_and_ignores_the_layers_tables(tmp_path):
    """A `[github]` or `[run]` in the layer's `bench.toml` is ignored; the settings' are used."""
    (tmp_path / "bench.toml").write_text(
        """
        [hooks]
        precondition = "true"
        build = "just build"
        bundle = "just bundle"

        [tests]
        host_suite = "tests/host_suite"
        target_suite = "tests/target_suite"

        [github]
        repo = "layer/ignored"
        app_id = 99
        private_key = "/layer/ignored.pem"
        check = "ignored"

        [run]
        unit = "layer-unit"
        """
    )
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
    loaded = config.Config.load(tmp_path / "bench.toml", settings_file())
    assert loaded.run_unit == "bench-run"
    assert loaded.github_repo == "acme/layer"


def test_config_load_leaves_github_fields_none_when_the_settings_have_none(tmp_path):
    """Config.load leaves every github field None when the settings file has no [github]."""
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
    loaded = config.Config.load(tmp_path / "bench.toml", settings_file())
    assert loaded.github_repo is None
    assert loaded.github_app_id is None
    assert loaded.github_private_key is None
    assert loaded.github_check is None


def test_config_load_raises_keyerror_on_a_missing_table(tmp_path):
    """Config.load raises KeyError when a required table is missing."""
    (tmp_path / "bench.toml").write_text('[hooks]\nprecondition = "true"\n')
    with pytest.raises(KeyError):
        config.Config.load(tmp_path / "bench.toml", settings_file())


def test_config_load_raises_keyerror_on_a_missing_target_suite(tmp_path):
    """Config.load raises KeyError when [tests] target_suite is missing."""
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
        config.Config.load(tmp_path / "bench.toml", settings_file())


class TestStateFolder:
    """`state_folder()`: the `[state] folder` key of the bench's settings file."""

    @pytest.fixture(autouse=True)
    def _settings(self, bench_clone, tmp_path):
        self.tmp_path = tmp_path
        self.file = settings_file()

    def assert_refused_naming_key_and_file(self):
        """Expect `state_folder()` to refuse with a message naming the key and the settings file."""
        with pytest.raises(ValueError) as refused:
            config.state_folder()

        message = str(refused.value)
        assert "[state] folder" in message, f"the message names the key: {message!r}"
        assert str(self.file) in message, f"the message names the settings file: {message!r}"
        return message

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

    def test_a_missing_settings_file_is_refused(self):
        self.file.unlink()

        self.assert_refused_naming_key_and_file()

    def test_a_settings_file_that_cannot_be_read_is_refused(self):
        self.file.unlink()
        self.file.mkdir()

        self.assert_refused_naming_key_and_file()

    def test_a_settings_file_that_is_not_toml_is_refused(self):
        self.file.write_text("[state\nfolder = =\n")

        self.assert_refused_naming_key_and_file()

    @pytest.mark.parametrize(
        "text",
        ['[run]\nunit = "bench-run"\n', 'state = "x"\n'],
        ids=["no state key", "state is not a table"],
    )
    def test_a_settings_file_with_no_state_table_is_refused(self, text):
        self.file.write_text(text)

        self.assert_refused_naming_key_and_file()

    def test_a_state_table_with_no_folder_is_refused(self):
        self.file.write_text("[state]\n")

        self.assert_refused_naming_key_and_file()

    @pytest.mark.parametrize(
        "value",
        ["42", '""', '"relative/state"', '"~no-such-user-wisebench/state"'],
        ids=["not a string", "empty", "relative", "unknown ~user"],
    )
    def test_a_folder_that_is_not_an_absolute_path_is_refused(self, value):
        self.file.write_text(f"[state]\nfolder = {value}\n")

        self.assert_refused_naming_key_and_file()

    def test_an_absolute_path_that_does_not_exist_is_refused_naming_the_path(self):
        missing = self.tmp_path / "missing"
        self.file.write_text(f'[state]\nfolder = "{missing}"\n')

        message = self.assert_refused_naming_key_and_file()

        assert str(missing) in message, f"the message names the path: {message!r}"

    def test_an_absolute_path_that_is_a_file_is_refused_naming_the_path(self):
        a_file = self.tmp_path / "a-file"
        a_file.write_text("")
        self.file.write_text(f'[state]\nfolder = "{a_file}"\n')

        message = self.assert_refused_naming_key_and_file()

        assert str(a_file) in message, f"the message names the path: {message!r}"
