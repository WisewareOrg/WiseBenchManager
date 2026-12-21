"""`Check`: a check run per board type, started then completed, through PyGithub's app auth."""

import json
from types import SimpleNamespace
from unittest.mock import create_autospec

import jwt
import pytest
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from github import Auth, CheckRun, Commit, Github, GithubIntegration, Repository
from github.Installation import Installation
from github.Requester import Requester
from helpers import FIXTURES

from wisebench.lab import check

INVALID_CONCLUSIONS = ["pending", "neutral", "skipped", "cancelled"]


class CheckRuns(list):
    """Check runs as PyGithub pages them: iterable, with a `totalCount`."""

    @property
    def totalCount(self):  # noqa: N802 - PyGithub's spelling
        """How many check runs the page holds."""
        return len(self)


class CheckCase:
    """A private key file outside any tree, as `[github] private_key` names one."""

    @pytest.fixture(autouse=True)
    def _key(self, monkeypatch, tmp_path):
        self.monkeypatch = monkeypatch
        self.key = tmp_path / "app.pem"
        self.key.write_text("not-a-real-key")

    def check(self, name="bench", machine="zero-w"):
        """The `Check` of `machine`'s type, named `name`, of the repository acme/layer."""
        return check.Check("acme/layer", 1, self.key, name, machine)


class TestTheCheckSettings(CheckCase):
    """README "Setting the GitHub App up": `[github]`'s repo, app id, key and check name."""

    def test_init_raises_oserror_when_the_private_key_path_is_missing(self):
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
        self, repo, app_id, private_key, check_name, missing
    ):
        with pytest.raises(ValueError) as raised:
            check.Check(repo, app_id, private_key, check_name, "m")

        said = str(raised.value)
        assert f"[github] {missing} is required" in said, f"it names {missing}: {said!r}"

    @pytest.mark.parametrize(
        ("repo", "says"),
        [
            ("acme-layer", "not enough values to unpack"),
            ("acme/layer/extra", "too many values to unpack"),
        ],
    )
    def test_init_raises_valueerror_when_repo_is_not_owner_slash_name(self, repo, says):
        with pytest.raises(ValueError) as raised:
            check.Check(repo, 1, self.key, "bench", "m")

        said = str(raised.value)
        assert says in said, f"{repo!r} is not owner/name: {said!r}"


class TestACheckRun(CheckCase):
    """README "The job": a CI job completes the check run its tick started.

    `GithubIntegration` is an autospec chain down to the repository, so every call takes
    PyGithub's real signatures.
    """

    @pytest.fixture(autouse=True)
    def _github(self, _key):
        self.repository = create_autospec(Repository.Repository, instance=True)
        self.repository.create_check_run.return_value = create_autospec(
            CheckRun.CheckRun, instance=True
        )
        self.repository.get_check_run.return_value = create_autospec(
            CheckRun.CheckRun, instance=True
        )
        self.repository.get_commit.return_value = create_autospec(Commit.Commit, instance=True)
        self.github = create_autospec(Github, instance=True)
        self.github.get_repo.return_value = self.repository
        installation = create_autospec(Installation, instance=True)
        installation.get_github_for_installation.return_value = self.github
        self.integration = create_autospec(GithubIntegration)
        self.integration.return_value.get_repo_installation.return_value = installation
        self.monkeypatch.setattr(check, "GithubIntegration", self.integration)

    def on_the_commit(self, *names):
        """Make the commit carry check runs of these names, as GitHub filters them by name."""
        commit = self.repository.get_commit.return_value
        commit.get_check_runs.side_effect = lambda check_name=None, **kwargs: CheckRuns(
            SimpleNamespace(name=name) for name in names if check_name in (None, name)
        )

    def test_start_creates_the_types_check_run_in_progress_and_returns_its_id(self):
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

    def test_a_leading_tilde_in_the_private_key_path_names_the_home_folder(self):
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

    def test_complete_completes_the_check_run_it_names(self):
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
    def test_complete_raises_valueerror_on_an_invalid_conclusion_and_never_calls_github(
        self, conclusion
    ):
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
    def test_posted_is_whether_the_types_check_run_is_on_the_commit(self, names, posted):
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
    def _github(self, _key):
        self.sent = []

        def request(_, verb, url, input=None, **_kwargs):
            self.sent.append(input)
            return {}, self.response

        class Installation:
            def get_github_for_installation(self):
                return Github(auth=Auth.Token("unused"))

        class Integration:
            def __init__(self, **_kwargs):
                pass

            def get_repo_installation(self, *_args):
                return Installation()

        self.monkeypatch.setattr(Requester, "requestJsonAndCheck", request)
        self.monkeypatch.setattr(check, "GithubIntegration", Integration)

    def answer(self, response):
        """Make GitHub answer every request with `response` as its body."""
        self.response = response

    def test_merge_queue_parses_a_recorded_response_into_entries_in_githubs_order(self):
        self.answer(json.loads((FIXTURES / "merge_queue_response.json").read_text()))

        entries = self.check().merge_queue()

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
        assert len(self.sent) == 1, f"one request is sent: {self.sent}"
        (request,) = self.sent
        assert request["variables"] == {"owner": "acme", "name": "layer"}, (
            f"it asks for acme/layer: {request['variables']}"
        )
        assert 'mergeQueue(branch: "main")' in request["query"], (
            f"it asks for main's queue: {request['query']}"
        )
        assert "entries(first: 50)" in request["query"], (
            f"it asks for the first 50 entries: {request['query']}"
        )

    def test_merge_queue_of_an_empty_queue_is_empty(self):
        self.answer({"data": {"repository": {"mergeQueue": {"entries": {"nodes": []}}}}})

        entries = self.check().merge_queue()

        assert entries == [], f"an empty queue has no entries: {entries}"

    def test_merge_queue_of_a_repository_without_a_merge_queue_raises_naming_the_repository(
        self,
    ):
        self.answer({"data": {"repository": {"mergeQueue": None}}})

        with pytest.raises(ValueError) as raised:
            self.check().merge_queue()

        said = str(raised.value)
        assert "acme/layer has no merge queue on main" in said, f"it names the repo: {said!r}"
