"""Check: a run's verdict as a GitHub check run, and the merge queue, as a GitHub App."""

from pathlib import Path

from github import Auth, GithubIntegration

_CONCLUSIONS = ("success", "failure", "cancelled")
_MERGE_QUEUE = """
query($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    mergeQueue(branch: "main") {
      entries(first: 50) {
        nodes {
          pullRequest { number title }
          headCommit {
            oid
            statusCheckRollup {
              contexts(first: 100) { nodes { __typename ... on CheckRun { name } } }
            }
          }
        }
      }
    }
  }
}
"""


class Check:
    """One check run per `start` and `complete`, the merge queue by `merge_queue`, as a GitHub App.

    The App is installed on one repository.

    Holds the repository's owner and name, split from "owner/name", the app's authentication
    and the check run's name; calls PyGithub's `GithubIntegration` and the objects it returns,
    never re-exposing them.
    """

    def __init__(self, repo, app_id, private_key, check):
        """Bind one Check to a repository, a GitHub App and the check run's name.

        Args:
            repo (str): The repository the verdict is posted against, as "owner/name".
            app_id (int): The GitHub App's id.
            private_key (str | os.PathLike): Path to the App's PEM-encoded private key; `~` is
                expanded.
            check (str): The check run's name, as the layer's ruleset lists it.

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
        self._check = check
        with Path(private_key).expanduser().open() as f:
            self._auth = Auth.AppAuth(app_id, f.read())

    @staticmethod
    def name_for(config, machine):
        """The check run's name for one machine type: `<[github] check> (<machine>)`.

        Args:
            config (wisebench.config.Config): The loaded configuration.
            machine (str): The board's `machine` tag.

        Returns:
            str | None: The name; None when the `[github]` table is absent.
        """
        return f"{config.github_check} ({machine})" if config.github_check else None

    @classmethod
    def for_machine(cls, config, machine):
        """A `Check` named for one machine type: `<[github] check> (<machine>)`.

        Args:
            config (wisebench.config.Config): The loaded configuration.
            machine (str): The board's `machine` tag.

        Raises:
            ValueError: As `__init__`, when the `[github]` table is absent.
        """
        name = cls.name_for(config, machine)
        return cls(config.github_repo, config.github_app_id, config.github_private_key, name)

    def _github(self):
        """The `Github` authenticated as the App's installation on the repository."""
        integration = GithubIntegration(auth=self._auth)
        installation = integration.get_repo_installation(self._owner, self._name)
        return installation.get_github_for_installation()

    def merge_queue(self):
        """Read the repository's merge queue for `main` from GitHub's GraphQL API.

        Authenticates as the App's installation on the repository, then reads the first 50
        entries.

        Returns:
            list[dict]: `{pr, title, sha, checks}` per entry, in GitHub's order; `sha` is the merge
            group's commit, None while GitHub has not built it; `checks` lists the names of the
            check runs on that commit, whatever their conclusion or whether they are in progress.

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
        return [
            {
                "pr": node["pullRequest"]["number"],
                "title": node["pullRequest"]["title"],
                "sha": node["headCommit"]["oid"] if node["headCommit"] else None,
                "checks": self._names(node["headCommit"]),
            }
            for node in queue["entries"]["nodes"]
        ]

    @staticmethod
    def _names(commit):
        """The names of the check runs a merge-group commit carries."""
        rollup = (commit or {}).get("statusCheckRollup") or {}
        contexts = rollup.get("contexts", {}).get("nodes", [])
        return [context["name"] for context in contexts if "name" in context]

    def start(self, sha):
        """Create one check run, in progress, on a commit.

        Args:
            sha (str): The commit's full sha the check run is posted against.

        Returns:
            int: The check run's id, for `complete`.

        Raises:
            github.GithubException: PyGithub's own call failed.
            jwt.exceptions.InvalidKeyError: the App's private key is malformed.
        """
        repository = self._github().get_repo(f"{self._owner}/{self._name}")
        return repository.create_check_run(name=self._check, head_sha=sha, status="in_progress").id

    def complete(self, check_id, conclusion, title, summary):
        """Complete a check run `start` created, with the verdict.

        Args:
            check_id (int): The id `start` returned.
            conclusion (str): "success", "failure" or "cancelled".
            title (str): The one-line verdict.
            summary (str): The run's record path under the clone, `boards/<name>/records/<stamp>`.

        Raises:
            ValueError: `conclusion` is not one of the three.
            github.GithubException: PyGithub's own call failed.
            jwt.exceptions.InvalidKeyError: the App's private key is malformed.
        """
        if conclusion not in _CONCLUSIONS:
            raise ValueError(f"conclusion must be one of {_CONCLUSIONS}, got {conclusion!r}")
        repository = self._github().get_repo(f"{self._owner}/{self._name}")
        repository.get_check_run(check_id).edit(
            status="completed", conclusion=conclusion, output={"title": title, "summary": summary}
        )
