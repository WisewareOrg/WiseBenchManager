# WiseBenchManager

A pytest hardware-in-the-loop runner for Yocto-built, RAUC-updated boards. It takes a git ref of a
Yocto layer through build and test to a verdict, and it knows nothing about the application the board
runs — installing a candidate on the board is the layer's own job, through its own fixture. Design
decisions are in [`docs/decisions/`](docs/decisions/README.md).

## Commands

```sh
bench run                      # on a timer: the CI tick. Read the merge queue once and, for each CI
                               # board, start a job for the first built entry that does not yet carry
                               # that board type's check, after posting the check in progress
bench test --board <name> [-C <dir>] [--set <name>] [--skip-build] <ref> [-- <pytest args>]
                               # by hand, for investigations: start a job of <ref> on that board
                               # and return; --set names a replay set for tests that use one;
                               # --skip-build tests the board as it already is, with no build and
                               # no install
bench exec <place> -- <command> [<args>]
                               # by hand or from a recipe: run the command holding the place,
                               # build or a board, in that place's tree at the caller's commit
bench status --watch           # one board's run, what waits for it, and every run on disk
```

`bench` acts on the state folder `[state] folder` names in its settings file, from whatever
directory it is started in: one state folder, a record history per board. `bench test` resolves the
ref to a commit in the project clone (`<state>/clone/`), starts the job as a plain detached
background process, and prints `started <name> <sha>`: the job's labgrid name, which is what labgrid
lists and what a cancel names, and the commit it will build. It exits 2 and starts nothing for a ref
that does not resolve to a commit, for a board whose `env.yaml` is out, when the project clone or
the fetch fails, or when labgrid cannot be reached. A job started by hand posts nothing, and its
record reads `kind=test`.

A job waits in labgrid's lines, which are the queue: first the builder, the place `build`, then its
board. A job started by hand waits at priority -1 and a CI job at -2, behind a person or an agent at
a prompt, whose priority is labgrid's default 0. What waits is labgrid's reservation list
(`labgrid-client reservations`), and cancelling a job is cancelling its reservation; the waiting
process sees that and ends without running more. A reboot or a coordinator restart drops the jobs
that were waiting. A CI job lost this way leaves its check in progress. The tick does not start that
entry again for that type. The PR waits in the merge queue until the queue's status-check timeout
removes it, or until it is removed by hand and queued again.

