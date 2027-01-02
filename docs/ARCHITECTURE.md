# Architecture

How Souschef is built, and why it is built that way. What it has to do is in the [requirements](requirements/README.md), how to
run it in the [README](../README.md), and what it protects in [`SECURITY.md`](../SECURITY.md).

## The parts

```mermaid
flowchart LR
  browser["Browser<br/>(the pages)"]
  provider["OpenID Connect provider"]
  jenkins["Jenkins"]
  bakery["bakery"]
  subgraph souschef["Souschef (one Go program)"]
    signin["signin"] --> web["web"]
    web --> live["live<br/>(memory: what goes on)"]
    web --> store["store<br/>(what is past)"]
    live --> store
    live --> upstream["upstream<br/>(reads only)"]
    web --> upstream
  end
  db[("PostgreSQL")]
  browser -->|"questions, one stream"| signin
  signin --> provider
  signin --> store
  upstream --> jenkins
  upstream --> bakery
  store --> db
```

Two containers run: Souschef, which keeps nothing on its own disk, and its database. Builds and tests need neither. If one stops,
they carry on, and Souschef catches up from Jenkins when it is back.

An unfinished run is served from memory and a finished one from the database. Both have the same type, so a run looks the same
once it is over. Logs and files stay in Jenkins and are passed on from there.

| Package in `backend/internal` | Owns |
|---|---|
| `upstream` | Reading Jenkins and bakery. Nothing else talks to them |
| `console` | Which step and stage of the pipeline wrote each line |
| `bitbake` | What a call of BitBake printed. It is the only reader of BitBake's output |
| `steps` | What a pytest session printed, and what Jenkins' test report adds to it |
| `runs` | One run as its builds and test runs: how each stands, its commit, what it waits for |
| `records` | The files that a build leaves: when each step ran, load, software, sizes, dependencies, and why something was made again |
| `limits` | How far a measured value is from its limits, and whether that stands out |
| `live` | The loops that read Jenkins and bakery, and everything that goes on |
| `store` | The database: its tables, saving a run, every question about the past, and the sign-ins |
| `web` | The addresses, and the stream that keeps a page current |
| `signin` | Who gets in. It stands in front of `web` |
| `words` | The names of tests, sets of tests and stages as the pages show them |
| `boundary` | The Go types of the contract, generated from it, and the few that join them |
| `mock`, `test` | The mock Jenkins and bakery, and a database for each test. No part of the product uses them |

`backend/cmd` puts these together from the settings. `frontend/` holds the pages: static files that the server hands out, drawn in
the browser from what it answers.

## Where each interface is defined

