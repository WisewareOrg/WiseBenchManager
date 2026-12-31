# Documentation index

Every tracked Markdown document is claimed by one row below, and wise-ci's `docs_index` check fails on
a document with no row or a row that names none. A document under a top-level dot-directory holds
machinery rather than documentation and has no row.

| Document | Guarantees | Excludes |
|---|---|---|
| [`../README.md`](../README.md) | What WiseBenchManager is, what a layer provides it, how a job runs, how to operate the bench, and the entry point to every other document | A decision's rejected alternative (an ADR); how one function works (its docstring) |
| [`../CLAUDE.md`](../CLAUDE.md) | The rules an agent follows in this repository: what the code may not know, how it is built, how decisions are made and how changes land | What the runner does for a layer (`../README.md`); a decision's rejected alternative (an ADR) |
| [`decisions/`](decisions/README.md) | Each decision with a rejected alternative, as a versioned ADR, with the rules for revising and citing one and the template a new ADR copies | A decision with no real alternative considered (belongs in a commit message) |
| [`../tests/README.md`](../tests/README.md) | The test tiers: where each fact is proven, what each tier runs and proves, and what it may not do | What the runner does (`../README.md`); a test's own assertion (the test) |
| [`../souschef/README.md`](../souschef/README.md) | What Souschef shows, how to run and configure it, what a pipeline has to tell it, and how it reads Jenkins | A page's layout (the code); the plan line's every field (its reader, `souschef/src/lib/analyse.ts`) |
| [`../collector/README.md`](../collector/README.md) | The `build-records` commands, the record's schema, and what the collector never does (fail a build, load a class from a pickle) | How BitBake writes its event log (BitBake's own documentation) |