A job's commit is fetched once, when the job is queued, and no phase fetches. `bench test` makes the
project clone if it is missing, runs `git fetch origin` in it and resolves the ref there; the CI
tick makes the project clone if it is missing and runs `git fetch origin` once, after reading the
merge queue and before it starts any check. Name a branch as `origin/<branch>`: the clone's own
branches do not move. With `-C <dir>` the ref resolves in `<dir>` (`~` is expanded, a relative path
is taken against the caller's directory) and the commit is fetched from it into the project clone as
objects only, no ref and no `FETCH_HEAD`, with no fetch of `origin`; an unpushed commit can be run.
Nothing checks that `<dir>` is the same project. In the watch, `:run <ref>` previews the commit in
the board's worktree and `:run -C <dir> <ref>` previews the commit in `<dir>`; neither fetches, and
`Enter` queues the job, which does.

`bench exec <place> -- <command>` runs the command holding `place`, `build` or a board, for the
command's whole life, with no time limit. It resolves the committed `HEAD` of the checkout the
caller is in, from any directory inside it, and fetches that commit into the project clone at queue
time, objects only, so an unpushed commit runs and uncommitted edits do not; nothing checks that the
checkout is the same project. It then waits in the place's line at priority 0, wherever it is called
from, saying once on stderr that it waits when it has to. Holding the place, it makes the place's
tree if it is missing, the `builder/` or the board's `checkout/`, checks the commit out there,
refusing a dirty tree as a job does, and runs the command there. An exec writes no run record and
posts nothing.

Before the command starts, exec exits 2 with one `BENCH ERROR` line and runs nothing. It reserves
nothing for a place that is neither `build` nor a board with an `env.yaml`, for no command after
`--`, for a caller's directory that is not in a git checkout or whose `HEAD` is not a commit, when
the project clone or the fetch fails, for `build` when `bench.env` cannot be read, for a place
labgrid does not have, and when labgrid cannot be reached. It releases the place first for a board
whose `env.yaml` went while it waited, a dirty tree, a git failure (git's first line in the
`BENCH ERROR` line) and a command that cannot be started.

The command gets the caller's stdin, stdout, stderr and environment, `build`'s with `bench.env`'s
values over the caller's; exec adds no variable. Exec exits with the command's status, 128+N if
signal N ended it; a release that fails after the command ends prints one `BENCH ERROR` line and
keeps that status. A terminal's Ctrl-C reaches the command, and exec releases the place once the
command ends. `SIGTERM` or `SIGHUP` sent to exec is passed on to the command, `kill -INT` sent to
exec alone does nothing, and a command that ignores `SIGTERM` keeps the place until it ends.

Whoever takes a place through the bench, a job or `bench exec`, writes its process id to
`<state>/holds/<place>` before anything runs under the hold, and removes it before the release. A
`bench exec` for that place from a descendant of the holder, such as a job's hook or an outer exec's
command, passes straight through: it runs at once in the held tree, at the holder's commit,
reserving nothing and printing nothing. An exec from any other process reserves the place as usual,
even one started in the held tree.

A job builds the commit resolved when it was started, and refuses a dirty tree when it starts. A
job whose image folder, `images/<commit>/<machine>/`, is not empty does not build it again. A
built job's target suite gets that commit as the `bench_candidate` fixture's value; a layer's own
fixture installs it on the board, and the first target-suite test asserts the booted board's
`/etc/buildinfo` names that commit. A `--skip-build` job skips the build, `bundle` and the host
suite, and its target suite gets `bench_candidate` and `bench_image` `None` instead and runs
against the board as it already is; its record carries an explicit `skip_build` field, and such a
run is never evidence for a review or an investigation, both of which need a build. A CI job never
skips the build. Arguments after `--` reach pytest unchanged; the record lists the tests that ran,
whatever a layer's own tests recorded against them, and the exact command line.

## The job

A job is one process that holds the builder, then its board. Both phases write one record, in the
board's `records/`.

1. Unless its image is kept or it is `--skip-build`, it waits for the builder. Holding it, in
   `builder/` it runs the `precondition` hook, then the `build` and `bundle` hooks. It then keeps
   the bundle in the builder's `deploy/images/<machine>/` directory, wherever that is under the
   tree, in `images/<commit>/<machine>/`: copies of one content are kept once, and none, or more
   than one content, fails the job as the candidate's failure with nothing kept. A kept folder that
   is empty is removed and the commit is built again. It then runs the `host_suite`: pytest on the
   pipeline host against the built artefacts, before anything is installed. It then releases the
   builder.
2. It waits for its board. Holding it, in `boards/<name>/checkout/` it runs the `precondition` hook
   again, then the `target_suite`: pytest against the board, with the board's own `env.yaml`, the
   built commit as the `bench_candidate` fixture's value and the kept image file as the
   `bench_image` fixture's. A layer's own session fixture reads them and installs that commit on the
   board, through the layer's own update procedure, before any test in the suite runs. It then
   releases the board.
3. Verdict. For a CI job, it completes the check run the tick started, with the verdict and the
   record's path, `boards/<name>/records/<stamp>`; for a job started by hand, the record alone. A
   CI job that ends in a bench fault, in any phase, completes its check as failure with the same
   record path. If the job cannot open its record, or the post of the fault itself fails, the check
   stays in progress, as it does for a job killed outright.

A job holds a place for at most six hours at a time; the time it waits in a line is not counted.
One that overruns is ended as a bench fault. A job that ends while a step runs stops the step
first: `SIGTERM` to the step's processes, `SIGKILL` after 5 minutes. Only then does it release its
place.

In each phase's checkout, after the commit is checked out and `bench.toml` is read, the job runs
`uv sync --locked` in the tree under `mise exec`, then `pytest --help` of the tree's own `.venv`
under `mise exec`, which loads every plugin, with the hooks' environment minus `PYTHONPATH`; a
nonzero exit of either is the candidate's failure, posted with the stage `checkout` failed. A `mise`
that will not start is the bench's.

A failing hook or test is the candidate's failure and, for a CI job, is posted. An error in a
fixture or the precondition is the bench's failure: the job ends there and, for a CI job, its check
fails titled `bench fault`; no board is closed and no timer stops. pytest's own setup/call
distinction is what tells the two apart: a fixture erroring during setup or teardown is never read
as the candidate's test failing.

## What a layer provides

The runner reads `bench.toml` from the tree a job runs in, and only its `[hooks]` and `[tests]`; a
`[github]` or `[run]` table in it is ignored. Board identity is never in it — see "Running it".

```toml
schema = 1

[hooks]
precondition = "just bench-precondition"
build        = "just build"
bundle       = "just bundle"

[tests]
host_suite   = "tests/host_suite"
target_suite = "tests/target_suite"
```

The bench's own settings, `[state]`, `[github]` and `[run]`, are read from `~/.config/wisebench/bench.toml`,
a file `bench` never writes:

```toml
[state]
folder      = "/path/to/the/state/folder"  # absolute, or starting with ~

[github]
repo        = "owner/name"
app_id      = 123456
private_key = "/path/outside/the/tree/app.pem"
check       = "bench"

[run]
unit        = "bench-run"
```

`[run] unit` names the CI timer's systemd user unit, `bench-run` for `bench-run.timer`. Only
`bench status --watch` reads it; a job and a tick start without it. Without it the watch shows `—`
for the timer, and `:disable` and `:enable` answer `no [run] unit in the bench's settings file`.

`[state] folder` is required and has no default: it names the folder holding the bench's state, an
absolute path or one starting with `~`. With the key missing or relative, every `bench` command
except `--help` exits 2, naming the key and the settings file. The bench makes the folder, parents
included, when it is missing. Under it: `clone/`, the project's one clone, and its worktrees
`builder/` and `boards/<name>/checkout/`, which the bench makes; `boards/<name>/` also holds
`env.yaml`, written by hand, and `records/`; `images/`; and `holds/`, one file per place held
through the bench, named for the place and holding the holder's process id.

`[github]` names the GitHub App `bench run` posts a verdict through: `repo` the layer's
own repository, `app_id` the App's id, `private_key` a filesystem path to the App's PEM-encoded
private key outside any tree (`~` is expanded), `check` the check run's base name. Each board type
posts its own check run, `<check> (<machine>)`, with `machine` the `machine=` tag of the board's
labgrid place; the layer's ruleset lists every one as a required check, so a merge needs each type to
pass. `bench run` builds a `Check` from the table on every tick, so a settings file without it fails
the tick; `bench test` never reads it. `Check` raises if any of the four is missing.

For a merge-queue entry and a board type, the tick calls:

```python
check = Check(repo, app_id, private_key, check, machine)
check.posted(sha)  # the type's check run is on the commit, in progress or completed
check_id = check.start(sha)
check.complete(check_id, conclusion, title, summary)
```

`posted` is what stops the next tick starting the entry again for that type. `start` creates the
check run in progress and its id goes to the job, which calls `complete` with `conclusion`
`"success"` or `"failure"`, `title` the one-line verdict and `summary` the record's path,
`boards/<name>/records/<stamp>`.

### Setting the GitHub App up

A one-time, by-hand step, before `[github]` can be filled in:

1. Organization Settings → Developer settings → GitHub Apps → New GitHub App. Name it. Homepage
   URL: the runner's repository. Webhook: untick Active.
2. Repository permissions: Checks = Read and write. Nothing else (Metadata read is automatic).
3. Where can this app be installed: Only on this account. Create.
4. General page: note the App ID. Generate a private key. Move the downloaded PEM to a path
   outside any tree, e.g. `~/.config/wisebench/app.pem`, mode 600.
5. Install the App on the organization: Only select repositories, the layer's repository.
6. In the layer's repository: Settings → Rules → Rulesets → the main ruleset → Require status
   checks to pass → add each board type's check name, `<check> (<machine>)`. After the first check run has been posted, edit that
   entry and set its source to the App, so only the App can satisfy it.
7. Write `[github]` `repo`, `app_id`, `private_key` and `check` into
   `~/.config/wisebench/bench.toml`.

A hook is a command run with the tree it runs in, the `builder/` or the board's `checkout/`
worktree, as its working directory and `BENCH_SHA`, `BENCH_TREE`, `BENCH_SET`, `BENCH_MACHINE` (the
board's `machine=` tag) and `BENCH_PRIORITY` (the job's labgrid priority, -1 or -2) in its
environment, output appended to that job's `bench.log`; its exit status is pass or fail.
The builder phase's steps also get `BENCH_HOLDS_BUILD=1`: the job already holds `build`, so a layer's
build script that reserves it itself takes nothing. The target suite's own builds do not get it, and
wait in the builder's line at the job's priority like any other build. The suites are ordinary
pytest directories, run with the interpreter of the tree's own locked environment (`<tree>/.venv`,
made by `uv sync --locked` and kept between jobs) under `mise exec`, with the hooks' environment
minus `PYTHONPATH`, so a layer's test helpers import whatever its own lock ships. The checkout's own
`pyproject.toml` `addopts` never reach that run. A layer pins WiseBenchManager in its dev
dependencies, as a uv git source of this repository with `tag = "vX.Y.Z"`, which is where `proxy`,
`bench_candidate`, `bench_image` and the plugin come from, and declares mitmproxy in its own
`mise.toml`, which puts `mitmdump` on `PATH` for the `proxy` fixture and for recording. A layer
that pins none has no `bench_candidate` or `bench_image`, so its target suite exits 4 on
`--bench-candidate`, a bench fault.

