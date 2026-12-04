# 0005 — labgrid is the only queue; a job is a process waiting in its lines

**Status:** accepted
**Decided:** 2026-12-04 (WisewareOrg/WiseBenchManager #102 bench exec)
**Rev:** 4

## Revisions

- **rev 4** — 2026-12-04 — a place is also held by `bench exec`, which runs a command under the
  hold: whoever holds a place runs in its tree, a hold is recorded so that a command run under
  it passes through, and exec reserves at priority 0 with no time limit (#102 bench exec).
- **rev 3** — 2026-12-03 — decision item 2's clone wording is trimmed to the per-place working
  tree (#105 one clone per project with a worktree per resource).
- **rev 2** — 2026-11-30 — labgrid's places and reservations are the queue, for the builder and for
  every board; `queue.db`, `take()`, the flock and `bench unqueue` go (#92 run more than one bench
  board from one host; #96 show and switch boards in the watch view; #103 a board's env.yaml is its
  access gate). Supersedes rev 1's SQLite hand queue and one-entry tick.
- **rev 1** — 2026-11-16 — first written (#60 Queue behaviour; #23 Queue view; #72 Queue tab shows
  the whole merge queue; #74 one-bench defect).

## Context

One host drives several boards of more than one type, and one build machine. The builder is the
one thing serialised: a build runs while a board is testing. CI, the owner and agents are different
actors competing for the builder and the boards, and a tool, not code of ours, decides who goes
next.

What the choice is held to:

- The least code we own, readable by a person first.
- A maintained tool before code of our own, for the queue, the exclusion and the priority.
- Priority between actors: a person at a prompt, then hand jobs, then CI.
- A board is accessed by one run at a time.

## Decision

**labgrid is the only queue. A job is a plain background process waiting in labgrid's lines: first
the builder, then its board.** The coordinator and exporter run as systemd user units with
`Restart=always`. A board is a place with `machine=` and, for the one board of each type that CI
uses, `ci=yes` tags; the builder is a place `build` with no hardware. Reservations with a priority
are the queue: a person or an agent at a prompt 0, labgrid's default; hand jobs −1; CI −2.

1. **`labgrid_adapter.py` is the bench's one interface to labgrid** and the only module that calls
   its internals: wait in a place's line, hold it, release it and cancel the reservation; read tags,
   holders and waiters. A job is named for what it is, and the name is its labgrid user.
2. **A job holds the builder for its build, bundle and host suite, and its board only for the
   target suite.** An image that exists, or `--skip-build`, skips the builder. Each place has its
   own working tree, used only by whoever holds that place (a job, or `bench exec`), and finished images are kept by
   commit and machine: reuse and an audit trail.
3. **A job holds a place for at most six hours at a time,** and waiting in a line is not counted.
   Overrunning is the bench's fault, as a timeout was before. `bench exec` has no limit: it holds
   for the command's whole life.
4. **Cancelling a job is cancelling its reservation.** The waiting process sees it and exits. A
   job that reaches a board that went `DISABLED` or lost its `env.yaml` while it waited also exits,
   writing nothing more. A job ended while it waits, by a signal or by losing the coordinator, ends
   the same way; only a job that holds a place can fault.
5. **CI is one board per type.** `bench run`, started by one timer, reads the merge queue once and,
   for each CI board, skips entries that already carry that type's check, posts the check in
   progress and starts a job. The posted check is the claim. Each type posts
   `<check> (<machine>)`, and the layer's ruleset requires every one.
6. **Access is the board's `env.yaml`,** there or not. The owner grants it with `cp` and revokes it
   with `rm`; nothing the bench does writes it. A bench fault writes the board's `DISABLED`, which
   never decides access.
7. **The live run on a board is the record with no result line whose name holds the board's
   place.** labgrid lets one owner hold a place, so there is at most one.

8. **`bench exec <place> -- <command>` runs the command holding the place, and a command already
   under that hold passes through.** Whoever takes a place through the bench, a job or `bench exec`,
   writes its process id to `<state>/holds/<place>` before anything runs under the hold and removes
   it before release. An exec passes straight through, with no second reservation, iff that record
   exists and its process is an ancestor of the caller; it then runs the command in the place's tree
   and replaces itself with it. Otherwise it reserves at priority 0, like a person at a prompt,
   wherever it is called from, including a different place inside a CI job. The record is the
   bench's own because labgrid has no reentrant hold: it refuses to acquire a place that is already
   acquired, even by the same owner, and knows a holder only as `<host>/<user>`, which one OS user
   cannot tell apart.

## Alternatives considered

- **Keep `queue.db` and the timer, one entry per tick.** Rejected: a queue we maintain by hand, and
  one lock over the build and the test keeps every board waiting on every build.
- **A systemd unit per job.** Rejected: systemd standing in for a queue, with no priority between
  actors.
- **A job-queue tool: pueue, task-spooler, nq.** Rejected: one queue swapped for another, a second
  scheduler beside the one that already owns the boards.
- **A self-hosted GitHub Actions runner.** Rejected: organisation policy forbids a long-lived
  registered runner on the build host (ADR 0003 rev 3).
- **Jumpstarter, LAVA, boardfarm3** as the boards' manager. Rejected: Jumpstarter shares a lab
  through Kubernetes; LAVA's footprint is large and it has no over-the-air install; boardfarm3 is
  built for routers.
- **One checkout per board shared by build and tests.** Rejected: a board's jobs then wait for each
  other's builds. A worktree or build folder per job is rejected for the cost of a cold build each.
- **Deleting an image after use.** Rejected: it loses reuse and the audit trail.
- **A labgrid hold as the access switch, or labgrid's `allow`.** Rejected: a hold is lost on every
  coordinator restart and `allow` is runtime only. Permission guards in the agent's tooling are rejected too: the
  gate is cooperative, a file, and plain ssh from another machine stays outside it.
- **A command under `bench exec` runs in the caller's working directory.** Rejected: the command
  then runs outside the held place's tree, at a commit the hold knows nothing of.
- **Pass through on the coordinator's answer alone.** Rejected: labgrid knows a holder only as
  `<host>/<user>`, so every shell of one OS user looks like the holder.
- **Pass through when the caller's directory is inside the place's tree and labgrid shows the place
  held.** Rejected: it gives the tree to a sibling terminal that holds nothing, and turns a
  holder's descendant that left the tree into a wait on its own ancestor.
- **An inherited file descriptor or `flock` as the marker.** Rejected: it is lost across a process
  that closes descriptors, and a lock held by the holder is not readable as who holds it.
- **An inherited environment marker.** Rejected: a variable leaks into every process a job starts
  instead of staying with the hold.
- **Two CI boards of one type sharing CI.** Rejected: it needs a claim between them that the posted
  check does not give.

## Consequences

- **Tests run a real `labgrid-coordinator`;** nothing labgrid-shaped is faked. The device end is a
  stand-in whose answers a test scripts, and labgrid's own scheduling is labgrid's to test.
- **A coordinator restart drops every hold and reservation.** A waiting hand job is lost; a running
  job's place is released under it.
- **A reboot drops waiting jobs** without disabling their boards, which is accepted. A job holding a
  place when the host goes down is a bench fault.
- **A holder killed outright (SIGKILL, the OOM killer) keeps its places,** which belong to its
  name; its hold record stays until the next holder overwrites it. Every job behind it waits until `labgrid-client -p <place> release --kick`, or a coordinator
  restart, frees them.
- **A cancelled job leaves its record with no result line.**
- **A CI job that ends without a verdict** (a bench fault, a cancel, a closed board, a coordinator
  restart, a reboot) leaves its check in progress. The tick does not start that entry again for that
  type. The PR leaves the merge queue at the queue's status-check timeout, or when it is removed and
  queued again.
- **The Queue tab lists labgrid's reservations of the builder and of the board whose name is the
  board's,** which carry a job's name, or for `bench exec` its caller's labgrid user, and creation time and no ref or pull request title.
- **A job's labgrid name is not unique:** two hand jobs of one commit on one board share it.
- **A tick that fails starts nothing and writes no `DISABLED`:** it belongs to no board, and the next
  tick tries again.

**Premise that would reopen this:** a bench with more boards of one type than one CI board serves;
labgrid dropping reservations or priorities.
