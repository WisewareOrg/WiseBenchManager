# Documentation index

Every tracked Markdown document is claimed by one row below, and wise-ci's `docs_index` check fails on
a document with no row or a row that names none. A document under a top-level dot-directory holds
machinery rather than documentation and has no row.

| Document | Guarantees | Excludes |
|---|---|---|
| [`../README.md`](../README.md) | What WiseBenchManager is now and where the removed bench runner is | A decision's rejected alternative (an ADR); how one function works (its docstring) |
| [`../CLAUDE.md`](../CLAUDE.md) | The rules an agent follows in this repository | A decision's rejected alternative (an ADR) |
| [`decisions/`](decisions/README.md) | Each decision with a rejected alternative, as a versioned ADR, with the rules for revising and citing one and the template a new ADR copies | A decision with no real alternative considered (belongs in a commit message) |
| [`../souschef/README.md`](../souschef/README.md) | What Souschef shows, how to run and configure it, what a pipeline has to tell it, and how it reads Jenkins | A page's layout (the code); the plan line's every field (its reader, `souschef/backend/internal/runs/run.go`) |