The host's `bench` runs every job, by hand or from the tick. A project's pinned `bench` is its
recipes' CLI (`bench exec`), not a second runner. A release is a git tag `vX.Y.Z`, which Renovate
moves a project's `tag =` pin to. Within a major version the state folder's format and labgrid's
version stay compatible; nothing checks this. An install holds the `wisebench` package only.

The board comes from labgrid's own pytest plugin and env file — a target named `main`, a
`NetworkService` resource with the address templated from the environment, an `SSHDriver` — pointed
at with `--lg-env`; the runner adds no fixture of its own for the board itself. The fixtures the
runner does add:

| Fixture | Gives |
|---|---|
| `proxy(har)` | mitmproxy serving that HAR file on a forwarded loopback port, yielded as a `Proxy` whose `port`, `served()` and `killed()` a test reads; a miss kills the connection, is listed by `killed()`, and never ends the session; the file's hash and the served and killed counts go into the record |
| `bench_candidate` | the commit this run built, as a session fixture; `None` outside the runner. A layer's own target-suite fixture reads it and installs that commit on the board through the layer's own update procedure. |
| `bench_image` | the kept image of the commit under test, in `images/<commit>/<machine>/`, as a `pathlib.Path` session fixture; `None` outside the runner. A layer's own target-suite fixture reads it and installs that image on the board. |

