"""`Check.post`: one completed check run through PyGithub's app authentication."""

import json
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import create_autospec

import pytest
from github import Auth, Github, GithubIntegration, Repository
from github.Installation import Installation
from github.Requester import Requester

from wisebench import check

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
        check.Check("acme/layer", 1, tmp_path / "missing.pem", "bench")


def test_init_expands_a_leading_tilde_in_the_private_key_path(tmp_path):
    (tmp_path / "app.pem").write_text("not-a-real-key")
    check.Check("acme/layer", 1, "~/app.pem", "bench")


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
        check.Check(repo, app_id, private_key, check_name)


@pytest.mark.parametrize(
    ("repo", "match"),
    [
        ("acme-layer", "not enough values to unpack"),
        ("acme/layer/extra", "too many values to unpack"),
    ],
)
def test_init_raises_valueerror_when_repo_is_not_owner_slash_name(private_key_path, repo, match):
    with pytest.raises(ValueError, match=match):
        check.Check(repo, 1, private_key_path, "bench")


def test_post_creates_one_completed_check_run(integration, private_key_path):
    one = check.Check("acme/layer", 1, private_key_path, "a-different-check-name")
    one.post("deadbeef", "success", "PASS", "records/run")

    integration.cls.assert_called_once()
    assert integration.cls.call_args.kwargs["auth"].app_id == "1"
    integration.cls.return_value.get_repo_installation.assert_called_once_with("acme", "layer")
    integration.github.get_repo.assert_called_once_with("acme/layer")
    integration.repository.create_check_run.assert_called_once_with(
        name="a-different-check-name",
        head_sha="deadbeef",
        status="completed",
        conclusion="success",
        output={"title": "PASS", "summary": "records/run"},
    )


@pytest.mark.parametrize("conclusion", ["pending", "neutral", "skipped"])
def test_post_raises_valueerror_on_an_invalid_conclusion(integration, private_key_path, conclusion):
    one = check.Check("acme/layer", 1, private_key_path, "bench")
    with pytest.raises(ValueError, match="success' or 'failure'"):
        one.post("deadbeef", conclusion, "title", "summary")


@pytest.mark.parametrize("conclusion", ["pending", "neutral", "skipped"])
def test_post_never_calls_github_integration_on_an_invalid_conclusion(
    monkeypatch, private_key_path, conclusion
):
    def boom(*args, **kwargs):
        raise AssertionError("GithubIntegration must not be constructed")

    monkeypatch.setattr(check, "GithubIntegration", boom)
    one = check.Check("acme/layer", 1, private_key_path, "bench")
    with pytest.raises(ValueError):
        one.post("deadbeef", conclusion, "title", "summary")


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

    entries = check.Check("acme/layer", 1, private_key_path, "bench").merge_queue()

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


def _entry(number, sha, checks):
    rollup = {"contexts": {"nodes": checks}} if checks is not None else None
    return {
        "pullRequest": {"number": number, "title": f"PR {number}"},
        "headCommit": {"oid": sha, "statusCheckRollup": rollup},
    }


def test_merge_queue_skips_an_entry_that_already_carries_its_check_whatever_its_state(
    monkeypatch, private_key_path
):
    other = {"__typename": "CheckRun", "name": "bench (raspberrypi3)"}
    mine = {"__typename": "CheckRun", "name": "bench (raspberrypi0-wifi)"}
    nodes = [
        _entry(1, "a1", [other]),
        _entry(2, "b2", [mine]),
        _entry(3, "c3", [{"__typename": "StatusContext"}, other]),
        _entry(4, "d4", None),
    ]
    _serve(monkeypatch, {"data": {"repository": {"mergeQueue": {"entries": {"nodes": nodes}}}}})

    queue = check.Check("acme/layer", 1, private_key_path, "bench (raspberrypi0-wifi)")
    assert [entry["pr"] for entry in queue.merge_queue()] == [1, 3, 4]


def test_merge_queue_of_an_empty_queue_is_empty(monkeypatch, private_key_path):
    nodes = {"entries": {"nodes": []}}
    _serve(monkeypatch, {"data": {"repository": {"mergeQueue": nodes}}})
    assert check.Check("acme/layer", 1, private_key_path, "bench").merge_queue() == []


def test_merge_queue_of_a_repository_without_a_merge_queue_raises_naming_the_repository(
    monkeypatch, private_key_path
):
    _serve(monkeypatch, {"data": {"repository": {"mergeQueue": None}}})
    with pytest.raises(ValueError, match="acme/layer has no merge queue on main"):
        check.Check("acme/layer", 1, private_key_path, "bench").merge_queue()
