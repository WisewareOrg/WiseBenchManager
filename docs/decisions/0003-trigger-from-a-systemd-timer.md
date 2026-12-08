# 0003 — Start the CI tick, `bench run`, from one systemd user timer, not a CI runner

**Status:** accepted
**Decided:** 2026-11-30 (WisewareOrg/WiseBenchManager #92 run more than one bench board from one host)
**Rev:** 3

## Revisions

- **rev 3** — 2026-11-30 — `bench run` is the CI tick for every CI board, started by the one timer
  and returning once it has started its jobs; the `flock` goes, because labgrid's places keep a
  board to one run (ADR 0005 rev 2; #92 run more than one bench board from one host). The choice of a
  systemd timer over a CI runner is unchanged.
- **rev 2** — 2026-11-16 — a tick takes a run queued by hand before the merge queue's entries, read
  from GitHub's GraphQL API, and the lock is the tick's alone; the timer is turned off with
  `systemctl --user stop`, never `disable` (ADR 0005 rev 1; #60 Queue behaviour; #24 `:enable` and
  `:disable`; #72 Queue tab shows the whole merge queue), and the lock, the records and `DISABLED`
  live in the WiseBenchManager clone that `bench` is installed from, whatever directory it starts in
  (#74 one-bench defect); the choice of a systemd timer under `flock` over a CI runner is
  unchanged.
- **rev 1** — 2026-10-29 — first written (WisewareOrg/WiseBenchManager PR #31 ADR 0001 as trade studies).

## Context

The merge queue's head is gated by a run on each type of physical board, from the build host
beside them. Something has to notice that the queue has an entry, start a job for each board type
and get the verdict back to GitHub. A run queued by hand for an investigation goes through labgrid
like any other job (ADR 0005 rev 5).

GitHub has a mechanism built for exactly this, and it is the obvious answer: a self-hosted Actions
runner listening for `merge_group`. It would select the entry, serialise jobs and report status
with no code of ours. Pulling the other way, it is a long-lived registered service on the build
host. What the choice is held to:

- Organisation policy forbids a long-lived registered CI runner on the build host.
- A maintained tool before code of our own, for the trigger.
- A hand job and a CI job never share a board; labgrid keeps that (ADR 0005 rev 5).

## Decision

**One systemd user timer starts `bench run`, the CI tick.**

- Each tick reads GitHub's merge queue once. For every CI board it skips an entry that already
  carries that board type's check, posts the check in progress and starts a job, then exits. A board
  with no `env.yaml` or with `DISABLED` is skipped.
- The tick's unit is `Type=oneshot` with `KillMode=process`, so a job it started outlives it; a
  job is a plain detached process, not a unit of its own.
- GitHub is reached through PyGithub as the bench's GitHub App, for the merge-queue read and the
  check runs, rather than hand-written REST calls.
- Reading the merge queue is one call inside the one `Check` class, so a different merge queue is a
  different read there.

## Alternatives considered

- **A self-hosted GitHub Actions runner on `merge_group`.** GitHub's own mechanism: entry selection,
  job serialisation and status reporting all for free, and no queue-reading code of ours. Rejected:
  it is a long-lived registered runner on the build host, which organisation policy forbids, and the
  timer already gives the trigger with a tool the host runs anyway.

- **`stop`, not `disable`.** The timer is installed as a link to the checkout's unit file, so
  `disable` deletes that link and `start` by name then fails with "Unit does not exist". Rejected:
  re-linking by path before every start, and installing the unit by copy. `stop` on `<unit>.timer`
  leaves a run in progress (the `.service`) alone.
- **`:disable` only stops the timer; it does not write `DISABLED`.** `DISABLED` means the bench
  faulted, not that it was stopped. Rejected: also writing `DISABLED` with a reason such as
  "disabled by hand".

## Consequences

- **A merge-queue entry waits for the next tick** before a job is started for it.
- **Entry selection is our code**, a GraphQL read kept behind one class, where an Actions runner would
  have done it for free.
- **The bench stops itself.** The timer is the unit a bench fault stops, so a broken bench does not
  keep failing on every tick; restarting it is `:enable` in `bench status --watch`. One timer serves
  every board, so a fault on any board stops CI for all of them until then.
- **A hand stop does not persist.** A user-manager restart or a reboot re-arms the timer. After a
  fault the re-armed timer starts nothing on the board that faulted, because it is `DISABLED`.
- **The user manager must outlive the login session** for a job to survive the tick, so
  `loginctl enable-linger` is a prerequisite.

**Premise that would reopen this:** the organisation's CI policy changing what may run on the build
host, which makes the Actions runner the pre-analysed alternative.
