# 0007 — Run the suites in the layer's own locked environment

**Status:** deprecated
**Decided:** 2026-12-03 (WisewareOrg/WiseBenchManager#124 run each job under the candidate's own pinned
WiseBenchManager)
**Rev:** 2

## Revisions

- **rev 2** — 2026-12-31 — deprecated: Jenkins replaced the bench runner and its code is removed (#240 remove the old bench runner); the decision is unchanged and holds for the code at the tag `v0.10.0`.
- **rev 1** — 2026-12-03 — first written (WisewareOrg/WiseBenchManager#124 run each job under the
  candidate's own pinned WiseBenchManager).

## Context

ADR 0001 rev 3 puts the checks on pytest, with fixtures and a plugin from WiseBenchManager. Which
interpreter runs those suites, and which WiseBenchManager supplies the fixtures, is a separate
choice: the host's, or the layer's.

## Decision

**The runner on the host runs the job; the suites run under the interpreter of the layer's own
locked environment**, with the WiseBenchManager the layer pins supplying `proxy`,
`bench_candidate` and the plugin.

## Alternatives considered

- **Suites under the runner's interpreter.** Rejected: a layer cannot bring its own test packages,
  which cost meta-wisekiosk a hand-kept package directory, and a bump of the fixtures is not tested
  by the version it bumps to.
- **The whole job under the layer's pin.** Rejected: the host holds the places and posts with its
  own key, and moving that under code the candidate chooses needs either an environment built before
  any hold or a cross-version command line between the host and the pinned job.

## Consequences

- **A layer brings its own test packages and its own pytest.** Its test helpers import what its own
  lock file ships.
- **A layer that pins no WiseBenchManager has no `proxy` and no `bench_candidate`.** Its target
  suite exits 4 on `--bench-candidate`, a bench fault.
- **The run-level file names the WiseBenchManager version the suite ran under.**

**Premise that would reopen this:** a layer whose suites cannot run in an environment the layer
locks itself, or a host-side step that must run under the layer's pinned code.
