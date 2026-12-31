# Requirements

What Souschef has to do for the people who use it, and how each part of that is checked. Souschef brings a
product's builds, test runs and their files together, so that its state can be judged from one place.

The tree has three levels, each item traced to the one above it, as the organization's
[software development plan](https://github.com/WisewareOrg/.github/blob/main/PROCESS.md) states:

| Folder | Prefix | Holds |
|---|---|---|
| `sys/` | `SYS` | The needs: what a person wants of Souschef |
| `srs/` | `SRS` | The requirements: one thing Souschef shall do so that a need is met |
| `tst/` | `TST` | The verification items: a test case each, with what is given, what is done and what is expected |

An item says what is wanted, never how Souschef provides it. Its `rationale` says why it exists. Its
`verification-justification` says what its check settles and what it leaves unproven.

## Words the items use

| Word | Meaning |
|---|---|
| CI server | The server that starts the builds and tests and keeps what they leave |
| Project | A product's source with its pipeline on the CI server; one that builds with Yocto, as Souschef serves no other for now |
| Run | One run of a project's pipeline on the CI server; it can hold builds, test runs or both |
| Build | The part of a run that makes an image or another product |
| Step of a build | A piece of work that the build itself reports with its own start and end |
| Test run | The part of a run that carries out one set of tests |
| Recorded run | A run that the CI server still holds |
| Test | One check that a test run carries out; tests of two projects are different tests, even with the same name |
| Measured value | A quantity that a test measures and records, such as a time or a size; like a test, it belongs to one project |
| Limit | The largest or the smallest value that a requirement of the project allows for a measured value |
| Kind of machine | A type of board, or of server, that a test run uses or an image is made for |
| Stand out | To be shown in a way that Souschef keeps for what matters and uses for nothing else |
| Image | What a build makes to be installed on a device |
| Build cache | A store of results that later builds can use again |
| Cache | A build cache, or the built images that are still kept |
| Cache server | The server that holds and manages the build caches |
| Operator | Whoever installs Souschef and chooses its settings |

## Status

- `status: proposed` is an item nobody has accepted yet; `accepted` is one the product is held to.
- `active: false` is an item that waits for something, and its `rationale` says for what. A `TST` item waits for its
  test, and its header starts with `Pending:`. A `SYS` item waits for the requirements beneath it.
- The change that brings what an item waits for sets it active, adds the test to a `TST` item's `references`, and
  reviews the item again. A requirement whose `TST` items are all pending is not verified, and the check does not report
  it. While every `TST` item is pending the check fails with `TST: no items`, because Doorstop takes the folder for empty.

## Checking the tree

[`wise-ci`](https://github.com/WisewareOrg/wise-ci)'s `reqs` check reads the whole tree on every pull request. To run it
here:

```
uv run --locked wise-ci reqs
```

After a change to an item, read it against the item above it, then record that with `doorstop review` and
`doorstop clear`, each with the item's identifier. Run without an identifier, `doorstop` marks items as reviewed that
nobody has read. Neither command reaches an inactive item: set it active, record the review, and set it back.
The empty `.claude/.doorstop.skip-all` keeps Doorstop out of any worktree below `.claude/`.
