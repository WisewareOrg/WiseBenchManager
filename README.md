# WiseBenchManager

A generic pytest hardware-in-the-loop runner for over-the-air updated boards. It takes a git ref of a
Yocto layer through build and test to a verdict, and it knows nothing about the application the board
runs — installing a candidate on the board is the layer's own job, through its own fixture. Design
decisions are in [`docs/decisions/`](docs/decisions/README.md).

## Commands

```sh
bench run                      # the CI tick, on a timer: read the merge queue once and, for each CI
                               # board and each entry without that board type's check, post the
                               # check in progress and start a run; it builds and tests nothing
                               # itself and never disables a board
bench test --board <name> <ref> [-C <dir>] [--set <name>] [--skip-build] [-- <pytest args>]
                               # by hand, for investigations: start a run of <ref> on a board and
                               # return; --set names a replay set for tests that use one;
                               # --skip-build tests the board as it already is, with no build and
                               # no install
bench run --board <name> --sha <commit> ...
                               # internal: the run of one commit that `bench test` and the tick
                               # start; not run by hand
bench status --watch           # one board at a time: the run in progress, the runs in its line,
                               # and every run on disk; b and B switch board
```

`bench` acts on the clone of this repository it is installed from, from whatever directory it is
started in. labgrid is the only queue: a run is a plain background process, started by `bench test`
or the CI tick, that waits in labgrid's lines, first for `build` and then for its board, and runs
there. Its name, which it holds as `LG_USERNAME` for itself and its children, and its priority
are in ADR 0005 rev 2. `bench test` resolves the ref, checks the board,
starts the run and prints `started <name> <sha>`. It exits 2, starting nothing, for a board that is
not a folder under `boards/`, whose `env.yaml` is absent, or that is `DISABLED`, and for a ref that
does not resolve to a commit.