| Between | Defined in |
|---|---|
| The server and the pages | [`boundary/openapi.yaml`](../boundary/openapi.yaml). The Go types (`oapi-codegen`) and the pages' types and calls (`orval`) are generated from it and not tracked. The stream sends the same types |
| A pipeline and Souschef | The README, § [What the pipeline tells it](../README.md#what-the-pipeline-tells-it). `runs`, `steps` and `records` are the only readers |
| Souschef and its database | The numbered files in `backend/internal/store/migrations`, and the queries in `query` beside them. `sqlc` generates the Go code from both, untracked |
| The operator and Souschef | [`deploy/example.env`](../deploy/example.env), with the README's table of settings |

Four addresses are not in `openapi.yaml`. `/api/live` is the stream, which OpenAPI cannot describe: it sends the topics that are asked
for, `status`, `now` or `run:<job>/<run>`, each whenever it changes. `/download/…` gives a kept file, `/auth/…` signs in and out, and
`/healthz` says whether the program is up.

## Reading Jenkins and bakery

Nothing is inferred from a project's names. Four kinds of loop read, and none waits for another, so a slow run cannot hide that
Jenkins is gone. The times are set so that a change is on an open page within the time
SRS007<!-- What is running --> sets.

| Loop | How often | What it does |
|---|---|---|
| Probe | Every `period`, in at most `patience` (both in `live`) | The list of runs, the machines and the queue. It decides whether Jenkins answers |
| Follow | Once for each unfinished run, right after each probe | The console from where it stopped, the stages, the files. It saves the run when a part of it starts, ends or waits for something else |
| Intake | Every `period` | Takes each ended run into the database, one at a time, the oldest first. Every `relist` it lists all runs, to see what Jenkins has deleted |
| Caches | Every `restock`, while a page shows what goes on | Lists the files of each build cache and adds them up. Each cache is read by itself, so one that fails marks no other |

- **Follow comes right after the probe**, so that a run and the machines are of one moment. Otherwise a build that has just ended
  would be judged by what the machines did before, and the history would keep a wait that never was.
- **A run has one owner at a time**, and only the owner saves it: follow until the run's end is stored, and intake after that. Two
  writers that merge what they know would need a rule for every figure, and a late save could still undo a newer one. An owner
  starts from what is stored, and a figure that is known is never replaced by nothing.
- **A run is known by its job, its number and its start**, since a job that is made again counts from 1. In addresses it goes by
  its number, or by `<number>~<start in seconds>` once a newer run has the same number.
- **Deleted is only what a list lacks that Jenkins did give.** The mark goes again if a later list has the run. While Jenkins does
  not answer, no mark changes.
- **Which step failed comes from Jenkins' stage data** (the plugin `pipeline-rest-api`), because the console does not say it: the
  error of a failed step stands at the end of the pipeline, in no step. A failure that the pipeline itself catches is none.
- **The space of a build cache is the sum of its files.** bakery has a figure of its own, which can be older than 10 s.
- **The whole log is Jenkins' plain text**, passed through. Put together from the annotated console, the lines would stand by step
  and not in the order in which they were written.

## What a run is made of

A *part* is a build or a test run. Parts are found by the pipeline's plan, the stages, the calls of BitBake and the sessions of
pytest. `runs` gives each a key that is the same from before it starts: `<lane>.<step>` where the plan declares it, else
`<lane>.<stage>`. The run and the kind of machine alone never tell a part, since one run can hold several builds for one board.

- **A build ends when what it owns has ended**, even where a step in it has failed before. It owns its stage, up to the first
  session of pytest in it.
- **A test can call BitBake.** That is a build of its own, inside the test run, and is judged by BitBake alone.
- **What can no longer start is said at once** after a failed build. After a failed test run, the next part may still come, so it
  waits until Jenkins closes the lane.
- **What a part waited for is known only from watching.** Each change of it is saved as it happens. Where nobody watched, it is
  not recorded, and the page says so.
- **Not recorded is not zero.** What Jenkins or the pipeline did not tell is null in the database, in the contract and on the page.
- **The message of a commit is what Jenkins prints at a checkout**, kept once for each commit. Jenkins' list of changes is empty for
  the first build of a branch, and cuts the message at 72 characters. Kept beside each run, a run that only tests would have none.
- **A build's warnings are read from every line that the build owns**, not from its calls of BitBake: BitBake warns before it has
  said what it builds.
- **A figure that compares with an earlier run is shown once the run is over**, so that a page of what goes on shows nothing of
  the past.

`limits` is the one place that decides whether a measured value stands out, and the server decides it for everything else too.
The pages only draw it.

## Comparing builds

- **Made again** is software of which a step ran that makes an output the build caches can hold, or that leads to one. The list of
  those steps is in `records` once, and every figure uses it.
- **Why it was made again** is worked out from BitBake's own signature files when a run is taken in, and is kept. The build is
  compared with the latest one before it that did not leave the software unmade. So a second try names the change that set off
  the first.
- **Signatures are kept only as far back as a comparison can reach**, which `DropSignatures` works out. All of them, for good, would
  take up too much room. With a fixed number of builds, a row of failed ones could push out the one to compare with.
  Known limit: for a build that did not pass, the log can be silent about software that the caches did hold. The comparison then
  goes further back than it had to.
- **Sizes and versions of an image's software are kept summed**, beside the list of its packages. Summed for each question, the
  packages of every past image would have to be read, which is far more.

## The storage

PostgreSQL runs in a container of its own on a named volume. The storage is worked with as bakery does it: `pgx` with one pool,
numbered SQL migrations that the program runs at its start, and queries in SQL from which `sqlc` makes the Go code.

- **One save writes one run** with all that hangs on it, in one transaction. A cut leaves the run as it was, and intake takes it
  again.
- **What a question filters, orders or counts by is a column.** The rest of a part is one JSON value.
- **A project is the address of its source**, kept on the job, without the user and password in it. By the name of the job, the
  several jobs of one source would be several projects. By Jenkins' folder, one folder could hold several. On each run, a
  repository that moves would lose its history. The other side of it: a job that is pointed at another source takes its past runs
  along, so a new project gets a new job.
- **Migrations are run by `golang-migrate`.** After a cut in the middle of one, the operator clears the tool's mark by hand, as the
  README says; no figure is lost. Code of our own around the tool would do it by itself, for a case that is rare. A merged migration
  is never edited. One that brings figures which older runs lack marks these as incomplete, and intake reads them again as far
  as Jenkins has them.
- **The queries are SQL and not Go**, so that `sqlc` checks them against the tables. `sqlc` is a pinned program in `mise.toml`. As a
  tool of the Go module, all that it brings would stand in the product's `go.mod`.
- **A copy is made with `pg_dump`** and put back into a new database, which then takes the old one's place. A plain copy of the
  volume of a running database is not of one moment. Put back into the present database, it is refused once a newer table refers
  to an older one.
- **While it cannot be written**, figures stay in memory and are tried again in each round, and the pages say so. A save has `keepTime`,
  that of a run that has been read whole `wholeTime`, and a question of a page `askTime` (all in `store`). Souschef does not start without its database; the
  container starts it again until it can.
- **A run that the storage refuses for its data does not hold up the others.** The same data would be refused again, so the run is
  logged and left until Souschef starts again, and the pages name it.

## Signing in

`signin` answers first, and passes on only what belongs to a sign-in. Sign-ins are rows in the database under a hash of the cookie,
so a restart signs nobody out. Those that this process has seen are in its memory too. So somebody who is signed in stays so while the
database cannot be read, and the page can say what is wrong. The session library that bakery uses answers with an error whenever
a last use cannot be written, which would shut everybody out just then.

An open stream counts as use, and is cut when its sign-in ends.

## The pages

The pages are Svelte, built to static files. Each open page has one stream. It brings the state of Souschef itself to every page,
and what goes on or one run to those that show it. A page of the past asks once, and again when the stream says that the past has
changed; so a run that ends moves over by itself.

- **A page takes each part of a run it follows as a value of its own**, since every message of the stream replaces the run, and a value
  read from it would then change with each message.
- **What a running test prints has an address of its own**, asked while it is open. In the stream, the thousands of lines of a
  test that makes a build would go out to everybody who has the run open, with each change.
- **The links to Jenkins and bakery come from settings**, and lead to where Souschef itself reaches them where none is set. Jenkins
  has a setting for its own address, which Souschef cannot check, and bakery gives none. The server puts each link together
  whole, and a page never does.

## When something fails

| What fails | What is seen |
|---|---|
| Jenkins does not answer, or sends nonsense | The pages say so and since when, and keep what they last showed. The past can still be looked at |
| One run cannot be read | The others go on. It is named, and tried again |
| An archive is damaged | It counts as not recorded, and the log of Souschef says so |
| A download or a log breaks off | The connection is cut, so that the browser does not take a part for the whole |
| The database is full, read-only, slow or gone | What goes on is still shown to whoever is signed in. A page of the past that has shown something keeps it when a later question fails, and says that it cannot be read only where it has nothing to show |
| A build cache or bakery does not answer | Its last figures stay, marked as out of date |
| Souschef is stopped | What ended meanwhile is read from Jenkins, as far as Jenkins still has it. What a part waited for meanwhile is lost |
