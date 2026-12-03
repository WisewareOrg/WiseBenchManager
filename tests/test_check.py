"""`Check`: a check run per board type, started then completed, through PyGithub's app auth."""

import json
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import create_autospec

import pytest
from github import Auth, CheckRun, Commit, Github, GithubIntegration, Repository
from github.Installation import Installation
from github.Requester import Requester

from wisebench.lab import check

FIXTURES = Path(__file__).parent / "fixtures"


@pytest.fixture
def integration(monkeypatch):
    """Replace `GithubIntegration` in `check` with an autospec chain down to the repository.

    Every link takes the real signatures, so a test fails when PyGithub's change.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores the real class at teardown.

    Returns:
        types.SimpleNamespace: `cls`, the mocked `GithubIntegration`, and the mocked `github`
        and `repository` it leads to.
    """
    repository = create_autospec(Repository.Repository, instance=True)
    repository.create_check_run.return_value = create_autospec(CheckRun.CheckRun, instance=True)
    repository.get_check_run.return_value = create_autospec(CheckRun.CheckRun, instance=True)
    repository.get_commit.return_value = create_autospec(Commit.Commit, instance=True)
    github = create_autospec(Github, instance=True)
    github.get_repo.return_value = repository
    installation = create_autospec(Installation, instance=True)
    installation.get_github_for_installation.return_value = github
    cls = create_autospec(GithubIntegration)
    cls.return_value.get_repo_installation.return_value = installation
    monkeypatch.setattr(check, "GithubIntegration", cls)
    return SimpleNamespace(cls=cls, github=github, repository=repository)


@pytest.fixture
def private_key_path(tmp_path):
    path = tmp_path / "app.pem"
    path.write_text("not-a-real-key")
    return path


def test_init_raises_oserror_when_the_private_key_path_is_missing(tmp_path):
    with pytest.raises(OSError):
        check.Check("acme/layer", 1, tmp_path / "missing.pem", "bench", "m")


def test_init_expands_a_leading_tilde_in_the_private_key_path(tmp_path):
    (tmp_path / "app.pem").write_text("not-a-real-key")
    check.Check("acme/layer", 1, "~/app.pem", "bench", "m")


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
    repo, app_id, private_key, check_name, missing
):
    with pytest.raises(ValueError, match=f"\\[github\\] {missing} is required"):
        check.Check(repo, app_id, private_key, check_name, "m")


@pytest.mark.parametrize(
    ("repo", "match"),
    [
        ("acme-layer", "not enough values to unpack"),
        ("acme/layer/extra", "too many values to unpack"),
    ],
)
def test_init_raises_valueerror_when_repo_is_not_owner_slash_name(private_key_path, repo, match):
    with pytest.raises(ValueError, match=match):
        check.Check(repo, 1, private_key_path, "bench", "m")


def test_start_creates_the_types_check_run_in_progress_and_returns_its_id(
    integration, private_key_path
):
    integration.repository.create_check_run.return_value.id = 42
    one = check.Check("acme/layer", 1, private_key_path, "a-different-check-name", "zero-w")

    check_id = one.start("deadbeef")

    assert check_id == 42, f"start returns the check run's id, not {check_id}"
    integration.cls.assert_called_once()
    assert integration.cls.call_args.kwargs["auth"].app_id == "1"
    integration.cls.return_value.get_repo_installation.assert_called_once_with("acme", "layer")
    integration.github.get_repo.assert_called_once_with("acme/layer")
    integration.repository.create_check_run.assert_called_once_with(
        name="a-different-check-name (zero-w)", head_sha="deadbeef", status="in_progress"
    )


def test_complete_completes_the_check_run_it_names(integration, private_key_path):
    one = check.Check("acme/layer", 1, private_key_path, "bench", "zero-w")

    one.complete(42, "success", "PASS", "boards/zero/records/run")

    integration.repository.get_check_run.assert_called_once_with(42)
    integration.repository.get_check_run.return_value.edit.assert_called_once_with(
        status="completed",
        conclusion="success",
        output={"title": "PASS", "summary": "boards/zero/records/run"},
    )