`bench test` does not touch `builder/` or a board's clone to resolve. Without `-C`, a ref is a full
40-hex commit, taken as given, or the exact name of a tag or branch of `origin` (or `HEAD`, or a
full ref name), looked up with `git ls-remote`; a short sha, `HEAD~1`, `main^` or `origin/main` is
refused with exit 2 and a message that names `-C`. With `-C <dir>` (`~` is expanded, a relative path
is taken against the caller's directory) any revision resolves in `<dir>`. Each tree then
fetches the commit it needs while its holder holds it, from `origin` or from `<dir>`, as objects
only, no ref and no `FETCH_HEAD`; an unpushed commit is testable. Nothing checks that `<dir>` is the
same project. In the watch, `:run [-C <dir>] <ref>` previews the commit the ref resolves to, resolved as
`bench test` does, with its subject when `builder/` or `<dir>` holds it and whether `builder/` has
uncommitted changes, and starts the run on `Enter`.

A run builds the commit it resolved, in the builder's tree, unless `--skip-build`, which skips the
build, `bundle` and the host suite entirely, and refuses a dirty tree when it starts. A built run's
target suite gets that commit as the `bench_candidate` fixture's value; a layer's own fixture
installs it on the board, and the first target-suite test asserts the booted board's
`/etc/buildinfo` names that commit. A `--skip-build` run's target suite gets `bench_candidate`
`None` instead, and runs against the board as it already is; its record carries an explicit
`skip_build` field, and such a run is never evidence for a review or an investigation, both of which
need a build. A CI run never skips the build. Arguments after `--` reach pytest unchanged; the
record lists the tests that ran, whatever a layer's own tests recorded against them, and the exact
command line.

## The run

A run has two stages, each in its own tree and each under its own labgrid hold, and writes one
record. `builder/` is the builder's clone, reused by every build and never cleaned; each board's
clone is `boards/<name>/checkout/`.

1. Waiting for `build`, then in `builder/`: the `precondition` hook (the bench is in a known state;
   the layer's own command), the `build` and `bundle` hooks (the layer's own commands, run in the
   checkout of the ref under test) and the `host_suite` (pytest on the pipeline host against the
   built artefacts, before anything is installed). A run whose image already exists skips the whole
   stage.
2. Waiting for its board, then in the board's clone: the `precondition` hook again, and the
   `target_suite` (pytest against the board, with labgrid's own env file and the built commit as the
   `bench_candidate` fixture's value). A layer's own session fixture reads it and installs that
   commit on the board, through the layer's own update procedure, before any test in the suite runs.
3. Verdict: for a CI run, one GitHub check run, created in progress by the tick and completed with
   the verdict and the report path; for a hand run, the record alone.

`images/<commit>/<machine>/` exists when that commit's build, bundle and host suite passed for that
machine; a later run of the commit on that machine skips those stages, which is the reuse. The bench
creates `images/<commit>/<machine>.partial/`, passes it to the bundle hook and the host suite as
`BENCH_IMAGE_DIR`, and renames it to the final folder only when the host suite has passed, so a
half-written image never counts as existing. The target suite gets the final folder as
`BENCH_IMAGE_DIR`. Every hook and suite run while the run holds `build` also gets
`BENCH_HOLDS_BUILD=1`. The folder holds whatever the layer's hooks write into `BENCH_IMAGE_DIR`; the
bench reads nothing in it, and the audit trail of a build is the record of the run that built it.

`--skip-build` skips the build stage entirely; the target suite then gets `bench_candidate` `None`.

A failing hook or test is the candidate's failure and, for a CI run, is posted. An error in a fixture
or the precondition is the bench's failure: the run's board gets a `DISABLED` marker, the run
releases what it holds, and nothing is posted; the check the tick created stays in progress. pytest's
own setup/call distinction is what tells the two apart: a fixture erroring during setup or teardown
is never read as the candidate's test failing. A run whose reservation is cancelled from outside
(`:remove`, or `labgrid-client cancel-reservation`) removes its run folder, writes no `DISABLED` and
completes its check as cancelled.

A run releases what it holds and cancels its reservation however it ends, except when it is killed
with `SIGKILL`: its holds then stay until released by hand with `labgrid-client`, and the next run
for that board waits on them. A labgrid coordinator restart ends the reservations of every waiting
run (ADR 0005 rev 2).

## What a layer provides

The runner reads `bench.toml` from the bench's checkout, and only its `[hooks]` and `[tests]`; a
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

The bench's own settings, `[github]` and `[run]`, are read from `~/.config/wisebench/bench.toml`,
a file `bench` never writes:

```toml
[github]
repo        = "owner/name"
app_id      = 123456
private_key = "/path/outside/the/tree/app.pem"
check       = "bench"

[run]
unit        = "bench-run"  # the unit of the CI tick; `:disable` and `:enable` stop and start its timer
```

`[github]` names the GitHub App the CI tick and its runs post a verdict through: `repo` the layer's
own repository, `app_id` the App's id, `private_key` a filesystem path to the App's PEM-encoded
private key outside any tree (`~` is expanded), `check` the check run's base name, exactly as the
layer's ruleset lists it as a required check; each board type's check is named `<check> (<machine>)`
after the board's `machine` tag. `Check` raises if any of the four is missing. `bench test` never
reads the table.

For a CI run, the tick calls `Check.for_machine(config, machine).start(sha)`, which creates the check
run in progress and returns its id, and the run later calls `complete(check_id, conclusion, title,
summary)` with `conclusion` `"success"`, `"failure"` or `"cancelled"`, `title` the one-line verdict
and `summary` the report directory path.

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
   checks to pass → add the check's name. After the first check run has been posted, edit that
   entry and set its source to the App, so only the App can satisfy it.
7. Write `[github]` `repo`, `app_id`, `private_key` and `check` into
   `~/.config/wisebench/bench.toml`.

A hook is a command run with the checkout as its working directory and `BENCH_SHA`, `BENCH_TREE`,
`BENCH_SET`, `BENCH_MACHINE` (the board's `machine` tag), `BENCH_PRIORITY` (the run's labgrid
priority), `BENCH_IMAGE_DIR` and, while the run holds `build`, `BENCH_HOLDS_BUILD` in its
environment, output appended to that run's `bench.log`; its exit status is pass or fail. The
suites are ordinary pytest directories, run under the runner's own interpreter, so a layer's test
helpers may import only labgrid, pytest, pytest-reportlog, tenacity, the standard
library and whatever the layer's own `pythonpath` adds. The checkout's own `pyproject.toml`
`addopts` never reach that run. mitmproxy is not among them, yet the `proxy` fixture and `mitmdump`
serve the layer the same way: the fixture runs `mitmdump` from mitmproxy's own environment, and
`mitmdump` is on `PATH` for recording (see "Running it").

The board comes from labgrid's own pytest plugin and env file — a target named `main`, a
`NetworkService` resource with the address templated from the environment, an `SSHDriver` — pointed
at with `--lg-env`; the runner adds no fixture of its own for the board itself. The fixtures the
runner does add:

| Fixture | Gives |
|---|---|
| `proxy(har)` | mitmproxy serving that HAR file on a forwarded loopback port, yielded as a `Proxy` whose `port`, `served()` and `killed()` a test reads; a miss kills the connection, is listed by `killed()`, and never ends the session; the file's hash and the served and killed counts go into the record |
| `bench_candidate` | the commit this run built, as a session fixture; `None` outside the runner. A layer's own target-suite fixture reads it and installs that commit on the board through the layer's own update procedure. |

Everything that names the application under test — its units, its paths on the board, its page state, its
replay sets — lives in the layer's own `conftest.py` and tests, built on labgrid's fixtures and the
runner's `proxy`. The runner never learns it; a test attaches its own facts, including any
requirement item it discharges, through pytest's `record_property`, which pytest-reportlog writes.
There is no pytest mark and no credit rule of the runner's own.

## The record

A run writes one folder, `boards/<name>/records/<stamp>/`. It holds `bench.log` and one folder per suite,
`host_suite/` and `target_suite/`; each suite folder holds that suite's `report.jsonl` and
`run.json`. The runner sets `BENCH_RECORD_DIR` to the suite's folder, and the plugin writes there
directly. Run on its own, outside the runner, the plugin records nothing and prints no `bench:`
line.

`bench.log` holds every hook's and suite's output, and every test's output, passing or failing:
the suites run with `--capture=tee-sys` and `PYTHONUNBUFFERED=1`, so a line is in the log as it is
printed. The runner's own lines start `bench: <ISO time> ` and sit on their own line:

- `run started kind=<test|run> ref=<ref>`, with ` pr=<n>` (the PR its queue entry names) for a
  merge-queue run, then ` pid=<pid>`, the run's process, and ` name=<name>`, its labgrid name;
- `stage <name> started`, then `passed`, `failed` or `error`, for `checkout`, `precondition`,
  `build`, `bundle` and `host_suite` (the builder's tree), `board_checkout`, `board_precondition`
  and `target_suite` (the board's tree) and, when the result is posted, `posted`;
  `stage <name> skipped reason=<why>` for the five builder stages of a run that does not build,
  `<why>` being `--skip-build` or `image exists`;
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
everything up to that point: the runner's own version (`importlib.metadata.version("wisebench")`), the pytest command
line, the start and end times, and the exit status. The plugin reads whichever of a set of
`BENCH_*` variables the runner set are present and writes each into `run.json` under its own
field name: `test_commit` from `BENCH_SHA`, `set` from `BENCH_SET`, `skip_build` from
`BENCH_SKIP_BUILD` -- present only for a `--skip-build` run, so its presence is itself the mark of
one. `BENCH_TREE` (the checkout path) is set for every hook and suite but stays a hook-only variable;
it never reaches `run.json`. `bench test` itself never opens one. A CI run adds
the verdict.
A per-item credit map is not built. The `proxy` fixture attaches the recording's sha256 through
`record_property` under the key `recording_sha256`, and writes mitmdump's combined stdout and
stderr to `proxy-<test>-<n>.log` beside that suite's `report.jsonl`, one file per fixture use, with
the flow file `served()` and `killed()` read back at `proxy-<test>-<n>.flows` beside it. At
teardown it attaches `served_count` and `killed_count` through `record_property`.

## Running it

```sh
git clone https://github.com/WisewareOrg/WiseBenchManager.git
git -C WiseBenchManager checkout <tag>
uv sync --project WiseBenchManager --frozen
ln -s "$PWD/WiseBenchManager/.venv/bin/bench" ~/.local/bin/bench
uv sync --project WiseBenchManager/tools/mitmproxy --frozen
ln -s "$PWD/WiseBenchManager/tools/mitmproxy/.venv/bin/mitmdump" ~/.local/bin/mitmdump
git clone <the layer repository> WiseBenchManager/builder
git clone <the layer repository> WiseBenchManager/boards/<name>/checkout
```

The clone is the bench: `bench` finds it from where the package is installed, so the package must be
the editable install `uv sync` makes in the clone; a wheel or `uv tool install` puts it outside the
clone. The link puts `bench` on `PATH` without activating the venv. `builder/` and each
`boards/<name>/checkout/` are clones the bench builds and tests in, ignored by git; they are not
working trees to edit in. `bench run` and every run read `~/.config/wisebench/bench.env` (the
owner's file, never written by `bench`) itself before anything else, so a run started by hand has
the timer's environment, its values over the caller's; the file is `KEY=value` lines, blank
lines and `#` comments.

`uv sync --frozen` installs exactly the versions in `uv.lock`. The package's version is derived from
the checked-out tag by hatch-vcs when uv builds it; `run.json` carries that version.
Checking out another tag takes both syncs again, after the checkout: without the `tools/mitmproxy` one
a suite that uses `proxy` is a bench fault, or replays with the `mitmdump` of the tag before it.

mitmproxy has its own locked environment, the uv project `tools/mitmproxy/`, so that its pins never
set the runner's; the second link puts its `mitmdump` on `PATH`. The `proxy` fixture runs that
`mitmdump`, and reads the HAR and the flow file back with `tools/mitmproxy/flows.py` in the same
environment. No maintained tool prints a flow file's replay marks outside mitmproxy: its `hardump`
output carries no `is_replay`, holds HTTP flows only and is written at shutdown, and an addon of
ours inside mitmproxy is what ADR 0002 rev 1 rejects; so `flows.py` runs mitmproxy's own
`FlowReader` and prints one JSON line per flow.

Two facts from labgrid 26.0 are the contract between this runner and the layer's env file:

- The file's path comes from `--lg-env <path>` or the `LG_ENV` variable
  (`labgrid/pytestplugin/hooks.py`); no `-p` flag of ours is needed alongside it.
- A board's env file reaches the board through labgrid's coordinator, so it names the place:

  ```yaml
  targets:
    main:
      resources:
        RemotePlace:
          name: <board>
      drivers:
        SSHDriver: {}
  ```

- The `target` fixture requires a target named `main` in that file
  (`labgrid/pytestplugin/fixtures.py`); a config without one raises `UserError`.

That env file, and everything else naming this board, lives in the layer, not here.

### Boards, access and the layout

The clone holds, all ignored by git:

- `builder/`, the builder's clone of the layer, reused by every build;
- `boards/<name>/checkout/`, that board's clone of the layer, where its target suite runs;
- `boards/<name>/records/`, that board's records, and its `DISABLED` marker;
- `boards/<name>/env.yaml`, that board's labgrid env file, passed to its target suite as `LG_ENV`;
- `images/<commit>/<machine>/`, the marker that a commit's build passed for a machine, which is kept.

A board is a labgrid place of the same name, with a `machine` tag naming its type and, for a board
the CI tick tests, `ci` = `yes`. Create each place once, and the build place, which has no hardware:

```sh
labgrid-client -p <name> create
labgrid-client -p <name> add-match '<exporter>/<name>/NetworkService'
labgrid-client -p <name> set-tags machine=<machine> ci=yes   # ci=yes on one board per machine type
labgrid-client -p build create
```

A board's `env.yaml` is the access the bench has to it: `bench test` refuses a board whose file is
absent, and the tick skips it. The bench never writes the file. `bench` holds a board's place only
for the target suite, so an interactive user of the board waits in the same line.

A bench built before #92 more than one board has one `checkout/` and one `records/` in the clone.
Move `checkout/` to `builder/` and copy it to `boards/<name>/checkout/`, and move `records/` to
`boards/<name>/records/`. That layout's `records/queue.db` and `lock` are not read and may be
removed.

### The CI tick

`bench run` is started by a systemd user timer. It reads the merge queue once, from the first 50
entries of GitHub's GraphQL merge queue as the bench's GitHub App (`Check.merge_queue`), and for each
CI board whose `DISABLED` is absent and each entry that has a commit and does not yet carry that
board type's check, posts the check in progress (`Check.start`) and starts a CI run. It runs no git
and writes neither `DISABLED` nor the timer's state: a failed read of GitHub's API is an error line
and exit 2, and the next tick tries again (ADR 0003 rev 3).

`bench status --watch` is the view of one board, run from any directory; `b` and `B` show the next and
previous board whose `env.yaml` is in. It is a Textual app (ADR 0006 rev 1) with three tabs: Run
shows a run's stages and the selected stage's log, headed by bitbake's task progress while a build
runs; Queue lists the shown board's line in labgrid (the run that holds it, then those that wait);
History lists every run on disk. It follows the newest run, and shows a run from History or with
`[` and `]` in the same layout.

| Key | Does |
|---|---|
| `1` `2` `3` | Run on the newest run, Queue, History |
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
the ref as you type, and `Enter` starts a run as `bench test` does. `:remove` in Queue cancels the
reservation of the waiting run that was selected when the command line opened; the run that holds
the board is not removed. `:disable` stops the CI timer; a run in progress finishes. `:enable` asks
first, and `y` then `Enter` removes the shown board's `DISABLED` and starts the timer; any other
answer leaves the bench as it is. `:q` quits. Without a terminal the view prints a `BENCH ERROR`
line and exits 2.

On a timer, off the screen's thread, it reads the shown board's `records/*/bench.log`, each suite's
`report.jsonl` and `records/DISABLED`, and the timer's state from `systemctl --user`; the settings
file's `[run] unit` is read when it starts. A run is running while it has no result and its `run started` line names a
process (`pid=`) that is alive and started no later than that line, so a reused pid is not the run.
When several runs are running, the Run tab follows the one whose `name=` holds the board. While Queue shows, it reads the board's line
from labgrid's coordinator on a slower timer, and again after a change. It runs no git except the
`:run` preview. It starts runs and cancels reservations only through the same calls as `bench test`;
beside that, only `:enable` writes a file (it removes `DISABLED`), and only `:disable` and `:enable`
change the timer. Control characters in anything read are shown as text, and mouse reporting stays
off.

No maintained viewer reads the runner's markers or joins them to pytest-reportlog's outcomes, so the
view's rules and words are the runner's own, on Textual's widgets and keys. Bitbake shows its task
progress only on the terminal that ran the build, so the view reads bitbake's `NOTE:` lines from the
log.

### Installing `bench run`

In this clone, edit `contrib/bench-run.service`'s `ExecStart` (this clone's own `.venv/bin/bench`); rename both `contrib/bench-run.service` and
`contrib/bench-run.timer` to `<unit>.service`/`<unit>.timer` if the settings file's `[run] unit` is
not `bench-run`. `TimeoutStartSec` bounds one tick, which only starts runs, not a run.
`KillMode=process` keeps the runs a tick started running when the tick exits; stopping the unit
stops only the tick, and a run is stopped with `SIGTERM` to its process, which releases its labgrid
holds. Create `~/.config/wisebench/bench.toml` with `[github]` and `[run]` (see "What a layer
provides"). Write any variable a board's env file or a run needs into
`~/.config/wisebench/bench.env`, which `bench run` and every run read themselves. Link and start both
units straight from this checkout: `systemctl --user enable --now <this clone>/contrib/<unit>.service
<this clone>/contrib/<unit>.timer`. The labgrid coordinator and the exporter run the same way, from
`contrib/labgrid-coordinator.service` and `contrib/labgrid-exporter.service` (edit their paths
first; the exporter's configuration holds each board's resources): `systemctl --user enable --now
<this clone>/contrib/labgrid-coordinator.service <this clone>/contrib/labgrid-exporter.service`.
Both restart themselves. The coordinator listens on `127.0.0.1:20408` only, as its API has no
authentication, and keeps its state in its systemd state directory; a laptop reaches it with an
`ssh -L 20408:127.0.0.1:20408 <bench host>` forward.

A run that hits the bench's own failure, or that is killed with `SIGTERM`, writes `DISABLED` beside
its board's records. Clearing it is not something a run does itself: read `DISABLED`, then `:enable`
in `bench status --watch`, or by hand remove it and run `systemctl --user start <unit>.timer`. The run
that faulted is not started again; start it again after clearing `DISABLED`.

Replay recordings are made by hand, the only time a proxy reaches a real upstream:

```sh
<this clone>/tools/mitmproxy/.venv/bin/mitmdump --listen-host 127.0.0.1 --listen-port <port> --set hardump=<path>.har
```

Point a client at the running `mitmdump` as its HTTP(S) proxy and exercise whatever the set
should hold; what a recording keeps or drops is decided then, by whoever is recording, not by
this runner. mitmproxy generates its own CA at `~/.mitmproxy/mitmproxy-ca-cert.pem` on first
start; installing that CA on the board, so the board trusts the certificates the `proxy`
fixture's `mitmdump` presents, is the layer's precondition, not something this runner does.
