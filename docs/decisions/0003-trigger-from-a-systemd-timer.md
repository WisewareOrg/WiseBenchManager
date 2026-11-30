# 0003 — Start `bench run` from one systemd user timer, not a CI runner

**Status:** accepted
**Decided:** 2026-10-11 (the runner survey that founded this repository; built in WisewareOrg/WiseBenchManager#6 `bench run`)
**Rev:** 3

## Revisions

- **rev 3** — 2026-11-30 — the timer starts one tick for the whole bench, which only reads the merge
  queue and starts jobs, and there is no `flock`: exclusion is labgrid's (ADR 0005 rev 2; #92 more
  than one board); the choice of a systemd timer over a CI runner is unchanged, and the unit keeps
  its name, the settings' `[run] unit`.
- **rev 2** — 2026-11-16 — a tick takes a run queued by hand before the merge queue's entries, read
  from GitHub's GraphQL API, and the lock is the tick's alone; the timer is turned off with
  `systemctl --user stop`, never `disable` (ADR 0005 rev 1; #60 Queue behaviour; #24 `:enable` and
  `:disable`; #72 Queue tab shows the whole merge queue), and the lock, the records and `DISABLED`
  live in the WiseBenchManager clone that `bench` is installed from, whatever directory it starts in
  (#74 one-bench defect); the choice of a systemd timer under `flock` over a CI runner is
  unchanged.
- **rev 1** — 2026-10-29 — first written (WisewareOrg/WiseBenchManager PR #31 ADR 0001 as trade studies).

## Context

The merge queue's head is gated by a run on the one physical board, from the build host beside it.
Something has to notice that the queue has an entry, start a job for it, and get the verdict back to
GitHub. A job started by hand for an investigation (ADR 0005 rev 2) goes through the same
exclusion, labgrid's.

GitHub has a mechanism built for exactly this, and it is the obvious answer: a self-hosted Actions
runner listening for `merge_group`. It would select the entry, serialise jobs and report status
with no code of ours. Pulling the other way, it is a long-lived registered service on the build
host. What the choice is held to:

- Organisation policy forbids a long-lived registered CI runner on the build host.
- A maintained tool before code of our own, for the trigger and the mutual exclusion both.
- A hand job and a CI job never share a board.

## Decision

**A systemd user timer starts `bench run`, the CI tick, under the unit the settings' `[run] unit`
names.**

- Each tick reads the merge queue once and, for each CI board and each entry that lacks that board
  type's check, posts the check in progress and starts a job (ADR 0005 rev 2). With none, it exits.
- The tick holds no lock and builds nothing: a job waits in labgrid's lines, which are the exclusion,
  so two ticks, or a tick and a hand job, never share a board.
- The tick never writes `DISABLED` and never stops the timer; a job's own bench fault disables its
  board alone.
- Reading the merge queue is one call inside `Check`, so a different merge queue is a different read
  there.

## Alternatives considered

- **A self-hosted GitHub Actions runner on `merge_group`.** GitHub's own mechanism: entry selection,
  job serialisation and status reporting all for free, and no queue-reading code of ours. Rejected:
  it is a long-lived registered runner on the build host, which organisation policy forbids, and the
  timer and labgrid's reservations already give the trigger and the exclusion with tools the host runs anyway.

- **`stop`, not `disable`.** The timer is installed as a link to the checkout's unit file, so
  `disable` deletes that link and `start` by name then fails with "Unit does not exist". Rejected:
  re-linking by path before every start, and installing the unit by copy. `stop` on `<unit>.timer`
  leaves a run in progress (the `.service`) alone.
- **`:disable` only stops the timer; it does not write `DISABLED`.** `DISABLED` means the bench
  faulted, not that it was stopped. Rejected: also writing `DISABLED` with a reason such as
  "disabled by hand".

## Consequences

- **A merge-queue entry waits for the next tick** before a job is started for it, and then for its
  place in labgrid's lines.
- **Queue-entry selection is our code**, a GraphQL read kept behind one class, where an
  Actions runner would have done it for free.
- **A broken board does not stop the others.** A job's bench fault writes `DISABLED` beside that
  board's records, and the tick skips a board that has one; restarting is `:enable` in
  `bench status --watch`. The timer keeps running for the rest.
- **One history per board.** Every job's run is a folder in `boards/<name>/records/`.
- **A hand stop does not persist.** A user-manager restart or a reboot re-arms the timer.

**Premise that would reopen this:** the organisation's CI policy changing what may run on the build
host, which makes the Actions runner the pre-analysed alternative.
