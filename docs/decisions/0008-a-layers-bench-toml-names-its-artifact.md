# 0008 — A layer's bench.toml names its artifact; the bench keeps it

**Status:** accepted
**Decided:** 2026-12-08 (WisewareOrg/WiseBenchManager#127 the bench caches every build itself)
**Rev:** 1

## Revisions

- **rev 1** — 2026-12-08 — first written (WisewareOrg/WiseBenchManager#127 the bench caches every
  build itself).

## Context

A job that finds its commit's image kept does not build again (ADR 0005 rev 4). That needs a kept
image that exists and is the build's, and someone has to put it there. The runner knows nothing of
the application, so it cannot know which file a build makes; the layer knows, and the bench owns
where images are kept, the cache by commit and machine, the skip, and handing the image to the
board phase. What the choice is held to:

- The layer does not learn where the bench keeps images, and the state folder's layout is fixed.
- A kept folder is a build's own output: never empty, never one commit's folder holding another
  build's files.
- Nothing a layer does for the cache is needed to prove the cache; a layer that does nothing for
  it still has its image kept.

## Decision

**The layer's `bench.toml` names its artifact, as a CI archive step names the files it archives;
the bench keeps it.**

- `[image] files` lists paths relative to the builder's tree, `{machine}` replaced by the job's
  machine.
- After the `bundle` hook the bench copies each named file into the kept folder under its
  basename, following symlinks. A name that is absolute or leaves the tree, is not a file, or
  shares a basename with another fails the job as the candidate's failure, and nothing is kept.
- The kept folder, `images/<commit>/<machine>/`, is made whole and renamed into place once the
  host suite has passed. A job whose kept folder is not empty does not build; an empty one is
  removed under the builder's hold and the commit is built again.
- The board phase's target suite is handed the kept folder as `BENCH_IMAGE_DIR`. The builder phase
  is handed no image folder, and the layer installs from what the target suite is handed (ADR 0004
  rev 1).

## Alternatives considered

- **The layer writes `BENCH_IMAGE_DIR`.** Rejected: the layer then knows where the bench keeps
  images, and a layer that writes nothing there leaves an empty folder that reads as a kept image,
  which skipped every later build of the commit.
- **The bench captures what the `bundle` hook changed, by inode ctime.** Rejected: a commit
  rebuilt in a tree that already holds its output changes nothing, so the capture is only logs and
  cache with no bundle in it, and that folder is kept as complete and the commit stays stuck.
- **The bench keeps nothing, and builds and tests in one workspace per board.** Rejected: the
  state folder's layout, a builder tree apart from each board's checkout, is fixed, and a board's
  jobs would wait for each other's builds.
- **Parse the commit's `bench.toml` at the skip and require every named file in the kept folder.**
  Rejected: the bench writes a kept folder whole, every name checked before the copy and the rename
  atomic, so the check guards a state that cannot occur, and it is a second reading of the names
  that has to agree with the first.
- **The bench finds the image itself, by globbing the tree.** Rejected: which file is the image is
  application knowledge.

## Consequences

- **Every job needs `[image]`, `--skip-build` included.** A commit without it, such as a layer
  commit from before the table, ends as a bench error: `DISABLED` is written and the timer is
  stopped, like a missing `[hooks]`.
- **A layer that names the wrong file fails its own job** as the candidate's failure, in the
  `bundle` stage, rather than leaving a folder that skips later builds.
- **A kept folder is trusted when it is not empty.** A procedure that prunes single files out of
  kept folders would break that.

**Premise that would reopen this:** the bench changing what a kept folder holds for a commit (its
layout or naming), or a procedure that prunes single files out of kept folders.
