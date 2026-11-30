# 0003 — Start `bench run` from a systemd user timer per board, not a CI runner

**Status:** accepted
**Decided:** 2026-11-30 (WisewareOrg/WiseBenchManager #92 run more than one bench board from one host)
**Rev:** 3

## Revisions

- **rev 3** — 2026-11-30 — one timer per board, and the exclusion is the board held in labgrid, not
  an `flock`: a board is a labgrid place, `bench run --board <name>` is started by
  `bench-run@<name>`, holds the place only for the target suite, and a board's own run is found
  alive from its unit (ADR 0007 rev 1; #92 run more than one bench board from one host; #103 a
  board's env.yaml is its access gate). The choice of a systemd timer over a CI runner is
  unchanged.
- **rev 2** — 2026-11-16 — a tick takes a run queued by hand before the merge queue's entries, read
  from GitHub's GraphQL API, and the lock is the tick's alone; the timer is turned off with
  `systemctl --user stop`, never `disable` (ADR 0005 rev 1; #60 Queue behaviour; #24 `:enable` and
  `:disable`; #72 Queue tab shows the whole merge queue), and the lock, the records and `DISABLED`
  live in the WiseBenchManager clone that `bench` is installed from, whatever directory it starts in
  (#74 one-bench defect); the choice of a systemd timer under `flock` over a CI runner is
  unchanged.
- **rev 1** — 2026-10-29 — first written (WisewareOrg/WiseBenchManager PR #31 ADR 0001 as trade studies).

## Context

The merge queue's head is gated by a run on a physical board, from the build host beside it. Something
has to notice that the queue has an entry, start a run for it, keep a second run off the board while
one is going, and get the verdict back to GitHub. A run queued by hand for an investigation (ADR 0005
rev 2) goes through the same trigger and the same exclusion. The host drives more than one board, and
a run on one board does not hold up another.

GitHub has a mechanism built for exactly this, and it is the obvious answer: a self-hosted Actions
runner listening for `merge_group`. It would select the entry, serialise jobs and report status
with no code of ours. Pulling the other way, it is a long-lived registered service on the build
host. What the choice is held to:

- Organisation policy forbids a long-lived registered CI runner on the build host.
- A maintained tool before code of our own, for the trigger and the mutual exclusion both.
- A hand run and a queued run never share a board.

## Decision

**A systemd user timer per board starts `bench run --board <name>`; the board held in labgrid keeps
it to one run.**

- Each board has its own `bench-run@<name>` timer and service, and its own folder of records. Each
  tick takes the first entry of that board's queue of ADR 0005 rev 2: the oldest run queued by hand,
  else, for the board tagged `ci`, the first merge-queue entry GitHub has built, read from GitHub's
  GraphQL API. With none, it exits.
- A run holds its board's labgrid place only for the install and the target suite (ADR 0007 rev 1),
  so a run started by hand and the timer's run exclude each other on the board, and a build never
  holds a board. A hold under the board's own name found at the start of a tick is stale, because
  systemd runs one instance per board, and is released.
- Reading the merge queue is one call inside the one `Queue` class, so a different merge queue is a
  different read there.

## Alternatives considered

- **A self-hosted GitHub Actions runner on `merge_group`.** GitHub's own mechanism: entry selection,
  job serialisation and status reporting all for free, and no queue-reading code of ours. Rejected:
  it is a long-lived registered runner on the build host, which organisation policy forbids, and the
  timer and the hold already give the trigger and the exclusion with tools the host runs anyway.

- **One timer for every board, choosing a board per tick.** One unit, one tick, one place to stop.
  Rejected: a run on one board would hold up the tick for every other, and a fault could not stop
  one board without stopping all.

- **`flock` on a lock file beside the records, as before.** A kernel lock, freed when its holder
  dies, with no coordinator to restart. Rejected: it is per host and cannot name a board that a
  person, an agent and a run compete for, and it covered the whole run, so a board idled through the
  build.

- **`stop`, not `disable`.** The timer is installed as a link to the checkout's unit file, so
  `disable` deletes that link and `start` by name then fails with "Unit does not exist". Rejected:
  re-linking by path before every start, and installing the unit by copy. `stop` on `<unit>.timer`
  leaves a run in progress (the `.service`) alone.
- **`:disable` only stops the timer; it does not write `DISABLED`.** `DISABLED` means the bench
  faulted, not that it was stopped. Rejected: also writing `DISABLED` with a reason such as
  "disabled by hand".

## Consequences

- **A queue entry, merge-queue or queued by hand, waits for the next tick** before a run picks it
  up, and for the current job too if the board is held.
- **Queue-entry selection is our code**, a GraphQL read kept behind one class, where an
  Actions runner would have done it for free.
- **The bench stops itself.** The board's timer is the unit the bench's own failure stops, so a broken
  board does not keep failing on every tick; restarting it is `:enable` in `bench status --watch`.
- **One history per board.** Every run on a board, whatever started it, is a folder in that board's
  `records/`.
- **A hand stop does not persist.** A user-manager restart or a reboot re-arms the timer. After a
  fault the re-armed timer starts nothing, because every tick refuses on `DISABLED`.
- **A run is alive while its board's service is active**, not while a file is locked.

**Premise that would reopen this:** the organisation's CI policy changing what may run on the build
host, which makes the Actions runner the pre-analysed alternative.
