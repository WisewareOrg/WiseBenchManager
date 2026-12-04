"""Check: a board type's check run on a commit and the merge queue, as a GitHub App."""

from pathlib import Path

from github import Auth, GithubIntegration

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

    def __init__(self, repo, app_id, private_key, check, machine):
        """Bind one Check to a repository, a GitHub App and the check run's name.

        Args:
            repo (str): The repository the verdict is posted against, as "owner/name".
            app_id (int): The GitHub App's id.
            private_key (str | os.PathLike): Path to the App's PEM-encoded private key; `~` is
                expanded.
            check (str): The check run's base name, as the layer's ruleset lists it.
            machine (str): The board type's `machine=` tag; the check run is `<check> (<machine>)`.

        Raises:
            ValueError: `repo`, `app_id`, `private_key` or `check` is `None` (the `[github]`
                table was absent from the settings file), or `repo` is not exactly one
                "/"-separated owner and name.
            OSError: `private_key` could not be read.
            AssertionError: `private_key`'s contents are empty.
        """
        for name, value in (
            ("repo", repo),
            ("app_id", app_id),
            ("private_key", private_key),
            ("check", check),
        ):
            if value is None:
                raise ValueError(f"[github] {name} is required")
        self._owner, self._name = repo.split("/")
        self._check = f"{check} ({machine})"
        with Path(private_key).expanduser().open() as f:
            self._auth = Auth.AppAuth(app_id, f.read())

    def _github(self):
        """The `Github` authenticated as the App's installation on the repository."""
        integration = GithubIntegration(auth=self._auth)
        installation = integration.get_repo_installation(self._owner, self._name)
        return installation.get_github_for_installation()

    def _repo(self):
        """The repository, as the App's installation sees it."""
        return self._github().get_repo(f"{self._owner}/{self._name}")

    def merge_queue(self):
        """Read the repository's merge queue for `main` from GitHub's GraphQL API.

        Authenticates as the App's installation on the repository, then reads the first 50
        entries.

        Returns:
            list[dict]: `{pr, title, sha}` per entry, in GitHub's order; `sha` is the merge
            group's commit, None while GitHub has not built it.

        Raises:
            ValueError: The repository has no merge queue on `main`.
            github.GithubException: PyGithub's own call failed.
            jwt.exceptions.InvalidKeyError: the App's private key is malformed.
        """
        _, data = self._github().requester.graphql_query(
            _MERGE_QUEUE, {"owner": self._owner, "name": self._name}
        )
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

    def posted(self, sha):
        """Whether this board type's check run is on a commit, in progress or completed.

        Args:
            sha (str): The commit's full sha.

        Returns:
            bool: True if a check run of this type's name exists on `sha`, with any conclusion.

        Raises:
            github.GithubException: PyGithub's own call failed.
            jwt.exceptions.InvalidKeyError: the App's private key is malformed.
        """
        commit = self._repo().get_commit(sha)
        return commit.get_check_runs(check_name=self._check).totalCount > 0

    def start(self, sha):
        """Create this board type's check run on a commit, in progress.

        Args:
            sha (str): The commit's full sha the check run is created against.

        Returns:
            int: The check run's id, for `complete`.

        Raises:
            github.GithubException: PyGithub's own call failed.
            jwt.exceptions.InvalidKeyError: the App's private key is malformed.
        """
        run = self._repo().create_check_run(name=self._check, head_sha=sha, status="in_progress")
        return run.id

    def complete(self, check_id, conclusion, title, summary):
        """Complete a check run `start` created.

        Args:
            check_id (int): The id `start` returned.
            conclusion (str): "success" or "failure".
            title (str): The one-line verdict.
            summary (str): The run's record path under the state folder,
                `boards/<board>/records/<stamp>`.

        Raises:
            ValueError: `conclusion` is neither "success" nor "failure"; nothing is called.
            github.GithubException: PyGithub's own call failed.
            jwt.exceptions.InvalidKeyError: the App's private key is malformed.
        """
        if conclusion not in _CONCLUSIONS:
            raise ValueError(f"conclusion must be 'success' or 'failure', got {conclusion!r}")
        self._repo().get_check_run(check_id).edit(
            status="completed", conclusion=conclusion, output={"title": title, "summary": summary}
        )
