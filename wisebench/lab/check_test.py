"""`Check`: a check run per board type, started then completed, through PyGithub's app auth."""

import json
from pathlib import Path
from types import SimpleNamespace
from typing import Any, cast
from unittest.mock import create_autospec

import jwt
import pytest
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from github import Auth, CheckRun, Commit, Github, GithubIntegration, Repository
from github.Installation import Installation
from github.Requester import Requester

from tests.helpers import FIXTURES
from wisebench.lab import check
from wisebench.lab.check import Check

INVALID_CONCLUSIONS = ["pending", "neutral", "skipped", "cancelled"]


class CheckRuns(list):
    """Check runs as PyGithub pages them: iterable, with a `totalCount`."""

    @property
    def totalCount(self) -> int:  # noqa: N802 -- PyGithub's spelling
        """How many check runs the page holds.

        Returns:
            The number of check runs.
        """
        return len(self)


class CheckCase:
    """A private key file outside any tree, as `[github] private_key` names one."""

    @pytest.fixture(autouse=True)
    def _key(self, monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
        """Write a private key file in the test's temporary folder.

        Args:
            monkeypatch: pytest's monkeypatch fixture.
            tmp_path: The test's temporary folder.
        """
        self.monkeypatch = monkeypatch
        self.key = tmp_path / "app.pem"
        self.key.write_text("not-a-real-key")

    def check(self, name: str = "bench", machine: str = "zero-w") -> Check:
        """The `Check` of `machine`'s type, named `name`, of the repository acme/layer.

        Args:
            name: The check run's base name.
            machine: The board type's `machine=` tag.

        Returns:
            The `Check`.
        """
        return check.Check("acme/layer", 1, self.key, name, machine)


class TestTheCheckSettings(CheckCase):
    """README "Setting the GitHub App up": `[github]`'s repo, app id, key and check name."""

    def test_init_raises_oserror_when_the_private_key_path_is_missing(self) -> None:
        """`Check` raises `OSError` when the private key path is missing."""
        self.key.unlink()

        with pytest.raises(OSError):
            self.check()

    @pytest.mark.parametrize(
        ("repo", "app_id", "private_key", "check_name", "missing"),
        [
            (None, 1, "key", "bench", "repo"),
            ("acme/layer", None, "key", "bench", "app_id"),
            ("acme/layer", 1, None, "bench", "private_key"),
            ("acme/layer", 1, "key", None, "check"),
        ],
    )
    def test_init_raises_valueerror_naming_a_none_argument(
        self, repo: str | None, app_id: int | None, private_key: str | None, check_name: str | None, missing: str
    ) -> None:
        """`Check` raises `ValueError` naming the argument that is None.

        Args:
            repo: The repository argument.
            app_id: The app id argument.
            private_key: The private key argument.
            check_name: The check name argument.
            missing: The name of the argument that is None.
        """
        with pytest.raises(ValueError) as raised:
            arguments = cast("tuple[str, int, str, str]", (repo, app_id, private_key, check_name))
            check.Check(*arguments, "m")

        said = str(raised.value)
        assert f"[github] {missing} is required" in said, f"it names {missing}: {said!r}"

    @pytest.mark.parametrize("repo", ["acme-layer", "acme/layer/extra"])
    def test_init_raises_valueerror_when_repo_is_not_owner_slash_name(self, repo: str) -> None:
        """`Check` documents the `ValueError`; its text is CPython's own and is not pinned.

        Args:
            repo: A repository that is not exactly owner and name.
        """
        with pytest.raises(ValueError):
            check.Check(repo, 1, self.key, "bench", "m")


class TestACheckRun(CheckCase):
    """README "The job": a CI job completes the check run its tick started.

    `GithubIntegration` is an autospec chain down to the repository, so every call takes
    PyGithub's real signatures.
    """

    @pytest.fixture(autouse=True)
    def _github(self, _key: None) -> None:
        """Chain autospecs from `GithubIntegration` down to the repository.

        Args:
            _key: Orders this fixture after the private key is written.
        """
        self.repository = create_autospec(Repository.Repository, instance=True)
        self.repository.create_check_run.return_value = create_autospec(CheckRun.CheckRun, instance=True)
        self.repository.get_check_run.return_value = create_autospec(CheckRun.CheckRun, instance=True)
        self.repository.get_commit.return_value = create_autospec(Commit.Commit, instance=True)
        self.github = create_autospec(Github, instance=True)
        self.github.get_repo.return_value = self.repository
        installation = create_autospec(Installation, instance=True)
        installation.get_github_for_installation.return_value = self.github
        self.integration = create_autospec(GithubIntegration)
        self.integration.return_value.get_repo_installation.return_value = installation
        self.monkeypatch.setattr(check, "GithubIntegration", self.integration)

    def on_the_commit(self, *names: str) -> None:
        """Make the commit carry check runs of these names, as GitHub filters them by name.

        Args:
            *names: The check runs' names.
        """
        commit = self.repository.get_commit.return_value
        commit.get_check_runs.side_effect = lambda check_name=None, **kwargs: CheckRuns(
            SimpleNamespace(name=name) for name in names if check_name in (None, name)
        )

    def test_start_creates_the_types_check_run_in_progress_and_returns_its_id(self) -> None:
        """`start` creates the type's check run in progress and returns its id."""
        self.repository.create_check_run.return_value.id = 42

        check_id = self.check("a-different-check-name").start("deadbeef")

        auths = [each.kwargs["auth"].app_id for each in self.integration.call_args_list]
        installed = self.integration.return_value.get_repo_installation.call_args_list
        repos = self.github.get_repo.call_args_list
        created = self.repository.create_check_run.call_args_list
        assert check_id == 42, f"start returns the check run's id, not {check_id}"
        assert auths == ["1"], f"one app auth, as app 1: {auths}"
        assert installed == [(("acme", "layer"),)], f"the installation on acme/layer: {installed}"
        assert repos == [(("acme/layer",),)], f"the repository acme/layer: {repos}"
        assert created == [
            (
                (),
                {
                    "name": "a-different-check-name (zero-w)",
                    "head_sha": "deadbeef",
                    "status": "in_progress",
                },
            )
        ], f"one run, named for the type, on the commit, in progress: {created}"

    def test_a_leading_tilde_in_the_private_key_path_names_the_home_folder(self) -> None:
        """HOME is the test's `tmp_path`; the app signs with the key written there."""
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        pem = key.private_bytes(
            serialization.Encoding.PEM,
            serialization.PrivateFormat.PKCS8,
            serialization.NoEncryption(),
        )
        self.key.write_bytes(pem)
        tilde = check.Check("acme/layer", 1, "~/app.pem", "bench", "zero-w")

        tilde.start("deadbeef")

        (call,) = self.integration.call_args_list
        claims = jwt.decode(call.kwargs["auth"].token, key.public_key(), algorithms=["RS256"])
        assert claims["iss"] == "1", f"app 1 signs with ~/app.pem's key: {claims}"

    def test_complete_completes_the_check_run_it_names(self) -> None:
        """`complete` completes the check run it names with the verdict and the record."""
        self.check().complete(42, "success", "PASS", "boards/zero/records/run")

        fetched = self.repository.get_check_run.call_args_list
        edited = self.repository.get_check_run.return_value.edit.call_args_list
        assert fetched == [((42,),)], f"the check run 42 is fetched: {fetched}"
        assert edited == [
            (
                (),
                {
                    "status": "completed",
                    "conclusion": "success",
                    "output": {"title": "PASS", "summary": "boards/zero/records/run"},
                },
            )
        ], f"it is completed with the verdict and the record: {edited}"

    @pytest.mark.parametrize("conclusion", INVALID_CONCLUSIONS)
    def test_complete_raises_valueerror_on_an_invalid_conclusion_and_never_calls_github(self, conclusion: str) -> None:
        """`complete` raises `ValueError` on an invalid conclusion and never calls GitHub.

        Args:
            conclusion: A conclusion that is neither "success" nor "failure".
        """
        with pytest.raises(ValueError) as raised:
            self.check().complete(42, conclusion, "title", "summary")

        said = str(raised.value)
        calls = self.integration.call_args_list
        assert "success' or 'failure'" in said, f"it names the two conclusions: {said!r}"
        assert calls == [], f"GitHub is never reached: {calls}"

    @pytest.mark.parametrize(
        ("names", "posted"),
        [
            ([], False),
            (["bench (pi3)"], False),
            (["bench (zero-w)"], True),
            (["bench (pi3)", "bench (zero-w)"], True),
        ],
        ids=["none", "another type's", "this type's", "both"],
    )
    def test_posted_is_whether_the_types_check_run_is_on_the_commit(self, names: list[str], posted: bool) -> None:
        """`posted` is whether the type's check run is on the commit.

        Args:
            names: The names of the check runs on the commit.
            posted: Whether the type's check run is expected on the commit.
        """
        self.on_the_commit(*names)

        found = self.check().posted("deadbeef")

        commits = self.repository.get_commit.call_args_list
        assert found is posted, f"posted is {found} with check runs {names} on the commit"
        assert commits == [(("deadbeef",),)], f"the commit deadbeef is read: {commits}"


class TestTheMergeQueue(CheckCase):
    """README "Running it": the tick reads the head of GitHub's merge queue, as `check` asks for it.

    The installation is a real `Github` whose HTTP call returns a body the test gives, so
    PyGithub's own `graphql_query` runs.
    """

    @pytest.fixture(autouse=True)
    def _github(self, _key: None) -> None:
        """Answer PyGithub's HTTP call with the body the test gives.

        Args:
            _key: Orders this fixture after the private key is written.
        """
        self.sent = []

        def request(_: object, verb: str, url: str, input: object = None, **_kwargs: object) -> tuple[dict, Any]:
            """Record the request body and answer with the test's response.

            Args:
                verb: The HTTP verb.
                url: The request URL.
                input: The request body.
                **_kwargs: Ignored.

            Returns:
                An empty header dict and the test's response.
            """
            self.sent.append(input)
            return {}, self.response

        class Installation:
            """An installation whose `Github` is real."""

            def get_github_for_installation(self) -> Github:
                """A real `Github` with an unused token.

                Returns:
                    The `Github`.
                """
                return Github(auth=Auth.Token("unused"))

        class Integration:
            """An integration that finds the installation without a network."""

            def __init__(self, **_kwargs: object) -> None:
                """Accept the keyword arguments `GithubIntegration` takes.

                Args:
                    **_kwargs: Ignored.
                """

            def get_repo_installation(self, *_args: object) -> Installation:
                """The installation.

                Args:
                    *_args: Ignored.

                Returns:
                    The installation.
                """
                return Installation()

        self.monkeypatch.setattr(Requester, "requestJsonAndCheck", request)
        self.monkeypatch.setattr(check, "GithubIntegration", Integration)

    def answer(self, response: dict) -> None:
        """Make GitHub answer every request with `response` as its body.

        Args:
            response: The body.
        """
        self.response = response

    def test_merge_queue_parses_a_recorded_response_into_entries_in_githubs_order(self) -> None:
        """`merge_queue` parses a recorded response into entries in GitHub's order."""
        self.answer(json.loads((FIXTURES / "merge_queue_response.json").read_text()))

        entries = self.check().merge_queue()
        sent = self.sent

        assert entries == [
            {
                "pr": 327,
                "title": "chore(deps): lock file maintenance",
                "sha": "8d534d9120f0859443d92cfa05a88b02d1dc786e",
            },
            {
                "pr": 323,
                "title": "chore(deps): update example-layer digest to f071746",
                "sha": None,
            },
            {
                "pr": 325,
                "title": "chore(deps): update dependency astral-sh/uv to v0.13.8",
                "sha": None,
            },
        ], f"each entry's PR, title and built commit, in GitHub's order: {entries}"
        assert len(sent) == 1, f"one request is sent: {sent}"
        (request,) = sent
        assert request["variables"] == {"owner": "acme", "name": "layer"}, (
            f"it asks for acme/layer: {request['variables']}"
        )
        assert 'mergeQueue(branch: "main")' in request["query"], f"it asks for main's queue: {request['query']}"
        assert "entries(first: 50)" in request["query"], f"it asks for the first 50 entries: {request['query']}"

    def test_merge_queue_of_an_empty_queue_is_empty(self) -> None:
        """`merge_queue` of an empty queue is empty."""
        self.answer({"data": {"repository": {"mergeQueue": {"entries": {"nodes": []}}}}})

        entries = self.check().merge_queue()

        assert entries == [], f"an empty queue has no entries: {entries}"

    def test_merge_queue_of_a_repository_without_a_merge_queue_raises_naming_the_repository(
        self,
    ) -> None:
        """`merge_queue` of a repository without a merge queue raises `ValueError` naming it."""
        self.answer({"data": {"repository": {"mergeQueue": None}}})

        with pytest.raises(ValueError) as raised:
            self.check().merge_queue()

        said = str(raised.value)
        assert "acme/layer has no merge queue on main" in said, f"it names the repo: {said!r}"