Everything that names the application under test — its units, its paths on the board, its page state, its
replay sets — lives in the layer's own `conftest.py` and tests, built on labgrid's fixtures and the
runner's `proxy`. The runner never learns it; a test attaches its own facts, including any
requirement item it discharges, through pytest's `record_property`, which pytest-reportlog writes.
There is no pytest mark and no credit rule of the runner's own.

## The record

A job writes one folder, `boards/<name>/records/<stamp>/`. It holds `bench.log` and one folder per suite,
`host_suite/` and `target_suite/`; each suite folder holds that suite's `report.jsonl` and
`run.json`. The runner sets `BENCH_RECORD_DIR` to the suite's folder, and the plugin writes there
directly. Run on its own, outside the runner, the plugin writes no record and prints no `bench:` line.

`bench.log` holds every hook's and suite's output, and every test's output, passing or failing:
the suites run with `--capture=tee-sys` and `PYTHONUNBUFFERED=1`, so a line is in the log as it is
printed. The runner's own lines start `bench: <ISO time> ` and sit on their own line:

- `run started kind=<test|run> ref=<ref>`, with ` pr=<n>` (the PR its queue entry names) for a
  CI job, then ` name=<name>`, the job's labgrid name, `hand-<board>-<sha7>` or `ci-<board>-<sha7>`;
