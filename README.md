# WiseBenchManager

A generic pytest hardware-in-the-loop runner for over-the-air updated boards. It takes a git ref of a
Yocto layer through build and test to a verdict, and it knows nothing about the application the board
runs — installing a candidate on the board is the layer's own job, through its own fixture. Design
decisions are in [`docs/decisions/`](docs/decisions/README.md).

## Commands

```sh
bench run --board <name>       # on a timer: take one entry -- the oldest run queued by hand, else,
                               # for a board tagged ci, the first built merge-queue entry -- build
                               # it, run the suites (the layer's own fixture installs it on the
                               # board, which the run holds in labgrid for the target suite); a
                               # merge-queue entry's pass or fail is reported to GitHub, a run
                               # queued by hand posts nothing; if the bench itself broke, post
                               # nothing and stop the board's timer
bench test --board <name> <ref> [-C <dir>] [--set <name>] [--skip-build] [-- <pytest args>]
                               # by hand, for investigations: queue a run of <ref> on a board and
                               # return; the board's next `bench run` takes it; --set names a replay
                               # set for tests that use one; --skip-build tests the board as it
                               # already is, with no build and no install
bench unqueue --board <name> <id>
                               # remove a run queued by hand that `bench run` has not taken yet
bench status --watch           # a board's run in progress, what waits to run, and every run on disk;
                               # b / B switch boards
```