@pytest.mark.parametrize("conclusion", ["pending", "neutral", "skipped", "cancelled"])
def test_complete_raises_valueerror_on_an_invalid_conclusion(
    integration, private_key_path, conclusion
):
    one = check.Check("acme/layer", 1, private_key_path, "bench", "zero-w")
    with pytest.raises(ValueError, match="success' or 'failure'"):
        one.complete(42, conclusion, "title", "summary")


@pytest.mark.parametrize("conclusion", ["pending", "neutral", "skipped", "cancelled"])
def test_complete_never_calls_github_integration_on_an_invalid_conclusion(
    monkeypatch, private_key_path, conclusion
):
    def boom(*args, **kwargs):
        raise AssertionError("GithubIntegration must not be constructed")

    monkeypatch.setattr(check, "GithubIntegration", boom)
    one = check.Check("acme/layer", 1, private_key_path, "bench", "zero-w")
    with pytest.raises(ValueError):
        one.complete(42, conclusion, "title", "summary")


class CheckRuns(list):
    """Check runs as PyGithub pages them: iterable, with a `totalCount`."""

    @property
    def totalCount(self):  # noqa: N802 - PyGithub's spelling
        return len(self)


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
def test_posted_is_whether_the_types_check_run_is_on_the_commit(
    integration, private_key_path, names, posted
):
    commit = integration.repository.get_commit.return_value
    commit.get_check_runs.side_effect = lambda check_name=None, **kwargs: CheckRuns(
        SimpleNamespace(name=name) for name in names if check_name in (None, name)
    )
    one = check.Check("acme/layer", 1, private_key_path, "bench", "zero-w")

    found = one.posted("deadbeef")

    assert found is posted, f"posted is {found} with check runs {names} on the commit"
    integration.repository.get_commit.assert_called_once_with("deadbeef")


def _serve(monkeypatch, response):
    """Make the check's installation a real `Github` whose HTTP call returns `response` as the body.

    Only `Requester.requestJsonAndCheck` is replaced, so PyGithub's own `graphql_query` runs.

    Returns:
        list[dict]: The input (query and variables) of each request, in order.
    """
    sent = []

    def request(self, verb, url, parameters=None, headers=None, input=None, **kwargs):
        sent.append(input)
        return {}, response

    class Installation:
        def get_github_for_installation(self):
            return Github(auth=Auth.Token("unused"))

    class Integration:
        def __init__(self, *, auth):
            pass

        def get_repo_installation(self, owner, name):
            return Installation()

    monkeypatch.setattr(Requester, "requestJsonAndCheck", request)
    monkeypatch.setattr(check, "GithubIntegration", Integration)
    return sent


def test_merge_queue_parses_a_recorded_response_into_entries_in_githubs_order(
    monkeypatch, private_key_path
):
    sent = _serve(monkeypatch, json.loads((FIXTURES / "merge_queue_response.json").read_text()))

    entries = check.Check("acme/layer", 1, private_key_path, "bench", "m").merge_queue()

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
    ]
    (request,) = sent
    assert request["variables"] == {"owner": "acme", "name": "layer"}
    assert 'mergeQueue(branch: "main")' in request["query"]
    assert "entries(first: 50)" in request["query"]


def test_merge_queue_of_an_empty_queue_is_empty(monkeypatch, private_key_path):
    nodes = {"entries": {"nodes": []}}
    _serve(monkeypatch, {"data": {"repository": {"mergeQueue": nodes}}})
    assert check.Check("acme/layer", 1, private_key_path, "bench", "m").merge_queue() == []


def test_merge_queue_of_a_repository_without_a_merge_queue_raises_naming_the_repository(
    monkeypatch, private_key_path
):
    _serve(monkeypatch, {"data": {"repository": {"mergeQueue": None}}})
    with pytest.raises(ValueError, match="acme/layer has no merge queue on main"):
        check.Check("acme/layer", 1, private_key_path, "bench", "m").merge_queue()