- `stage <name> started`, then `passed`, `failed` or `error`, for `checkout`, `precondition`,
  `build`, `bundle`, `host_suite`, `target_suite` and, when the result is posted, `posted`;
  `stage <name> skipped` for `build`, `bundle` and `host_suite` of a `--skip-build` job or one whose
  image was kept; the board's phase writes `checkout` and `precondition` again, under the same
  names;
- inside a suite, `test queued <nodeid>` once per test it will run, once collection ends;
  `setup <fixture> started` when a fixture that takes `bench_candidate` is set up, named as the
  layer named it; and `test started <nodeid>` when a test's body begins. `<nodeid>` is pytest's
  own node id, relative to pytest's rootdir and not normalised by the runner;
- `run passed`, `run failed` or `run error`.

A section runs to the next marker. Test outcomes are not marked: they are in `report.jsonl`.

pytest-reportlog's JSON-lines report is the record of the tests: every test report, with
whatever a layer attaches through `record_property`. pytest-reportlog writes a test only when the
test ends and names no fixture, and pytest's own output has neither timestamps nor setup names. No
maintained tool writes these markers, so the plugin does.

Each suite's `run.json` is written at session end, so a run that fails halfway still leaves
everything up to that point: the version of the WiseBenchManager the suite ran under, the layer's pin
(`importlib.metadata.version("wisebench")`), the pytest command
line, the start and end times, and the exit status. The plugin reads whichever of a set of
`BENCH_*` variables the runner set are present and writes each into `run.json` under its own
field name: `test_commit` from `BENCH_SHA`, `set` from `BENCH_SET`, `skip_build` from
`BENCH_SKIP_BUILD` -- present only for a `--skip-build` run, so its presence is itself the mark of
one. `BENCH_TREE` (the checkout path) is set for every hook and suite but stays a hook-only variable;
it never reaches `run.json`. `bench test` itself never opens one. A CI job adds
the verdict for a merge-queue entry.
A per-item credit map is not built. The `proxy` fixture attaches the recording's sha256 through
`record_property` under the key `recording_sha256`, and writes mitmdump's combined stdout and
stderr to `proxy-<test>-<n>.log` beside that suite's `report.jsonl`, one file per fixture use, with
the flow file `served()` and `killed()` read back at `proxy-<test>-<n>.flows` beside it. At
teardown it attaches `served_count` and `killed_count` through `record_property`.

## Design rules

