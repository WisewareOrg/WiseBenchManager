"""Check: a board type's check run on a commit and the merge queue, as a GitHub App."""

import os
from pathlib import Path
from typing import Any

from github import Auth, Github, GithubIntegration
from github.Repository import Repository

_CONCLUSIONS = ("success", "failure")
_MERGE_QUEUE = """
query($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    mergeQueue(branch: "main") {
      entries(first: 50) {
        nodes {
          pullRequest { number title }
          headCommit { oid }
        }
      }
    }
  }
}
"""


class Check:
    """One board type's check run (`posted`, `start`, `complete`) and the merge queue, as an App.

    The App is installed on one repository.

    Holds the repository's owner and name, split from "owner/name", the app's authentication
    and the check run's name, `<check> (<machine>)`; calls PyGithub's `GithubIntegration` and the
    objects it returns, never re-exposing them.
    """

    def __init__(
        self,
        repo: str | None,
        app_id: int | None,
        private_key: str | os.PathLike[str] | None,
        check: str | None,
        machine: str,
    ) -> None:
        """Bind one Check to a repository, a GitHub App and the check run's name.

        A `private_key` that could not be read raises `OSError`, and empty contents of it raise
        `AssertionError`.

        Args:
            repo: The repository the verdict is posted against, as "owner/name".
            app_id: The GitHub App's id.
            private_key: Path to the App's PEM-encoded private key; `~` is
                expanded.
            check: The check run's base name, as the layer's ruleset lists it.
            machine: The board type's `machine=` tag; the check run is `<check> (<machine>)`.

        Raises:
            ValueError: `repo`, `app_id`, `private_key` or `check` is `None` (the `[github]`
                table was absent from the settings file), or `repo` is not exactly one
                "/"-separated owner and name.
        """
        if repo is None:
            raise ValueError("[github] repo is required")
        if app_id is None:
            raise ValueError("[github] app_id is required")
        if private_key is None:
            raise ValueError("[github] private_key is required")
        if check is None:
            raise ValueError("[github] check is required")
        self._owner, self._name = repo.split("/")
        self._check = f"{check} ({machine})"
        with Path(private_key).expanduser().open() as f:
            self._auth = Auth.AppAuth(app_id, f.read())

    def _github(self) -> Github:
        """The `Github` authenticated as the App's installation on the repository.

        Returns:
            The App's installation client.
        """
        integration = GithubIntegration(auth=self._auth)
        installation = integration.get_repo_installation(self._owner, self._name)
        return installation.get_github_for_installation()

    def _repo(self) -> Repository:
        """The repository, as the App's installation sees it.

        Returns:
            The repository.
        """
        return self._github().get_repo(f"{self._owner}/{self._name}")

    def merge_queue(self) -> list[dict[str, Any]]:
        """Read the repository's merge queue for `main` from GitHub's GraphQL API.

        Authenticates as the App's installation on the repository, then reads the first 50
        entries. PyGithub's own failed call raises `github.GithubException`, and a malformed private
        key of the App raises `jwt.exceptions.InvalidKeyError`.

        Returns:
            `{pr, title, sha}` per entry, in GitHub's order; `sha` is the merge
            group's commit, None while GitHub has not built it.

        Raises:
            ValueError: The repository has no merge queue on `main`.
        """
        _, data = self._github().requester.graphql_query(_MERGE_QUEUE, {"owner": self._owner, "name": self._name})
        queue = data["data"]["repository"]["mergeQueue"]
        if queue is None:
            raise ValueError(f"{self._owner}/{self._name} has no merge queue on main")
        nodes = queue["entries"]["nodes"]
        return [
            {
                "pr": node["pullRequest"]["number"],
                "title": node["pullRequest"]["title"],
                "sha": node["headCommit"]["oid"] if node["headCommit"] else None,
            }
            for node in nodes
        ]

    def posted(self, sha: str) -> bool:
        """Whether this board type's check run is on a commit, in progress or completed.

        PyGithub's own failed call raises `github.GithubException`, and a malformed private key of
        the App raises `jwt.exceptions.InvalidKeyError`.

        Args:
            sha: The commit's full sha.

        Returns:
            True if a check run of this type's name exists on `sha`, with any conclusion.
        """
        commit = self._repo().get_commit(sha)
        return commit.get_check_runs(check_name=self._check).totalCount > 0

    def start(self, sha: str) -> int:
        """Create this board type's check run on a commit, in progress.

        PyGithub's own failed call raises `github.GithubException`, and a malformed private key of
        the App raises `jwt.exceptions.InvalidKeyError`.

        Args:
            sha: The commit's full sha the check run is created against.

        Returns:
            The check run's id, for `complete`.
        """
        run = self._repo().create_check_run(name=self._check, head_sha=sha, status="in_progress")
        return run.id

    def complete(self, check_id: int, conclusion: str, title: str, summary: str) -> None:
        """Complete a check run `start` created.

        PyGithub's own failed call raises `github.GithubException`, and a malformed private key of
        the App raises `jwt.exceptions.InvalidKeyError`.

        Args:
            check_id: The id `start` returned.
            conclusion: "success" or "failure".
            title: The one-line verdict.
            summary: The run's record path under the state folder,
                `boards/<board>/records/<stamp>`.

        Raises:
            ValueError: `conclusion` is neither "success" nor "failure"; nothing is called.
        """
        if conclusion not in _CONCLUSIONS:
            raise ValueError(f"conclusion must be 'success' or 'failure', got {conclusion!r}")
        self._repo().get_check_run(check_id).edit(
            status="completed", conclusion=conclusion, output={"title": title, "summary": summary}
        )