`bench` acts on the clone of this repository it is installed from, from whatever directory it is
started in. Each board has its own folder in the clone, `boards/<name>/`, with its own queue and
history: `checkout/` (the layer, built and tested from), `records/` (every run, `queue.db`,
`DISABLED`) and `env.yaml` (the board's access file, see "More than one board"). `--board` names the
folder; a name that is not one exits 2. `bench test` runs nothing. It resolves the ref to a commit in
the board's checkout, queues the run in the board's `records/queue.db`, and prints `queued <id> <sha>
place <n>`: the id for `bench unqueue`, the commit the run will build, and its place among the runs
queued by hand on that board. A ref that does not resolve to a commit exits 2 and queues nothing. A
board's `bench run` takes the oldest run queued by hand before the first merge-queue entry GitHub has
built, one entry per start; to run one now, `systemctl --user start bench-run@<name>.service`.
A run queued by hand posts nothing, and its record reads `kind=test ref=<as typed>`. Once taken, an
entry cannot be removed (ADR 0005 rev 2).

`bench test` does not fetch `origin`: it resolves the ref in the board's checkout, which refreshes
`origin/*` on every idle tick. For a branch pushed since, run `git fetch origin <branch>` in
`boards/<name>/checkout/` first. With `-C <dir>` the ref resolves in `<dir>` (`~` is expanded, a relative path is
taken against the caller's directory) and the commit is fetched from it into the board's `checkout/` as objects
only, no ref and no `FETCH_HEAD`; an unpushed commit is queueable. Nothing checks that `<dir>` is
the same project. In the watch, `:run -C <dir> <ref>` previews the commit in `<dir>` and fetches on
`Enter`.

A queued run builds the commit resolved when it was queued -- unless `--skip-build`, which skips the
build, `bundle` and the host suite entirely -- and refuses a dirty tree when it starts. A built run's
target suite gets that commit as the `bench_candidate` fixture's value; a layer's own fixture installs
it on the board, and the first target-suite test asserts the booted board's `/etc/buildinfo` names that
commit. A `--skip-build` run's target suite gets `bench_candidate` `None` instead, and runs against the
board as it already is; its record carries an explicit `skip_build` field, and such a run is never
evidence for a review or an investigation, both of which need a build. A merge-queue run never skips
the build (ADR 0005 rev 2). Arguments after `--` reach pytest unchanged; the record lists the tests
that ran, whatever a layer's own tests recorded against them, and the exact command line.

## The job

1. `precondition` hook — the bench is in a known state; the layer's own command, run first.
2. `build` and `bundle` hooks — the layer's own commands, run in the checkout of the ref under test.
3. `host_suite` — pytest on the pipeline host against the built artefacts, before anything is installed.
4. `target_suite` — pytest against the board, with the board's `env.yaml` as labgrid's env file and the
   built commit as the `bench_candidate` fixture's value. The run reserves the board's labgrid place,
   waits for it, and holds it from here to the end of the suite, so the build and the host suite hold
   no board. A layer's own session fixture reads the commit and installs it on the board, through the
   layer's own update procedure, before any test in the suite runs.
5. Verdict — for a merge-queue entry, one GitHub check run via `Check.post`, naming the verdict and
   the report path; for a run queued by hand, the record alone.

`--skip-build` skips steps 2 and 3 entirely; step 4 then gets `bench_candidate` `None`.

A failing hook or test is the candidate's failure and, for a merge-queue entry, is posted. An error
in a fixture or the precondition is the bench's failure: a `DISABLED` marker is written in the board's `records/`, the board's
timer is stopped, nothing is posted. Not reaching labgrid is the bench's failure too. pytest's own
setup/call distinction is what tells the two apart: a fixture erroring during setup or teardown is
never read as the candidate's test failing.

## What a layer provides

The runner reads `bench.toml` from the board's checkout, and only its `[hooks]` and `[tests]`; a
`[github]` table in it is ignored. Board identity is never in it — see "Running it".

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

The bench's own settings, `[github]`, are read from `~/.config/wisebench/bench.toml`,
a file `bench` never writes:

```toml
[github]
repo        = "owner/name"
app_id      = 123456
private_key = "/path/outside/the/tree/app.pem"
check       = "bench"
```

`[github]` names the GitHub App `bench run` posts a verdict through: `repo` the layer's
own repository, `app_id` the App's id, `private_key` a filesystem path to the App's PEM-encoded
private key outside any tree (`~` is expanded), `check` the check run's name stem. A CI board's check
is named `<check> (<machine>)`, `machine` being its place's tag, and the layer's ruleset lists each
one as a required check. `Queue` builds a `Check` from the table whenever a board tagged `ci` reads
the merge queue -- its `bench run` on every tick, and `bench status --watch` while it shows -- so a
settings file without the table fails those reads, a run queued by hand included; a board not tagged
`ci`, `bench test` and `bench unqueue` never read it. `Check` raises if any of the four is missing.
A CI board leaves out a merge-queue entry whose commit already carries a check run of its own name,
in progress, passed or failed, so it never answers an entry twice; an entry waits in the queue until
each type's check is in.

For a merge-queue entry, `bench run` calls:

```python
Check(repo, app_id, private_key, check).post(sha, conclusion, title, summary)
```

creating one completed check run on `sha` with `conclusion` `"success"` or `"failure"`, `title`
the one-line verdict and `summary` the report directory path.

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
`BENCH_SET`, `BENCH_MACHINE` (the board's `machine` tag) and `BENCH_PRIORITY` (`-1`, the labgrid
priority a run reserves at, for a build entry that reserves the build place) in its environment, output appended to that run's `bench.log`; its exit status is pass
or fail. The suites are ordinary pytest directories, run under the runner's own interpreter, so a
layer's test helpers may import only labgrid, pytest, pytest-reportlog, tenacity, the standard
library and whatever the layer's own `pythonpath` adds. The checkout's own `pyproject.toml`
`addopts` never reach that run. mitmproxy is not among them, yet the `proxy` fixture and `mitmdump`
serve the layer the same way: the fixture runs `mitmdump` from mitmproxy's own environment, and
`mitmdump` is on `PATH` for recording (see "Running it").

The board comes from labgrid's own pytest plugin and the board's `env.yaml` — a target named `main`, a
`RemotePlace` naming the board's place, an `SSHDriver` — pointed at with `--lg-env`; the runner adds no fixture of its own for the board itself. The fixtures the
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
directly. Run on its own, outside the runner, the plugin writes no record and prints no `bench:`
line.

`bench.log` holds every hook's and suite's output, and every test's output, passing or failing:
the suites run with `--capture=tee-sys` and `PYTHONUNBUFFERED=1`, so a line is in the log as it is
printed. The runner's own lines start `bench: <ISO time> ` and sit on their own line:

- `run started kind=<test|run> ref=<ref>`, with ` pr=<n>` (the PR its queue entry names) for a
  merge-queue run;
- `stage <name> started`, then `passed`, `failed` or `error`, for `checkout`, `precondition`,
  `build`, `bundle`, `host_suite`, `target_suite` and, when the result is posted, `posted`;
  `stage <name> skipped` for `build`, `bundle` and `host_suite` of a `--skip-build` run;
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
it never reaches `run.json`. `bench test` itself never opens one. `bench run` adds
the verdict for a merge-queue entry.
A per-item credit map is not built. The `proxy` fixture attaches the recording's sha256 through
`record_property` under the key `recording_sha256`, and writes mitmdump's combined stdout and
stderr to `proxy-<test>-<n>.log` beside that suite's `report.jsonl`, one file per fixture use, with
the flow file `served()` and `killed()` read back at `proxy-<test>-<n>.flows` beside it. Outside the
runner both go under pytest's own `tmp_path` and no record is left. At teardown it attaches `served_count` and `killed_count` through `record_property`.

## Running it

```sh
git clone https://github.com/WisewareOrg/WiseBenchManager.git
git -C WiseBenchManager checkout <tag>
uv sync --project WiseBenchManager --frozen
ln -s "$PWD/WiseBenchManager/.venv/bin/bench" ~/.local/bin/bench
uv sync --project WiseBenchManager/tools/mitmproxy --frozen
ln -s "$PWD/WiseBenchManager/tools/mitmproxy/.venv/bin/mitmdump" ~/.local/bin/mitmdump
```

The clone is the bench: `bench` finds it from where the package is installed, so the package must be
the editable install `uv sync` makes in the clone; a wheel or `uv tool install` puts it outside the
clone. The link puts `bench` on `PATH` without activating the venv. `bench run` reads
`~/.config/wisebench/bench.env` (the owner's file, never written by `bench`) itself before anything
else, so a run started by hand has the timer's environment, its values over the caller's; the file is
`KEY=value` lines, blank lines and `#` comments.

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

### More than one board

A board is a labgrid place (ADR 0007 rev 1) and a folder in the clone, `boards/<name>/`. The two
carry the same name. The coordinator and the exporter run as systemd user units from
`contrib/labgrid-coordinator.service` and `contrib/labgrid-exporter.service`, which restart
themselves; the exporter's configuration holds each board's address. Create each place once, and tag
it:

```sh
labgrid-client -p <name> create
labgrid-client -p <name> add-match '<exporter>/<name>/NetworkService'
labgrid-client -p <name> set-tags machine=<machine> ci=yes   # ci=yes on one board per machine type
labgrid-client -p build create                               # the build machine: no hardware
```

`machine` names the board's type; a run passes it to the layer's hooks as `BENCH_MACHINE`, and a CI
board names its check `<[github] check> (<machine>)`. `ci=yes` marks the one board of its type that
reads the merge queue: a board without it never does. Each CI board answers its own type's check, so
a merge-queue entry must pass on every type, and a board leaves out an entry that already carries its
check.

Make a board's folder and clone the layer into it:

```sh
mkdir -p WiseBenchManager/boards/<name>
git clone <the layer repository> WiseBenchManager/boards/<name>/checkout
```

`boards/<name>/checkout/` is the board's checkout, the one it builds and tests, ignored by git; it is
not a working tree to edit in. `boards/<name>/records/` is made by the first run.

**Moving the board of a bench that had one.** Before the first run on this version, move the bench's
folders into the folder of the board's new name:

```sh
mkdir -p boards/<name>
mv checkout records boards/<name>/
```

A bench holds nothing else per board.

**Access.** A board is accessible while `boards/<name>/env.yaml` is there. It is the board's labgrid
env file, naming its place:

```yaml
targets:
  main:
    resources:
      RemotePlace:
        name: <name>
    drivers:
      SSHDriver: {}
```

Grant with `cp <file> boards/<name>/env.yaml` and revoke with `rm boards/<name>/env.yaml`; `bench`
never writes or removes it. `bench-run@<name>` does not start without it, `bench run` by hand does
nothing without it, the target suite takes its labgrid env from it alone, and the watch view lists
only boards that have it. A run queued by hand for a board without it is queued and waits, and runs
once the file is back. A fault writes the board's `DISABLED` and never changes access. The gate is
cooperative: plain `ssh` to a board from another machine is not stopped by it.

**Who goes next.** A person or an agent at a prompt reserves a board at labgrid's default priority
(0); a board's runs, queued by hand or from the merge queue, reserve at `-1`, so the person goes
first. A run holds its board only for the install and the target suite. The build holds the `build`
place, reserved by the layer's own build entry at `BENCH_PRIORITY`, so a build runs while a board is
in use and a build started by hand queues for it too. A killed run leaves its holds behind; the
unit's `ExecStopPost=` releases the board and `build`, which succeeds only for a place held under the
board's own name, so another run's build is never freed. A hold under the board's own name at the
start of a tick is stale, because systemd runs one instance per board, and is released. A coordinator
restart drops the holds of a run in progress (ADR 0007 rev 1).

Three facts from labgrid 26.0 are the contract between this runner and a board's env file:

- The file's path comes from `--lg-env <path>` or the `LG_ENV` variable
  (`labgrid/pytestplugin/hooks.py`); no `-p` flag of ours is needed alongside it.
- A `RemotePlace` is usable by the user that holds the place, named by `LG_USERNAME`; the unit sets
  it to the board's name.
- The `target` fixture requires a target named `main` in that file
  (`labgrid/pytestplugin/fixtures.py`); a config without one raises `UserError`.

Everything else naming a board's application lives in the layer, not here.

The runner is cloned on the pipeline host and run from its clone at a tag; the record names the
tag. `bench run --board <name>` is started by the board's `bench-run@<name>` systemd user timer and
holds the board's labgrid place only for the target suite. It asks `Queue.take()` for one entry: the
oldest run queued by hand, else, for a board tagged `ci`, the first merge-queue entry GitHub has
built, read from the first 50 entries of GitHub's GraphQL merge queue as the bench's GitHub App
(`Check.merge_queue`), whose verdict it posts as a GitHub check run (`Check.post`). A waiting run
queued by hand starts only when `take()` succeeds -- on a CI board, when that read of the merge queue
succeeds too: a `git fetch` fault or a failed read of GitHub's API writes `DISABLED` as on any tick,
before the hand entry runs (ADR 0005 rev 2).

`bench status --watch` is the view of all of it, run from any directory. It is a Textual app
(ADR 0006 rev 1) of one board at a time, named in a box at the left of the bottom bar, with three
tabs: Run shows a run's stages and the selected stage's log, headed by bitbake's task progress while a
build runs; Queue lists what waits (the running run, the runs queued by hand, then, for a board
tagged `ci`, every merge-queue entry its check has not answered); History lists every run on disk.
It follows the newest run, and shows a run from History or with `[` and `]` in the same layout. It
opens on the first board, in name order, whose `env.yaml` is in, and lists only such boards; without
one it prints a `BENCH ERROR` line and exits 2.

| Key | Does |
|---|---|
| `b` `B` | show the next, the previous board |
| `1` `2` `3` | Run on the newest run, Queue, History |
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

Anything that changes a board is a typed command, and acts on the board shown. `:run [-C <dir>] <ref>` shows Queue, previews
the ref as you type, and `Enter` queues it. `:remove` in Queue removes the run queued by hand that
was selected when the command line opened. `:disable` stops the run timer; a run in progress
finishes. `:enable` asks `Enable <name>?` first, and `y` then `Enter` removes `DISABLED` and
starts the timer; any other answer leaves the board as it is. `:q` quits. Without a terminal the view prints a
`BENCH ERROR` line and exits 2.

On a timer, off the screen's thread, it reads the shown board's `records/*/bench.log`, each suite's
`report.jsonl`, `records/DISABLED`, and `systemctl --user` for whether `bench-run@<name>.service`
is active (the run is alive) and `bench-run@<name>.timer` is. While Queue shows, it reads the queue
on a slower timer, and again after a change, and asks the board's place for its tags the first time.
It takes no lock and runs no git itself. It reads and changes the queue only through `Queue`, the same entry point as `bench test` and
`bench unqueue`; beside that, only `:enable` writes a file (it removes `DISABLED`), and only
`:disable` and `:enable` change the timer. Control characters in anything read are shown as text,
and mouse reporting stays off.

No maintained viewer reads the runner's markers or joins them to pytest-reportlog's outcomes, so the
view's rules and words are the runner's own, on Textual's widgets and keys. Bitbake shows its task
progress only on the terminal that ran the build, so the view reads bitbake's `NOTE:` lines from the
log; and it asks systemd whether a board's run is alive rather than who holds a lock.

### Installing `bench run`

In this clone, edit `contrib/bench-run@.service`: the paths in `ConditionPathExists=` (this clone's
`boards/%i/env.yaml`, absolute), `ExecStart=` and the two `ExecStopPost=` lines (this clone's own
`.venv/bin/bench` and `.venv/bin/labgrid-client`), and `TimeoutStartSec` (comfortably longer than one
build-and-test cycle, the wait for the board included -- `RuntimeMaxSec` has no effect on a
`Type=oneshot` service; `TimeoutStartSec` is what bounds one). The unit sets `LG_USERNAME=%i`, which
names the board as the holder to labgrid; `Wants=` and `After=` the two labgrid units mean a
coordinator restart does not stop a run. Edit the two labgrid units' paths and the exporter's
configuration file likewise. Create `~/.config/wisebench/bench.toml` with `[github]` (see "What a
layer provides"). Link and start the labgrid units, then each board's timer, straight from this
checkout:

```sh
systemctl --user enable --now <this clone>/contrib/labgrid-coordinator.service \
    <this clone>/contrib/labgrid-exporter.service
systemctl --user link <this clone>/contrib/bench-run@.service <this clone>/contrib/bench-run@.timer
systemctl --user enable --now bench-run@<name>.timer
```

A bench that ran as the single `bench-run` unit stops and disables it first, and removes its link.

A run that hits its own failure, or that `TimeoutStartSec` kills with `SIGTERM`, writes
`DISABLED` beside the board's records and stops that board's timer. Clearing it is not something
`bench run` does itself: read `DISABLED`, then `:enable` in `bench status --watch`, or by hand remove
it and run `systemctl --user start bench-run@<name>.timer`. The run that faulted is not queued again;
queue it again after clearing `DISABLED`. If the reason is a database error, remove the board's
`records/queue.db` as well; the runs queued by hand in it are lost.

Replay recordings are made by hand, the only time a proxy reaches a real upstream:

```sh
<this clone>/tools/mitmproxy/.venv/bin/mitmdump --listen-host 127.0.0.1 --listen-port <port> --set hardump=<path>.har
```

Point a client at the running `mitmdump` as its HTTP(S) proxy and exercise whatever the set
should hold; what a recording keeps or drops is decided then, by whoever is recording, not by
this runner. mitmproxy generates its own CA at `~/.mitmproxy/mitmproxy-ca-cert.pem` on first
start; installing that CA on the board, so the board trusts the certificates the `proxy`
fixture's `mitmdump` presents, is the layer's precondition, not something this runner does.
