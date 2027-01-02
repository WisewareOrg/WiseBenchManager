# Testing

What each kind of test covers here, and when it runs, for the tiers that the organization's
[software development plan](https://github.com/WisewareOrg/.github/blob/main/PROCESS.md) names. Each fact is proven once,
at the lowest tier that can show it.

| Tier | Where | What it alone shows | Runs |
|---|---|---|---|
| Unit, Go | `*_test.go` beside each package in `backend/internal` | What a text, an archive or a set of values comes to; in `store`, what a question about the past answers on a real database; in `live`, what it holds of a mock Jenkins and bakery that change; in `web`, what a browser is answered; in `signin`, who gets in, also after a restart or without the storage | On every change, measured |
| Unit, TypeScript | `*.test.ts` beside the file in `frontend/src` | What a function of the pages gives | On every change, measured |
| Integration, Go | `backend/cmd/*_test.go` | What only the parts together can show, as the program puts them together: Jenkins and bakery change, and the right thing is at an address or on the stream in time | On every change, measured |
| Integration, pages | `*.spec.ts` beside the page in `frontend/src` | What a person sees for given answers | On every change, measured |
| Contract | None is kept | The real Jenkins and bakery cannot run on GitHub, so nothing checks the mocks' answers against theirs by itself. A comparison made by hand, which the pull request records, is no check: no gate reads it | Never |
| System | `frontend/tests/system` | The built pages on the built server, in front of the mock Jenkins and bakery | On every change, in the `pages` job, not measured |

What belongs where:

- **A rule about values** is tested at the package that holds it, never through the whole server.
- **A figure on a page** is not worked out again in the page's test, which only asks whether the page shows what it was given.
- **What stands out** is decided by the server and tested there. The page's test asks whether it is drawn that way.

What they run on:

- **PostgreSQL is real, never a mock.** `TEST_DB_URL` names a server, and each test makes a database of its own there. The
  [README](../README.md) gives the command that starts one. Without it the tests fail; they do not skip.
- **Jenkins and bakery are a mock**, `backend/internal/mock`, that a test changes while Souschef reads it.
- **Time is a mock clock** in the tests of the whole server and, where time counts, of `live`, `web` and `signin`, so ten seconds or a day pass at once.
  Real time passes only while the database hangs or is slow to save, and where Souschef runs as a program of its own.
- **For the pages, the server is a mock**, `frontend/tests/support`. Its bodies have the types generated from the contract, so
  a change of the contract breaks the compile. A page that asks for something the test gave no answer for fails.
