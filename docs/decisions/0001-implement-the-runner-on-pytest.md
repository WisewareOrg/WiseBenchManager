# 0001 — Implement the runner on pytest, with labgrid's pytest plugin for the board and pytest-reportlog for the record

**Status:** accepted
**Decided:** 2026-12-03 (the runner survey that founded this repository, built in WisewareOrg/WiseBenchManager#2 core; rev 3 moved the suites into the layer's own environment, WisewareOrg/WiseBenchManager#124)
**Rev:** 3

## Revisions

- **rev 3** — 2026-12-03 — the suites run in the layer's own locked environment, under the
  WiseBenchManager the layer pins, not under the runner's interpreter; the run-level file names that
  version (WisewareOrg/WiseBenchManager#124 run each job under the candidate's own pinned WiseBenchManager).
- **rev 2** — 2026-11-30 — the env file handed to the target suite is the board's own
  `boards/<name>/env.yaml` (#92 run more than one bench board from one host).
- **rev 1** — 2026-10-29 — first written (WisewareOrg/WiseBenchManager PR #31 ADR 0001 as trade studies).

## Context

The runner takes a Yocto layer's ref to a verdict on one physical board: build it, put it on the
board, run the layer's checks on the host against the built artefacts and against the booted board,
and report. The checks need a harness, and two things pull on the choice.

First, **Yocto ships one.** oeqa's runtime tests are the native way to test an image, a layer's
custom `TEST_TARGET` controller is its documented extension point, and its `testresults.json`
already records each layer's commit. Any other harness gives that up.

Second, **a check has to own its own setup.** A check on a booted board needs state first — a
replay running, a service stopped, a file in place — and needs it undone after, and several checks
need the same state. A harness with no setup shared across checks by name and scope pushes every
such state into whatever drives it, so that driver changes with every new check. That is the defect
class this choice exists to remove.

The survey behind this choice scored ten candidates against the loop: build a ref, install over the
air, detect the booted slot, run tests host-side against the booted board, replay upstreams, record
with provenance, post a verdict, lock and schedule, and a self-test that can fail. **None closes the
loop**, so the question is not which product to adopt whole but which harness the glue is written
around. What it is held to:

- A check owns its setup and teardown, so the runner does not change when a check's needs change.
- Checks run host-side and reach the board over ssh; one board, no power control, no serial console.
- Every result lands in a machine-readable record, with whatever facts a check attaches to it.
- Python, the one language read in review here; a maintained tool before code of our own.

## Decision

**pytest is the harness, run in the layer's own locked environment.** Both suites are pytest,
and setup and teardown are fixtures. The runner, on the host, runs the job; the suites run under
the interpreter of the layer's own locked environment, with the WiseBenchManager the layer pins
supplying `proxy`, `bench_candidate` and the plugin. Three
maintained pieces carry the board, the record and a check's facts, and the runner's own plugin adds
only the fixtures none of them provides (`proxy`, `bench_candidate`):

- **labgrid's own pytest plugin and env file are the board.** The layer's env file names it and the
  runner hands it to the target suite with `--lg-env`, from the board's
  `boards/<name>/env.yaml`; the runner adds no board
  fixture of its own.
- **pytest-reportlog's JSON-lines report is the record**, with one run-level file of the runner's
  own beside it naming the WiseBenchManager version the suite ran under, the command line, the times and the exit status.
- **`record_property` is how a check attaches its facts**, and pytest-reportlog writes them.

## Alternatives considered

- **oeqa runtime tests.** The most Yocto-native route, and what a layer's test side already is.
  Rejected on the second force above: a case's setup is unittest's `setUp` inside its own class,
  with nothing shared across cases by name and scope, so a state several checks need is built by
  whatever drives them. As a custom `TEST_TARGET` controller
  it would make `testimage` change the board, fusing runner and layer into one tree, on a loader
  poky itself marks *"Don't base your targets on this code it will be refactored"*. Its record
  carries no dirty flag and no replay hash.
- **labgrid as the whole runner.** The closest fit on paper: a pytest plugin, `SSHDriver` for the
  transport, a `Strategy` state machine as the documented place for install, reboot and slot
  detection, fake drivers for a board-less self-test, and an active release line. Rejected because
  what it adds over its plugin is places, a coordinator, power and serial drivers and board
  strategies, none of which one board over ssh uses; it has no RAUC strategy, so that code is
  written either way. **Its pytest plugin and env file are
  kept as the board.**
- **pytest with a board transport of our own** (a plain fabric fixture for run, put, get and port
  forward). Less surface than labgrid, and the plan this runner started from chose it. Rejected:
  it re-implements what labgrid's plugin already does, maintained; the same holds for a record
  writer of our own over pytest-reportlog, and a test marker of our own over `record_property`.
- **LAVA, and KernelCI built on it.** The serious lab system: real scheduling, health checks,
  monthly releases, 21 deploy methods. Rejected on footprint and shape: a PostgreSQL, web, scheduler and worker stack wanting
  4 GB of RAM at minimum to run one board, scheduling nothing here needs; none of its deploy methods
  is an OTA install, so the install becomes a test-shell command; its test shell runs on the device,
  not host-side; its verdicts are notifications, not GitHub check runs. KernelCI adds its own
  pipeline for upstream kernel testing on top, heavier still and nothing more on the board side.
- **Yocto autobuilder.** The one candidate that builds a product image from a ref, and it schedules
  too. Rejected: a
  buildbot master and workers with a heavily customised config, its verdicts go to buildbot's UI,
  and its record is buildbot's log store.
- **Suites under the runner's interpreter** (rev 2 and earlier). Rejected: a layer cannot bring
  its own test packages, which cost meta-wisekiosk a hand-kept package directory, and a bump of the
  fixtures is not tested by the version it bumps to.
- **The whole job under the layer's pin.** Rejected: the host holds the places, writes `DISABLED`
  and posts with its own key, and moving that under code the candidate chooses needs either an
  environment built before any hold or a cross-version command line between the host and the pinned
  job.
- **Avocado.** A maintained, generic runner whose remote spawner runs tests over ssh — a real
  competitor to pytest as the harness. Rejected: labgrid ships its board integration as a pytest
  plugin, and `record_property` and pytest-reportlog are pytest's, so under Avocado the glue between
  board, check and record would be ours to write.
- **pytest-embedded.** pytest already, with a board model. Rejected: scoped to microcontrollers
  (ESP-IDF over serial and JTAG), with no Linux-over-ssh or OTA service.
- **Fuego.** Jenkins in a container with an ssh transport. Rejected: last release December 2020.

## Consequences

- **A new check is a test file and, at most, a fixture beside it, in the layer.** The runner does
  not change when a check's needs change, which is the whole point of the choice.
- **The loop's glue is ours.** Nothing surveyed closes the loop, so running the layer's hooks, the
  run-level file and the verdict post are code in this repository, each kept to a call into a
  maintained tool.
- **The suites run in the layer's own environment.** A layer's test helpers import what its own
  lock file ships, so a layer brings its own test packages and its own pytest; a layer that pins
  no WiseBenchManager has no `proxy` and no `bench_candidate`, and its target suite exits 4 on
  `--bench-candidate`, a bench fault.
- **labgrid is a pinned dependency, and its env file is the board's config.** The board's identity
  lives in a labgrid file beside `bench.toml`, not in `bench.toml` itself, because labgrid's plugin
  reads its own.

**Premise that would reopen this:** a check whose setup or teardown a fixture cannot express, or
labgrid's pytest plugin or pytest-reportlog ceasing to be maintained. A second board, power control
or a serial console is not that premise: each is more of labgrid inside the same harness.
