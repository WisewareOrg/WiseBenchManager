# 0007 — Hold the boards in labgrid's coordinator, not in a lock and registry of our own

**Status:** accepted
**Decided:** 2026-11-30 (WisewareOrg/WiseBenchManager #92 run more than one bench board from one host)
**Rev:** 1

## Revisions

- **rev 1** — 2026-11-30 — first written (#92 run more than one bench board from one host; #103 a
  board's env.yaml is its access gate).

## Context

One host drives several boards, and one build machine builds for all of them. A run on one board
must not hold up a run on another, and a build runs while a board is in use. Three kinds of actor
compete for a board: the boards' own runs, whether queued by hand or taken from the merge queue; a
person at a prompt; and an agent. Something has to name each board, say who holds it, and decide who
goes next, with an order that puts a person ahead of a run.

The pytest suites already reach a board through labgrid (ADR 0001 rev 1), so a labgrid coordinator is
a dependency the project already carries. What the choice is held to:

- A maintained tool before code of our own, for the registry, the holds and the order.
- The owner's access to a board is a file that survives a reboot and that no failure changes.
- A run holds its board only while it uses it, and a build holds no board.

## Decision

**labgrid's coordinator and exporter hold the boards and the build machine and decide who goes next;
the bench keeps the jobs.**

- A board is a labgrid place: its address is in the exporter's configuration, and its machine type
  and whether it is its type's CI board are tags on the place. The build machine is a place with no
  hardware.
- The coordinator and the exporter are systemd user units that restart themselves; the bench's units
  want them and start after them, and do not require them.
- Who goes next is the coordinator's reservation priority, two levels: a person or an agent at a
  prompt at labgrid's default, the boards' runs, queued by hand or from the merge queue, below it.
- A run reserves and holds its board only for the install and the target suite, after the build and
  the host suite. The build reserves the build machine's place through the layer's own build entry.
- Hand runs stay durable in the bench's own queue, never a blocking call that waits on a
  reservation.
- Access to a board is a file the owner puts in place and removes, not a hold in the coordinator.

## Alternatives considered

- **A lock and a board registry of our own.** An `flock` per board, a file of boards, and our own
  waiting and ordering. Rejected: it rebuilds the coordinator's registry, holds and priority order as
  code to maintain, and has no way for a person at a prompt to go ahead of a run.
- **Jumpstarter.** The same model of a place shared among clients. Rejected: sharing a board between
  hosts needs Kubernetes, and it would replace the labgrid that the suites already use.
- **LAVA.** Rejected by ADR 0001 rev 1 on its footprint and on having no over-the-air install
  method.
- **boardfarm3.** Rejected: it is built for routers, and it would replace labgrid's pytest plugin,
  which the suites use.
- **A coordinator hold as the access switch.** Rejected: a hold is lost on every coordinator restart,
  so access would fail open. A file survives a restart and a reboot.
- **A systemd unit per job, waiting on a reservation.** Rejected: queued jobs would be lost on a
  reboot.

## Consequences

- **A coordinator restart drops every hold mid-run.** The coordinator forgets who held a place when
  it loads, so a run in its install or target suite is un-held and another client may take the board
  under it. This is accepted; the bench units want the coordinator and do not require it, so a
  restart does not stop a run.
- **labgrid unreachable is the bench's fault, not the candidate's.** A run that cannot reach the
  coordinator writes `DISABLED` for its board, as any fault does.
- **A killed run can leave a place held.** The unit releases its board after the run, and a hold under
  the board's own name at the start of a tick is released as stale.
- **The coordinator and exporter are two more services to keep up**, and a board's address lives in
  the exporter's configuration, not in the bench.

**Premise that would reopen this:** the suites leaving labgrid, which removes the reason the
coordinator is already a dependency.
