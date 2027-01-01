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
| Commit | One recorded state of a project's source |
| Run | One run of a project's pipeline on the CI server; it can hold builds, test runs or both |
| Build | The part of a run that makes one or more build products |
| Build product | An image, or anything else that a build makes to be used outside it; it goes by its name, and a build that makes several, or was to make them, is a build of each |
| Step of a build | A piece of work that the build itself reports with its own start and end |
| Output | What a step of a build makes for other steps, or for later builds, to use |
| Made again | Of a piece of software, by a build: at least one step ran to make an output of it that a build cache can hold, whether or not the step succeeded, instead of that output being taken from there |
| Layer | A set of Yocto's build instructions that a build takes from one state of a source. Between two builds a layer differs when that state does, or when only one of them used it |
| Warning | A message that a build itself marks as a warning; a build that gives one has not failed for that |
| Test run | The part of a run that carries out one set of tests |
| Latest result | Of a set of tests, or of a build product, in one project on one kind of machine: the outcome of the last of its test runs, or of its builds, in past runs, leaving out those that neither passed nor failed. It is dropped once that one started more than 30 days before the newest such test run of any set there, or the newest such build of any product there |
| Recorded run | A run that Souschef has found on the CI server, whether or not the CI server still holds it |
| Past run | A recorded run that has finished |
| Figures of a run | Everything Souschef shows of a run except its log and the files it keeps |
| Test | One check that a test run carries out; tests of two projects are different tests, even with the same name |
| Held | Of a test, by a test run and its run: carried out or skipped in it |
| Measured value | A quantity that a test measures and records, such as a time or a size; like a test, it belongs to one project |
| Limit | The largest or the smallest value that a requirement of the project allows; a measured value can have one of each |
| Share of a limit left | The distance from a measured value to its limit, divided by the size of the limit whatever its sign; below zero when the value is beyond the limit. Of two limits, the one with less left counts. A limit of zero has no share |
| Part of a run | A build, a step of a build, a test run or a test |
| Failed | Of a test: it failed or stopped on an error. Of a test run: a test in it failed, or it broke down. Of a run: a build or a test run in it failed, or it broke down. Of a build: it ended because something went wrong, or someone stopped it after a step in it had failed. Of a step: it ended because something went wrong. What was skipped did not fail, nor did what someone stopped before anything in it had failed |
| Wrong | Said of the present, when at least one of these holds: a latest result is a failure, or a test run that is one measured a value beyond a limit; of a project's past runs that passed or failed, the last one failed before any build or test run in it began; something in an unfinished run has failed, has measured a value beyond a limit, or is running and has been silent for so long that it stands out; a machine is offline; the CI server or a build cache cannot be read; the figures of a run cannot be kept |
| Kind of machine | A type of board, or of server, that a test run uses or a build product is made for |
| Machine | A server or a board that the CI server gives builds or test runs to. It is offline while the CI server has lost it or it has been taken out of use, even if work on it goes on; otherwise it is busy while it works on something, and idle while it does not |
| Stand out | To be shown in a way that Souschef keeps for what matters and uses for nothing else |
| Image | What a build makes to be installed on a device |
| Installed size | Of an image, or of a piece of software in one: the space that its files take up once unpacked, as the build that made the image measures it. The file that the image comes in can have another size, and an image also holds files that belong to no software |
| Build cache | A store of outputs that later builds can use again |
| Cache | A build cache, or the built images that are still kept |
| Cache server | The server that holds and manages the build caches |
| Setting | A choice about how Souschef works for everyone who uses it, secrets included; what a person opens or closes on their own screen is none |
| Operator | Whoever installs Souschef and chooses its settings |
| Group | A set of people that the provider keeps under a name |
| Provider | The service that holds people's accounts and tells Souschef who someone is |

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
