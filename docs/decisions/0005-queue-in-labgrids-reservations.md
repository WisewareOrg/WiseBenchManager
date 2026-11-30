# 0005 — Queue in labgrid's reservations: a run is a plain process waiting in labgrid's lines

**Status:** accepted
**Decided:** 2026-11-30 (WisewareOrg/WiseBenchManager #92 more than one board, with #96 and #103)
**Rev:** 2

## Revisions

- **rev 2** — 2026-11-30 — the decision is now that labgrid's reservations are the only queue and a
  run is a plain background process waiting in labgrid's lines, first for the builder and then for
  its board; the SQLite table of rev 1 is gone (#92 more than one board; #96; #103).
- **rev 1** — 2026-11-16 — first written (#60 Queue behaviour; #23 Queue view; #72 Queue tab shows
  the whole merge queue; #74 one-bench defect): runs queued by hand in an SQLite table beside the
  records, one taken per tick before the merge queue's head.

## Context

The bench has more than one board, of more than one type, and one builder, so several things want
the same few resources: a build host that builds one image at a time, and boards that one run at a
time may use. Runs come from the merge queue and from people investigating, and a person may also
use a board directly through labgrid. Before this decision a run waited as a row in a table of our
own and the tick took one, so a second queue sat beside the one labgrid already keeps for its
places, and anyone using a board interactively had no place in the first.

What the choice is held to:

- A board is used by one holder at a time, whoever the holder is, interactive or a run.
- A maintained tool before code of our own, for the queue and the exclusion both.
- Organisation policy forbids a long-lived registered CI runner on the build host.
- A run that is waiting costs nothing but a process, and one that dies leaves nothing behind that
  stops the next.

## Decision

**labgrid's reservations are the only queue.** A run is a plain background process that `bench test`
or the CI tick starts detached, which waits in labgrid's lines: first for the place `build`, then
for its board's place.

1. **The line is labgrid's.** A run reserves a place with its priority (hand -1, CI -2; an
   interactive caller keeps labgrid's 0 and goes first), waits until the reservation is allocated,
   acquires the place, and releases it and cancels the reservation however it ends.
2. **The holder is named.** The run sets `LG_USERNAME` to `hand-<board>-<sha7>-<pid>` or
   `ci-<board>-<sha7>-<pid>` for itself and its children, its own process id keeping two runs of
   one commit apart, so the line, the coordinator and the watch view all name the run.
3. **One builder, one clone per board.** `builder/` is one persistent clone reused by every build,
   and each board has its own clone to test in. The folder `images/<commit>/<machine>/` is kept as the
   record that the commit's build passed for that machine, and a run whose image exists skips the
   builder's stages; the bench reads nothing in it.
4. **Cancelling is cancelling the reservation.** `:remove` in the watch view, or labgrid's own
   client, cancels a waiting run's reservation; the run sees it, removes its run folder and ends.
5. **Reading the line is the coordinator's own session.** `labgrid_adapter.py` drives labgrid's
   client session and its calls; no output of `labgrid-client` is parsed anywhere.
6. **The CI tick starts runs and nothing else.** One read of the merge queue, a check posted in
   progress and a run started for each CI board and each entry without that board type's check.

## Alternatives considered

- **A lock and registry of our own (the earlier multi-board design).** Rejected: it is a second
  registry of which board is held by whom beside the one labgrid's coordinator already keeps, and
  an interactive user of a board would not be in it.
- **Jumpstarter.** Rejected: sharing boards needs Kubernetes, and it would replace the labgrid the
  suites already use.
- **LAVA.** Rejected: its footprint is far larger than a bench of a few boards, and it has no OTA
  install method, as ADR 0001 found.
- **boardfarm3.** Rejected: it is built for routers and would replace labgrid's pytest plugin.
- **The SQLite table of rev 1, taken by one tick at a time.** Rejected: it is a second queue beside
  labgrid's, it knows nothing of an interactive holder, and it ran one run at a time for the whole
  bench.
- **A systemd unit instance per run or per board.** Rejected: systemd orders units, not holders of
  a place, so an interactive user of a board would have no place in the line, and a run's name and
  priority would live outside the line that orders it.
- **A job-queue tool (pueue, task-spooler, nq).** Rejected: each is a second scheduler beside
  labgrid's, and none knows which place a run needs.
- **A self-hosted GitHub Actions runner on `merge_group`.** Rejected: organisation policy forbids a
  long-lived registered runner on the build host.
- **Our own spool of files or a lock file per board.** Rejected: it is our code doing what the
  coordinator's reservations already do, with its own ids, ordering and exclusion.
- **Parsing `labgrid-client` output.** Rejected: the output is for people and changes between
  versions; the coordinator's own calls are the interface.

## Consequences

- **A coordinator restart ends every waiting run's reservation.** A waiting run then reports a
  bench fault and its board gets `DISABLED`; the runs are started again by hand or by the next tick.
- **A run killed with `SIGKILL` leaves its holds in place** until released by hand with
  `labgrid-client`; the next run for that place waits on them. No code recovers it.
- **A run that is waiting is a process,** one per run, however long the line is.
- **A bench fault disables only the board of the run that hit it,** and the tick never disables.
- **Interactive use of a board needs nothing from the bench:** it reserves the place as anyone does
  and the runs wait behind it.

**Premise that would reopen this:** labgrid's reservations no longer ordering holders of a place by
priority and age, or hand runs needing to start within seconds of an interactive release.
