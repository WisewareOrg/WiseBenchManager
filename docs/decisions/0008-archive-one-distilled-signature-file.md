# 0008 — Archive one small file distilled from a build's BitBake signatures

**Status:** accepted
**Decided:** 2026-12-31 (the design study of WisewareOrg/WiseBenchManager#235 souschef)
**Rev:** 1

## Revisions

- **rev 1** — 2026-12-31 — first written (#235 souschef).

## Question

What does a build leave behind, so that Souschef can name the outputs the build caches lacked
(SRS033<!-- What the build caches lacked -->), the original causes of a rebuild
(SRS037<!-- Cause of each rebuild -->) and the dependencies between pieces of software
(SRS040<!-- Dependencies in either direction -->)?

BitBake knows all three while it runs. Its console output gives only the number of lookups that failed,
and nothing of causes or dependencies. Souschef reads Jenkins and never the machine that builds, so
whatever it is to know must be among the files that a run keeps in Jenkins. A cause is found by comparing
a build with an earlier one, so both have to have left it.

The criteria:

1. **Space:** how much each build adds to what Jenkins keeps.
2. **Sufficiency:** whether the lookups that failed, the causes and the dependencies can be told from it.
3. **Cost to a build:** what has to change in a pipeline to write it.

## Options

- **BitBake's own signature files**, archived as they are: one file for each task, with every variable and
  file that the task is made from, and the tasks it needs.
- **One small file distilled from them:** for each task its hashes, the tasks it needs and a short digest of
  each input, and with them the outputs that were looked for and not found.

## Method

Testing on a real build tree, and extrapolation from it: the signature files that builds with BitBake 2.8
had left for one kind of board were counted and weighed, and 450 of them were distilled and packed. The
sizes for a whole build are extrapolated to its number of tasks. What can be told from each option, and
what a build has to do to write it, was read in BitBake's source and in the contents of the files.

## Evidence

Found on 2026-12-31, in the build tree of a product with about 5,470 tasks for each kind of board:

| Criterion | Signature files | Distilled file |
|---|---|---|
| Space for each board and build | about 41 MB (7.5 kB for each of 993 files) | about 1.5 MB (450 signatures gave 120 kB) |
| Causes and dependencies | yes | yes: a changed hash leads to the changed input by its digest, or to the needed task that changed |
| What an input was before and after | yes, the value of a variable | no, only that it changed |
| Lookups that failed | no, a signature does not say what was looked for | yes, the build adds them |
| Change to the build | a further call of BitBake that writes all signatures, and the archiving | the same call, a step that distils, and a hook where BitBake asks the caches |

A normal build leaves signatures for only some tasks: 450 of about 5,470. Both options therefore need
BitBake to be asked for all of them (`bitbake -S none`). How long that takes was not measured.

## Decision

**A build leaves one small file distilled from the signatures.** It takes about a twenty-fifth of the space,
which counts for every build that Jenkins keeps, and it is the only one of the two that can also name the
outputs the caches lacked. All three requirements can be met from it. Its format is stated in the
[README](../../README.md).

Accepted with it:

- Souschef names the input that changed, not its old and new value. For those a person looks into the
  source, or runs BitBake's own comparison where the signatures still are.
- A project that wants causes has to add the step that distils to its pipeline. Without it, Souschef shows
  them as not recorded.
- The format is an interface between repositories, so a change to it is a new version of it.

## Reopen if

Asking BitBake for all signatures makes a build noticeably longer, or the causes that the digests give turn
out to send people back to the signature files as a rule.
