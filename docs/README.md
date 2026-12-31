# Documentation index

Every tracked Markdown document is claimed by one row below, and wise-ci's `docs_index` check fails on
a document with no row or a row that names none. A document under a top-level dot-directory holds
machinery rather than documentation and has no row.

| Document | Guarantees | Excludes |
|---|---|---|
| [`../README.md`](../README.md) | What Souschef shows, how to run and configure it, what a pipeline has to tell it, how it reads Jenkins, and where the removed bench runner is | A page's layout (the code); the plan line's every field (its reader, `backend/internal/runs/run.go`) |
| [`../CLAUDE.md`](../CLAUDE.md) | The rules an agent follows in this repository | A decision's rejected alternative (an ADR) |
| [`TESTING.md`](TESTING.md) | What each tier of tests covers here, what it runs on, and when it runs | The commands (the README); a requirement's test (its verification item) |
| [`requirements/README.md`](requirements/README.md) | What Souschef owes the people who use it, how the requirements tree is laid out, and how it is checked | How Souschef provides it (the README) |
| [`decisions/`](decisions/README.md) | Each decision with a rejected alternative, as a versioned ADR, with the rules for revising and citing one and the template a new ADR copies | A decision with no real alternative considered (belongs in a commit message) |
