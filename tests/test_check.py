"""`Check`: the merge queue, and a check run posted in progress then completed, as a GitHub App."""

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


def _serve(monkeypatch, response=None, answer=None):
    """Make the check's installation a real `Github` whose HTTP calls are answered in memory.

    Only `Requester.requestJsonAndCheck` is replaced, so PyGithub's own calls run.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores both at teardown.
        response (dict | None): The body of every answer.
        answer (callable | None): `answer(verb, url, input)` returns the body of one answer.

    Returns:
        list[dict]: Each request as `{verb, url, input}`, in order.
    """
    sent = []

    def request(self, verb, url, parameters=None, headers=None, input=None, **kwargs):
        sent.append({"verb": verb, "url": url, "input": input})
        return {}, answer(verb, url, input) if answer else response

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
            "checks": [],
        },
        {
            "pr": 323,
            "title": "chore(deps): update example-layer digest to f071746",
            "sha": None,
            "checks": [],
        },
        {
            "pr": 325,
            "title": "chore(deps): update dependency astral-sh/uv to v0.13.8",
            "sha": None,
            "checks": [],
        },
    ]
    (request,) = sent
    assert request["input"]["variables"] == {"owner": "acme", "name": "layer"}
    assert 'mergeQueue(branch: "main")' in request["input"]["query"]
    assert "entries(first: 50)" in request["input"]["query"]


def _entry(number, sha, checks):
    rollup = {"contexts": {"nodes": checks}} if checks is not None else None
    return {
        "pullRequest": {"number": number, "title": f"PR {number}"},
        "headCommit": {"oid": sha, "statusCheckRollup": rollup},
    }


def test_merge_queue_lists_every_entry_with_the_names_of_the_check_runs_on_its_commit(
    monkeypatch, private_key_path
):
    other = {"__typename": "CheckRun", "name": "bench (raspberrypi3)"}
    mine = {"__typename": "CheckRun", "name": "bench (raspberrypi0-wifi)"}
    nodes = [
        _entry(1, "a1", [other]),
        _entry(2, "b2", [mine, other]),
        _entry(3, "c3", [{"__typename": "StatusContext"}, other]),
        _entry(4, "d4", None),
    ]
    _serve(monkeypatch, {"data": {"repository": {"mergeQueue": {"entries": {"nodes": nodes}}}}})

    entries = check.Check("acme/layer", 1, private_key_path, "bench").merge_queue()

    assert [(e["pr"], e["checks"]) for e in entries] == [
        (1, ["bench (raspberrypi3)"]),
        (2, ["bench (raspberrypi0-wifi)", "bench (raspberrypi3)"]),
        (3, ["bench (raspberrypi3)"]),
        (4, []),
    ]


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


def _check_runs(monkeypatch, created=4242):
    """Serve GitHub's check-run endpoints: a created run has id `created`; returns the requests."""

    def answer(verb, url, input):
        if verb == "POST" and url.endswith("/check-runs"):
            return {"id": created, "name": input["name"], "head_sha": input["head_sha"]}
        if url.endswith(f"/check-runs/{created}"):
            return {"id": created, "name": "bench", "head_sha": "deadbeef"}
        return {"full_name": "acme/layer", "name": "layer", "owner": {"login": "acme"}}

    return _serve(monkeypatch, answer=answer)


def _writes(sent):
    return [r for r in sent if r["verb"] in ("POST", "PATCH")]


def test_start_creates_the_check_run_in_progress_and_returns_its_id(monkeypatch, private_key_path):
    sent = _check_runs(monkeypatch)

    one = check.Check("acme/layer", 1, private_key_path, "bench (raspberrypi3)").start("deadbeef")

    assert one == 4242
    (write,) = _writes(sent)
    assert (write["verb"], write["url"]) == ("POST", "/repos/acme/layer/check-runs")
    assert write["input"]["name"] == "bench (raspberrypi3)"
    assert write["input"]["head_sha"] == "deadbeef"
    assert write["input"]["status"] == "in_progress"
    assert "conclusion" not in write["input"]


@pytest.mark.parametrize("conclusion", ["success", "failure", "cancelled"])
def test_complete_finishes_the_check_run_with_the_verdict(
    monkeypatch, private_key_path, conclusion
):
    sent = _check_runs(monkeypatch)

    check.Check("acme/layer", 1, private_key_path, "bench").complete(
        4242, conclusion, "the title", "records/run"
    )

    (write,) = _writes(sent)
    assert (write["verb"], write["url"]) == ("PATCH", "/repos/acme/layer/check-runs/4242")
    assert write["input"]["status"] == "completed"
    assert write["input"]["conclusion"] == conclusion
    assert write["input"]["output"]["title"] == "the title"
    assert write["input"]["output"]["summary"] == "records/run"


@pytest.mark.parametrize("conclusion", ["pending", "neutral"])
def test_complete_raises_valueerror_on_a_conclusion_it_does_not_post_and_posts_nothing(
    monkeypatch, private_key_path, conclusion
):
    sent = _check_runs(monkeypatch)

    with pytest.raises(ValueError):
        check.Check("acme/layer", 1, private_key_path, "bench").complete(
            4242, conclusion, "title", "summary"
        )

    assert _writes(sent) == []


def test_post_is_gone(private_key_path):
    assert not hasattr(check.Check, "post")
