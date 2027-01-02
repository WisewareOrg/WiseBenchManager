# Checks

What runs on a change, what it enforces, and how to run it here. The rules behind the checks are in the organization's
[software development plan](https://github.com/WisewareOrg/.github/blob/main/PROCESS.md), and what each tier of tests covers is in
[`TESTING.md`](TESTING.md).

| Job | Workflow | Runs on | Enforces |
|---|---|---|---|
| `wise-ci` | [`wise-ci.yml`](../.github/workflows/wise-ci.yml) | Every pull request, `main`, the merge queue, and weekly | The checks below |
| `codeql` | the same | the same | CodeQL finds nothing wrong in the Go, TypeScript and Python code and in the workflows |
| `pages` | [`souschef-pages.yml`](../.github/workflows/souschef-pages.yml) | Every pull request, `main` and the merge queue | The system tests: the built pages on the built server, in a browser |

Every job has to pass on a change before it can be merged into `main`.

## The checks of `wise-ci`

They are the organization's, in [`WisewareOrg/wise-ci`](https://github.com/WisewareOrg/wise-ci/tree/main/wise_ci), where each has a
README with all that it holds. `pyproject.toml` pins their version, and `wise-ci.toml` has what this repository sets.

| Check | What it enforces here |
|---|---|
| `go` | The Go standard, no known vulnerability in a dependency, and the server's tests reach every statement |
| `typescript` | The TypeScript standard, no known vulnerability in a dependency, and the tests of the pages reach all of their code |
| `python`, `shell` | The standards of these languages, for the few files there are |
| `reqs` | Each requirement is reviewed, and each verification item that is active has its test |
| `docs_index` | Every document has its row in [`README.md`](README.md) |
| `secret_scan` | No commit holds a credential |
| `workflow_audit` | The workflows are sound and safe |
| `eol` | No file has Windows line ends |
| `branch`, `pr_title` | The names of the branch and the pull request, and the ticket behind them |
| `repo_floor` | The settings of the repository on GitHub are at least the organization's |
| `adrs`, `arch`, `cpp` | The standards for decision records, for an architecture model and for C and C++, where the repository holds any |

## Running them here

`mise install` brings the tools. The server's tests need a PostgreSQL in `TEST_DB_URL`, for which the README, §
[Develop](../README.md#develop), has the command, and Docker.

```
uv run --locked wise-ci              # every check
uv run --locked wise-ci go reqs      # only these
npm --prefix frontend run test:system   # the job `pages`; DB_URL names an empty database
```

`branch`, `pr_title` and `repo_floor` judge only on GitHub. An untracked file fails several of the checks, as they cannot read it.
