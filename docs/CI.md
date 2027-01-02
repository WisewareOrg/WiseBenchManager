# Checks

What runs on a change, what it enforces, and how to run it here. The rules behind the checks are in the organization's
[software development plan](https://github.com/WisewareOrg/.github/blob/main/PROCESS.md), and what each tier of tests covers is in
[`TESTING.md`](TESTING.md).

| Job | Workflow | Runs on | Enforces |
|---|---|---|---|
| `wise-ci` | [`wise-ci.yml`](../.github/workflows/wise-ci.yml) | Every pull request, `main`, the merge queue, and weekly | The checks below |
| `codeql-matrix`, `codeql-analysis`, `codeql` | the same | the same | CodeQL finds nothing wrong: the first names the languages, the second analyses each, and the third uploads the result |
| `pages` | [`souschef-pages.yml`](../.github/workflows/souschef-pages.yml) | Every pull request, `main` and the merge queue | The system tests: the built pages on the built server, in a browser |

Every job has to pass on a change before it can be merged into `main`.

## The checks of `wise-ci`

They are the organization's, in [`WisewareOrg/wise-ci`](https://github.com/WisewareOrg/wise-ci/tree/main/wise_ci), where the README of each
says what it enforces. `pyproject.toml` pins their version, and `wise-ci.toml` has what this repository sets: which code is test
code though its path does not say so, and which tests are the system tests. `branch`, `pr_title` and `repo_floor` judge only on GitHub.

## Running them here

`mise install` brings the tools. The server's tests need a PostgreSQL in `TEST_DB_URL`, for which the README, §
[Test it](../README.md#test-it), has the command.

```
uv run --locked wise-ci              # every check
uv run --locked wise-ci go reqs      # only these
```

The job `pages` runs the system tests, for which the README, § [Test it](../README.md#test-it), has the command. An untracked file fails several of the checks, as they cannot read it.
