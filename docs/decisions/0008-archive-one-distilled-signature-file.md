# 0008 — Archive BitBake's own signature files, packed together

**Status:** accepted
**Decided:** 2027-01-01 (the design study of WisewareOrg/WiseBenchManager#235 souschef)
**Rev:** 1

## Revisions

- **rev 1** — 2027-01-01 — first written (#235 souschef).

## Question

What does a build leave behind, so that Souschef can name the original causes of a rebuild
(SRS037<!-- Cause of each rebuild -->) and the dependencies between pieces of software
(SRS040<!-- Dependencies in either direction -->)?

BitBake knows both while it runs. Its console output names every step that ran, and so what was made
again, but nothing of causes or dependencies. Souschef reads Jenkins and never the machine that builds, so
whatever it is to know must be among the files that a run keeps in Jenkins. A cause is found by comparing
a build with an earlier one, so both have to have left it.

The criteria:

1. **Space:** how much each build adds to what Jenkins keeps.
2. **Sufficiency:** whether the causes and the dependencies can be told from it.
3. **Cost to a pipeline:** what each project has to add to its build, and to keep working, to write it.

## Options

- **BitBake's signature files as it writes them:** one file for each task, each packed by itself, with every
  variable and file that the task is made from, and the tasks it needs.
- **The same files unpacked and packed together:** their contents one after the other in one file, packed with
  zstd in a window large enough to find in one signature what it shares with another.
- **One file distilled from them by the pipeline:** for each task its hashes, the tasks it needs and a short
  digest of each input.

## Method

Testing on a real build: one build of a product for one kind of board was followed by the call of BitBake 2.8
that writes all signatures, in the pipeline itself. Its files were packed in each of the three ways and
weighed, and the second form was read by a trial reader. What can be told from each option was read in
BitBake's source and in the contents of the files.

## Evidence

Found on 2027-01-01 on a build of about 5,500 tasks. The files are 329 MB unpacked.

| Criterion | As BitBake writes them | Unpacked and packed together | Distilled by the pipeline |
|---|---|---|---|
| Space for each board and build | 69 MB | 3.3 MB with a window of 32 MB, 3.0 MB with 128 MB | 3.0 MB |
| Causes and dependencies | yes | yes | yes: a changed hash leads to the changed input by its digest, or to the needed task that changed |
| What an input was before and after | yes, the value of a variable | yes, the value of a variable | no, only that it changed |
| Cost to a pipeline | the call of BitBake, and the archiving | the same, and two lines of shell with a tool that BitBake needs anyway | the same call, and a program that knows the form of BitBake's signatures, with its tests, in each project |

A normal build leaves signatures for only some tasks: 450 of about 5,470, counted on 2026-12-31. Every option
therefore needs BitBake to be asked for all of them (`bitbake -S none`). In the pipeline that took 1 min 37 s,
with the distilling.

The trial reader took 2.4 s and about 210 MB of memory for the second form. Its hashes and needs were those of
the distilled file in 5,495 of 5,498 tasks; the files of the other three had been replaced by a later build.

## Decision

**A build leaves BitBake's own signature files, unpacked and packed together.** It takes a twentieth of the
space of the files as they are and hardly more than a distilled one. Against that one it wins on the cost to a
pipeline: a project adds a few lines of shell, and what the signatures look like inside is known in one place,
here. What is archived is also BitBake's own record, so a later question can be asked of builds that are
already kept. Both requirements can be met from it. Its form is stated in the [README](../../README.md).

Accepted with it:

- Souschef unpacks some 330 MB for each build it takes in, and needs a library for zstd, which Go's own does not
  have.
- A BitBake that writes its signatures in another form needs a change here. Until then Souschef shows causes
  and dependencies as not recorded.
- A project that wants causes has to add the call of BitBake to its pipeline, which makes each build longer by
  the time above. Without it, Souschef shows them as not recorded.

## Reopen if

Asking BitBake for all signatures makes a build noticeably longer than it did here, or reading them takes more
memory than the machine that runs Souschef can spare.
