"""`Config.load` reads the layer's `bench.toml`; `host_settings` the host's own file;
`state_folder` its state key."""

import pytest
from helpers import settings_file

from wisebench.lab import config

_WITHOUT_IMAGE = """
[hooks]
precondition = "true"
build = "true"
bundle = "true"

[tests]
host_suite = "h"
target_suite = "t"
"""


def _load(directory, text):
    """`Config.load` of a `bench.toml` holding `text`."""
    (directory / "bench.toml").write_text(text)
    return config.Config.load(directory / "bench.toml")


def test_config_load_reads_the_hooks_and_suites_from_the_layer(tmp_path):
    """Config.load reads the hooks and suites from the layer's file."""
    (tmp_path / "bench.toml").write_text(
        """
        [hooks]
        precondition = "true"
        build = "just build"
        bundle = "just bundle"

        [tests]
        host_suite = "tests/host_suite"
        target_suite = "tests/target_suite"

        [image]
        files = ["build/{machine}/bundle.raucb", "build/manifest"]
        """
    )

    loaded = config.Config.load(tmp_path / "bench.toml")

    assert loaded.hooks == {"precondition": "true", "build": "just build", "bundle": "just bundle"}
    assert loaded.host_suite == "tests/host_suite"
    assert loaded.target_suite == "tests/target_suite"
    assert loaded.image_files == ("build/{machine}/bundle.raucb", "build/manifest")


def test_host_settings_reads_github_and_the_run_unit_from_the_settings_file():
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


def test_host_settings_leaves_every_field_none_when_the_settings_file_has_none():
    """Every field is None when the settings file is absent, or holds no `[github]` or `[run]`."""
    nones = dict.fromkeys(
        ["github_repo", "github_app_id", "github_private_key", "github_check", "run_unit"]
    )
    absent = config.host_settings(settings_file())
    settings_file().parent.mkdir(parents=True, exist_ok=True)
    settings_file().write_text("[other]\nkey = 1\n")

    empty = config.host_settings(settings_file())

    assert absent == nones, f"no settings file: {absent}"
    assert empty == nones, f"no tables: {empty}"


def test_config_load_raises_keyerror_on_a_missing_table(tmp_path):
    """Config.load raises KeyError when a required table is missing."""
    (tmp_path / "bench.toml").write_text('[hooks]\nprecondition = "true"\n')
    with pytest.raises(KeyError):
        config.Config.load(tmp_path / "bench.toml")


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
        config.Config.load(tmp_path / "bench.toml")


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

    def test_an_absolute_path_that_does_not_exist_is_created_with_its_parents(self):
        missing = self.tmp_path / "missing" / "state"
        self.file.write_text(f'[state]\nfolder = "{missing}"\n')

        found = config.state_folder()

        assert found == missing, f"state_folder() is {found}, not {missing}"
        assert missing.is_dir(), f"the folder and its parents are made: {missing}"


@pytest.mark.parametrize(
    ("image_table", "missing"),
    [("", "image"), ("[image]\n", "files")],
    ids=["no [image]", "no files"],
)
def test_config_load_raises_keyerror_without_an_image_table_or_its_files(
    tmp_path, image_table, missing
):
    """A `bench.toml` with no `[image]`, or no `files` in it, is rejected as a missing table is."""
    with pytest.raises(KeyError, match=missing):
        _load(tmp_path, _WITHOUT_IMAGE + image_table)


@pytest.mark.parametrize("files", ["[]", '[""]', "[1]", '"a.raucb"', '["a", ""]'])
def test_config_load_raises_valueerror_naming_the_files_when_they_are_invalid(tmp_path, files):
    """An empty `files`, or an entry that is not a non-empty string, names `[image] files`."""
    with pytest.raises(ValueError, match=r"\[image\] files"):
        _load(tmp_path, _WITHOUT_IMAGE + f"[image]\nfiles = {files}\n")
