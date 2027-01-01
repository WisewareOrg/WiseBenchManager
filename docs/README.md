# Documentation index

Every tracked Markdown document is claimed by one row below, and wise-ci's `docs_index` check fails on
a document with no row or a row that names none. A document under a top-level dot-directory holds
machinery rather than documentation and has no row.

| Document | Guarantees | Excludes |
|---|---|---|
| [`../README.md`](../README.md) | What Souschef shows, how to run, configure, copy and update it, what a pipeline has to tell it, and where the removed bench runner is | How it is built (`ARCHITECTURE.md`); a page's layout (the code) |
| [`../SECURITY.md`](../SECURITY.md) | Where to report a vulnerability, what Souschef protects, each threat with what stands against it, and what is left to the operator | How a requirement it names is checked (its verification item) |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | The parts of Souschef, where each interface is defined, how it works, and the reason where another way was rejected | What Souschef owes its users (`requirements/README.md`); a page's layout (the code) |
| [`../CLAUDE.md`](../CLAUDE.md) | The rules an agent follows in this repository | A decision's rejected alternative (`ARCHITECTURE.md`) |
| [`TESTING.md`](TESTING.md) | What each tier of tests covers here, what it runs on, and when it runs | The commands (the README); a requirement's test (its verification item) |
| [`CI.md`](CI.md) | Each check that runs on a change, what it enforces, and how to run it here | All that a shared check holds (its README in `WisewareOrg/wise-ci`); what a tier of tests covers (`TESTING.md`) |
| [`requirements/README.md`](requirements/README.md) | What Souschef owes the people who use it, how the requirements tree is laid out, and how it is checked | How Souschef provides it (`ARCHITECTURE.md`) |

There are no decision records: no decision here rests on a trade study. Where one does,
the organization's [ADR template](https://github.com/WisewareOrg/.github/blob/main/ADR-TEMPLATE.md) says how it is written.