How to take part is the [organization contributing guide](https://github.com/WisewareOrg/.github/blob/main/CONTRIBUTING.md).

**No application knowledge, ever.** No unit name, path on the board, page state, probe, replay set
or config key of any consumer appears in this code. If a change needs one, it belongs in the
consumer's `conftest.py` or tests, built on the fixtures here. A name from meta-wisekiosk or
WiseKiosk in this tree is a defect.

**No reference to a consumer.** No pin, import, URL or path to a layer repository. The runner is
handed a checkout and a `bench.toml` at run time; that file and the suites in it are the whole
contract.

**Dependencies run one way.** `tui` imports `lab`, `lab` imports `fixtures`, and `fixtures` imports
nothing else from `wisebench`; `tests/test_layering.py` holds each direction in CI. A unit test
beside a module (`<module>_test.py`) is not part of its layer and may import any.

**Python, one language, written to be read.** Small classes with one job each; a `just` recipe or a
shell line is glue only. Python is read here; shell is not.

**Provenance is structural where the runner controls it, checked where it does not.** A build is
never swapped for an artefact from outside (ADR 0004 rev 1). `bench test <ref> --skip-build` is the
one named exception: it installs nothing and runs the target suite against the board as it is, its
record says so explicitly, and such a run is never evidence for a review or an investigation, which
need a build. Do not add another bypass, for any reason, including "the build takes a while".

**Outcomes are two things only.** A failing hook or test, or a candidate environment that will not
sync or whose pytest will not start, is the candidate's and is posted. An error in a fixture or the
precondition is the bench's: it ends its own job and nothing else, and a CI job's check fails, as
"The job" says. Never invent a third class.

## Running it

The host needs mise on `bench.env`'s `PATH`, besides uv and git: every job runs `uv sync --locked`
and its suites under `mise exec`, which installs the tools the tree's `mise.toml` declares.

```sh
git clone https://github.com/WisewareOrg/WiseBenchManager.git
git -C WiseBenchManager checkout <tag>
uv sync --project WiseBenchManager --frozen
ln -s "$PWD/WiseBenchManager/.venv/bin/bench" ~/.local/bin/bench
ln -s "$PWD/WiseBenchManager/.venv/bin/labgrid-coordinator" ~/.local/bin/labgrid-coordinator
ln -s "$PWD/WiseBenchManager/.venv/bin/labgrid-exporter" ~/.local/bin/labgrid-exporter
```

Name the state folder with `[state] folder` in `~/.config/wisebench/bench.toml` ("What a layer
provides" gives the key, its rules and the layout); with no key, every `bench` command exits 2. The
state folder is the one `[state] folder` names, not this clone. The link puts `bench` on `PATH`
without activating the venv. Only the settings file and each board's `env.yaml` are written by hand:
the bench makes `<state>`, `<state>/clone/` (the project clone, a `--no-checkout` clone of `[github]
repo` over ssh) when a job or `bench exec` is queued, and the worktrees of it, `<state>/builder/`
and each board's `checkout/`, when whoever holds that place first needs them, and keeps them between
holders. `<state>/builder/` is the builder's worktree, where every build runs, and
`<state>/images/<commit>/<machine>/` holds the finished images, kept; none is a tree to edit by
hand. `<state>` in the commands is that folder.
A job reads `~/.config/wisebench/bench.env` (the owner's file, never written by `bench`) itself
before anything else, so a job started by hand has the timer's environment, its values over the
caller's; the file is `KEY=value` lines, blank lines and `#` comments.

### More than one board

labgrid is the queue (ADR 0005 rev 4). `labgrid-coordinator` and `labgrid-exporter` run as systemd
user units with `Restart=always`, from `deploy/labgrid-coordinator.service` and
`deploy/labgrid-exporter.service`, which run the links "Running it" makes in `~/.local/bin`; put each
board's address in the exporter's config, `~/.config/wisebench/exporter.yaml`. The bench finds the
coordinator at `LG_COORDINATOR`, default `127.0.0.1:20408`, as labgrid's own client does. The coordinator has no authentication, so
its unit listens on loopback only and keeps its `places.yaml` in
`~/.local/state/labgrid-coordinator`; another machine reaches it through an ssh forward,
`ssh -L 20408:127.0.0.1:20408 <bench host>`. A restart of the coordinator drops every hold and
reservation.

Everything about a board is in labgrid and in its folder:

| Fact | Where, and how it is edited |
|---|---|
| Name | the labgrid place, and its folder `boards/<name>/`; `labgrid-client -p <name> create` |
| Machine | the place's `machine=` tag; `labgrid-client -p <name> set-tags machine=<machine>` |
| CI board of its type | the place's `ci=yes` tag; one board per machine |
| Address | the exporter's config |
| Access | `boards/<name>/env.yaml`, there or not; `cp` to grant it and `rm` to revoke it |
| The builder | the place `build`, with no hardware; `labgrid-client -p build create` |

A board's folder holds `env.yaml` (labgrid's env file, naming the place), `checkout/` (the board's
worktree of the project clone, for whoever holds the board, made by the bench) and `records/` (its
runs).

```sh
labgrid-client -p build create
labgrid-client -p prod create
labgrid-client -p prod set-tags machine=raspberrypi0-wifi ci=yes
cp prod-env.yaml <state>/boards/prod/env.yaml
```

**Access.** `boards/<name>/env.yaml` existing is what opens a board: with no file there is nothing to
point at, `bench test --board <name>` exits 2, the tick skips the board and the watch view does not
show it. No command of `bench` writes or removes the file. The gate is cooperative: plain `ssh` from
another machine stays outside it.

**Moving a one-board bench** takes `records/` to `boards/<name>/records`, with the timer stopped and
no run in progress; the bench makes the project clone and the trees. `queue.db` and `lock` are not
used. A board's env file is its `env.yaml` and its address is in the exporter's config, so `LG_ENV`
and `LG_BENCH_ADDRESS` are not read.

`uv sync --frozen` installs exactly the versions in `uv.lock`. The package's version is derived from
the checked-out tag by hatch-vcs when uv builds it; `run.json` carries that version.
Checking out another tag takes the sync again, after the checkout.

mitmproxy is a mise tool, locked by the project's `mise.toml` and `mise.lock`, so that its pins
never set the runner's; mise puts its `mitmdump` on `PATH`. The `proxy` fixture runs that
`mitmdump`, and reads the HAR and the flow file back with `wisebench/fixtures/flows.py` in the
interpreter beside it. No maintained tool prints a flow file's replay marks outside mitmproxy: its
`hardump` output carries no `is_replay`, holds HTTP flows only and is written at shutdown, and an addon of
ours inside mitmproxy is what ADR 0002 rev 1 rejects; so `flows.py` runs mitmproxy's own
`FlowReader` and prints one JSON line per flow.

Three facts from labgrid 26.0 are the contract between this runner and a board's env file:

- The file's path comes from `--lg-env <path>`, which the job passes with the board's own
  `boards/<name>/env.yaml` (`labgrid/pytestplugin/hooks.py`).
- The file names the board's place, which the job holds, and the job's labgrid name is its user, so the
  target suite uses the board as the run that holds it:

  ```yaml
  targets:
    main:
      resources:
        RemotePlace:
          name: prod
      drivers:
        SSHDriver: {}
  ```

- The `target` fixture requires a target named `main` in that file
  (`labgrid/pytestplugin/fixtures.py`); a config without one raises `UserError`.

The board's address is in the exporter's config, not here. Nothing else naming this board lives in
this repository.

The runner is cloned on the pipeline host and run from its clone at a tag; the record names the tag.
`bench run` is started by one systemd user timer and returns once it has started its jobs (ADR 0003
rev 4). It reads the first 50 entries of GitHub's GraphQL merge queue as the bench's GitHub App
(`Check.merge_queue`) once, then fetches `origin` into the project clone once, before it starts any
check. For each CI board, in name order, it takes the first entry GitHub has built, in GitHub's
order, whose commit lacks that type's check (`Check.posted`), posts the check in progress
(`Check.start`) and starts a job; the next entry is the next tick's. A CI board with no `env.yaml`
is skipped, which is no error. A tick that itself fails, a failed fetch included, exits 2; the next
tick tries again.

`bench status --watch` is the view of all of it, run from any directory. It is a Textual app
(ADR 0006 rev 1) over one board at a time, shown in an outlined box at the left of the bottom bar,
with three tabs: Run shows a run's stages and the selected stage's log, headed by bitbake's task
progress while a build runs; Queue lists the board's jobs that wait, for the builder or for the
board, from labgrid's reservation list
(the running run, then the waiting jobs); History lists every run of the board on disk. It follows
the board's run, which is the one whose name holds the board's place, else the newest, and shows a
run from History or with `[` and `]` in the same layout. It opens on the first board in name order
and shows only the boards whose `env.yaml` is in.

| Key | Does |
|---|---|
| `1` `2` `3` | Run on the board's run, Queue, History |
| `b` `B` | show the next or previous board |
| `j` `k` `h` `l` `g` `G` `^d` `^u` | press Down, Up, Left, Right, Home, End, PgDn, PgUp; `G` in a log also follows it as it grows |
| `Tab` `Shift-Tab` | move focus between the tab line, the list and the log; on the tab line Left and Right change tab |
| `Enter` | on a stage, go into its log; on a test or a suite's own output, open or close it; in History, show that run |
| `Space` | open or close a test or a suite's own output |
| `Esc` | back to the list; with the command line open, close it |
| `[` `]` | in Run, the next older or newer run |
| `/` `n` | in Run, search the log shown, and go to the next match |
| `:` `;` | open the command line |
| `?` | open or close Textual's keys panel, which lists the focused widget's keys and the view's |
| `q` `^c` | quit |

Anything that changes the bench is a typed command. `:run [-C <dir>] <ref>` shows Queue, previews
the ref as you type, and `Enter` starts a job on the shown board, as `bench test` does. `:remove` in
Queue cancels the reservation of the job that was selected when the command line opened.
`:disable` stops the CI timer, `bench-run.timer`, which the bottom bar's `timer on` or `timer off`
reports; a job in progress finishes. `:enable` asks `Start the timer?` first, and `y` then `Enter`
starts the timer; any other answer leaves the bench as it is. `:q` quits. Neither on a terminal
nor served by Textual's web driver, the view prints a `BENCH ERROR` line and exits 2.

To watch from a browser, serve the view with Textual's own server, which starts one view for each
browser tab:

```sh
uvx --from textual-dev textual serve -c "bench status --watch" -h localhost -p 8000
```

Whoever reaches the port can type every command above, `:run` and `:disable` included; the server
has no sign-in of its own, so keep it on `localhost` or put access control in front of it.

On a timer, off the screen's thread, it reads the shown board's `records/*/bench.log`, each suite's
`report.jsonl`, the holder of the board's place from labgrid, and the CI timer's state from
`systemctl --user`; the settings file's `[run] unit` is read when it starts.
While Queue shows, it reads the board's reservations on a slower timer, and again after a change.
It takes no lock and runs no git itself. It reaches labgrid only through `labgrid_adapter.py`,
the same entry point as `bench test`; beside that, it writes no file, and only `:disable` and
`:enable` change the timer. Control characters in anything read are shown as text,
and mouse reporting stays off.

No maintained viewer reads the runner's markers or joins them to pytest-reportlog's outcomes, so the
view's rules and words are the runner's own, on Textual's widgets and keys. Bitbake shows its task
progress only on the terminal that ran the build, so the view reads bitbake's `NOTE:` lines from the
log; and it asks labgrid who holds a board's place, which is the board's lock, so one run is live
per board whatever the records say.

### Installing `bench run`

The unit runs the `bench` link "Running it" makes. In this clone, rename both
`deploy/bench-run.service` and `deploy/bench-run.timer` to `<unit>.service` and `<unit>.timer`
if the settings file's `[run] unit` is not `bench-run`. Create
`~/.config/wisebench/bench.toml` with `[state]`, `[github]` and `[run]` (see "What a layer provides"). Write
`~/.config/wisebench/bench.env` with whatever the layer's own steps read, which every job reads
itself. Link and start the units straight from this checkout: `systemctl --user enable
--now <this clone>/deploy/<unit>.service <this clone>/deploy/<unit>.timer`.

The unit is a tick. It starts each job as a plain detached process and exits, and `KillMode=process`
is deliberate, so a job outlives the tick: the journal's "remains running after unit stopped" line is
expected. `TimeoutStartSec` bounds one tick, not a job. `systemctl --user stop <unit>.service` stops
only a tick; jobs already started are not touched. To stop jobs, cancel the job's reservation
(`:remove` in the watch). `systemctl --user kill -s TERM --kill-whom=all <unit>.service` ends each job it
started. One that holds a place releases it as a bench fault, and a CI job's check fails. One that
waits ends as a cancel. Jobs started by `bench test` or `:run` are not in that unit and are not
reached.
A job killed with `SIGKILL`, or by the OOM killer, cannot release: its places stay held under its
name and every later job for them waits. Free one with `labgrid-client -p <place> release --kick`. The user manager must outlive the login
session, so `loginctl enable-linger` is a prerequisite.

A job that hits its own failure ends there: a CI job's check fails and the
merge queue drops the entry, and the next job runs as usual. `bench run` never starts that entry
again: queuing the PR again, by Renovate or by hand, is the retry. A hand job is started again with
`bench test`.

Replay recordings are made by hand, the only time a proxy reaches a real upstream:

```sh
mise exec -- mitmdump --listen-host 127.0.0.1 --listen-port <port> --set hardump=<path>.har
```

Run it in any tree that declares mitmproxy; mise installs it as that tree's lock says. Point a
client at the running `mitmdump` as its HTTP(S) proxy and exercise whatever the set
should hold; what a recording keeps or drops is decided then, by whoever is recording, not by
this runner. mitmproxy generates its own CA at `~/.mitmproxy/mitmproxy-ca-cert.pem` on first
start; installing that CA on the board, so the board trusts the certificates the `proxy`
fixture's `mitmdump` presents, is the layer's precondition, not something this runner does.
