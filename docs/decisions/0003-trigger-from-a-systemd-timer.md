# 0003 — Start the CI tick, `bench run`, from one systemd user timer, not a CI runner

**Status:** deprecated
**Decided:** 2026-12-20 (WisewareOrg/WiseBenchManager #58 a bench fault fails its check and moves on)
**Rev:** 5

## Revisions

- **rev 5** — 2026-12-31 — deprecated: Jenkins replaced the bench runner and its code is removed (#240 remove the old bench runner); the decision is unchanged and holds for the code at the tag `v0.10.0`.
- **rev 4** — 2026-12-20 — a bench fault no longer stops the timer or skips its board, and a CI job
  that ends in one completes its check as failure titled `bench fault`; only `:disable` stops the
  timer and `:enable` starts it (#58 a bench fault fails its check and moves on). The choice of a
  systemd timer over a CI runner is unchanged.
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
- **rev 1** — 2026-10-29 — first written (WisewareOrg/WiseBenchManager PR #31 ADR 0001 rev 2 as trade studies).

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
  with no `env.yaml` is skipped.
- The tick's unit is `Type=oneshot` with `KillMode=process`, so a job it started outlives it; a
  job is a plain detached process, not a unit of its own.
- GitHub is reached through PyGithub as the bench's GitHub App, for the merge-queue read and the
  check runs, rather than hand-written REST calls.
- Reading the merge queue is one call inside the one `Check` class, so a different merge queue is a
  different read there.
- A bench fault stops nothing: the timer runs on and no board is skipped. A CI job that ends in a
  bench fault completes its check as failure, titled `bench fault`, with its record's path, so the
  merge queue drops the entry; the re-queue, by Renovate or by hand, is the retry, testing a fresh
  merge group with a check of its own. The tick never starts an entry again once its type's check is
  on the commit. Only `:disable` stops the timer, and `:enable` starts it.

## Alternatives considered

- **A self-hosted GitHub Actions runner on `merge_group`.** GitHub's own mechanism: entry selection,
  job serialisation and status reporting all for free, and no queue-reading code of ours. Rejected:
  it is a long-lived registered runner on the build host, which organisation policy forbids, and the
  timer already gives the trigger with a tool the host runs anyway.

- **`stop`, not `disable`.** The timer is installed as a link to the checkout's unit file, so
  `disable` deletes that link and `start` by name then fails with "Unit does not exist". Rejected:
  re-linking by path before every start, and installing the unit by copy. `stop` on `<unit>.timer`
  leaves a run in progress (the `.service`) alone.
- **A bench fault stops the timer and closes its board (`DISABLED`)** until cleared by hand, so a
  broken bench does not fail every CI job it starts. Rejected: one board's fault stopped CI for every
  board. Of the 45 bench faults in the bench host's records on 2026-12-20 (WisewareOrg/WiseBenchManager
  #58 a bench fault fails its check and moves on, Evidence), 34 were cleared by hand, a median of 9
  minutes after, and the stop fixed none of them; about 15 to 20 had deterministic causes, many of
  them the candidate's or the layer's, misread as the bench's.
- **The bench starts a faulted entry again itself.** Rejected: the tick's only claim is the posted
  check, so a retry needs a second claim; about 15 to 20 of those 45 would have failed again at
  once; and the re-queue already retries, on a fresh merge group.
- **Leave a faulted CI job's check in progress.** Rejected: the entry holds its place until the
  queue's 6 h status-check timeout.
- **Complete it neutral, skipped or cancelled.** Rejected: a required check that is neutral or
  skipped passes, so the entry would merge untested; `cancelled` is a third state for every reader of
  the check, where `failure` and the title already say it.
- **Title the failed check with the fault's reason.** Rejected: the check runs on a public
  repository, and a reason can be free-form host text; the reason stays in the record.

## Consequences

- **A merge-queue entry waits for the next tick** before a job is started for it.
- **Entry selection is our code**, a GraphQL read kept behind one class, where an Actions runner would
  have done it for free.
- **Only a hand stops the timer.** A board broken for good fails the check of every CI job that
  reaches it until someone stops the timer with `:disable`, and a fault on one board stops
  CI for no other.
- **A hand stop does not persist.** A user-manager restart or a reboot re-arms the timer.
- **The user manager must outlive the login session** for a job to survive the tick, so
  `loginctl enable-linger` is a prerequisite.

**Premise that would reopen this:** the organisation's CI policy changing what may run on the build
host, which makes the Actions runner the pre-analysed alternative.
