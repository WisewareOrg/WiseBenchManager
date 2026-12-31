# Souschef

A read-only web view of the Yocto builds and board tests Jenkins runs, with what the build produces (images, caches). It reads Jenkins and bakery and writes nothing to either. Continuous integration does not depend on it: if it is down, builds and tests carry on.

## Run it

```
SOUSCHEF_ENV_FILE=/path/to/souschef.env souschef/start.sh
```

`start.sh` installs (at the repository root) and builds if needed, then serves on `127.0.0.1:18090` (the container listens on all interfaces). `example.env` lists the settings. All of them are environment variables; the server reads them and the browser never sees them.

| Variable | Meaning | Default |
|---|---|---|
| `JENKINS_URL`, `JENKINS_USER`, `JENKINS_PASSWORD` | Jenkins, read access | required |
| `JENKINS_PUBLIC_URL` | Jenkins as the browser reaches it ("Open in Jenkins") | `JENKINS_URL` |
| `BAKERY_URL` | bakery as the server reaches it; unset hides cache data | unset |
| `BAKERY_PUBLIC_URL` | bakery as the browser reaches it | `BAKERY_URL` |
| `BAKERY_ORG`, `BAKERY_PROJECTS`, `BAKERY_DEV_LOGIN` | the org to read, its projects (default all), `1` to sign in with the instance's dev login | |
| `HISTORY_DEPTH` | builds read per job | 30 |
| `SOUSCHEF_DATA_DIR` | where finished builds are kept between restarts | `data` (`/data` in the image) |
| `SOUSCHEF_PAGES_URL` | the server the pages come from, for the Go server in front of it | required by the Go server |
| `SOUSCHEF_RECORDS_DIR` | a folder of `<job>/<number>/<lane>.tar.gz` for runs that archived none | unset |
| `WATCHED_POLL_MS`, `IDLE_POLL_MS` | how often Jenkins is read while someone is looking, and while nobody is | 3000, 30000 |
| `HOST`, `PORT` | listen address | `127.0.0.1`, `18090` |

The container (`Dockerfile`, base image pinned by digest, the node version `mise.toml` pins) is built from the repository root, `docker build -f souschef/Dockerfile -t souschef .`, and runs as 1000:100 on a read-only root filesystem and keeps its data only in the volume at `/data`. `/healthz` says whether the app itself is up, whatever Jenkins and bakery are doing.

## What it shows

A Jenkins run has no page. Its stages become **builds** (the BitBake work of an image stage) and **test runs** (one pytest session each), listed and addressed on their own and linked to each other:

- **Bench**: each machine and what it is doing, a timeline, and where each target stands.
- **Builds** and **Tests**: lists, then a page for one build or one test run. A test run shows its tests as a tape, the failures with their reasons, and the output of the selected test as it is printed. A finished build shows its time, recipes, image and setup when the build handed over a record (below).
- **Images**: the files builds archived, with how the image fared on the tests of its own run.
- **Caches**: what bakery holds and how builds used it.

The side list groups a running run's parts, what has finished, what is running and what is still to come.

## What the pipeline tells it

Souschef reads facts from Jenkins and does not infer them from names. Three things come from the pipeline.

1. **The plan.** As the first thing a run does it prints one console line, `bench-plan {...}`, declaring for each lane (a parallel branch: a board type, a variant) its steps in order:

   ```
   bench-plan {"v":2,"lanes":[{"lane":"a","steps":[
     {"id":"build","kind":"build","label":"Build","runs_on":"builder"},
     {"id":"unit","kind":"test","label":"Unit tests","runs_on":"builder","after":["build"]}]}]}
   ```

   `kind` is `build` or `test`; `label` is what the page calls the step; `runs_on` is the Jenkins agent label it needs; `after` lists the steps it follows (default: the one above). Unknown fields are ignored. Steps are matched to what ran by order within each kind. A run that declares nothing is shown under what Jenkins and pytest call things; a version 1 line (`lanes[].board`, `parts`) still reads.
2. **Test results.** pytest output on the console, and Jenkins' JUnit report once the suite has finished (it names every test and its time).
3. **What a build leaves.** BitBake's console output names every task with its time, the layers and what the cache lacked, so a build page needs nothing from the pipeline (the `timestamps` option must be on). What is in the image, and processor and memory use, come from files the pipeline archives as `records/<lane>.tar.gz`: Yocto's `buildstats`, `buildhistory/images` and the `latest` files of `buildhistory/packages`, all of them text. A run that archived none says so.

   ```groovy
   sh '''
       mkdir -p records
       cd build
       { ls -d "tmp-$MACHINE/buildstats" buildhistory/images; find buildhistory/packages -name latest; } |
           tar czf "../records/$MACHINE.tar.gz" -T -
   '''
   archiveArtifacts artifacts: "records/${MACHINE}.tar.gz", allowEmptyArchive: true
   ```

## How it works

`backend/` is a Go server in front of the one the pages come from. It reads each finished build once, holds what it did in memory, answers what the pages ask about builds and caches, and passes every other request on.

One background loop reads Jenkins (the annotated console from a byte offset, the stage data, agents, queue) and holds the result in memory; requests read from there and never wait on Jenkins. It runs every 3 s while someone is looking and every 30 s otherwise. Changes are pushed to the browser over one event stream. A finished build is written to the data directory once (view, stage data, console, test report, record) and not asked for again; a restart loads it from disk. When Jenkins stops answering, the last data stays on screen with a notice saying what is unreachable and how old the data is.

BitBake's progress is read behind one boundary (`src/lib/parse/bitbake-source.ts`), so a source that reads BitBake's own event log can replace the console reader.

## Develop

`souschef/` is an npm workspace of the repository: one lock, at the root, and `node_modules` at the root.

```
npm ci                                  # at the repository root
cd souschef
npm test                                # unit tests
npm run check                           # svelte-check
node scripts/compare-with-jenkins.mjs   # compares the running app with Jenkins itself
sh scripts/ci-pages.sh                  # opens every page in a browser against a mock Jenkins and bakery
```

Unit tests read real excerpts of console logs, with names replaced, under `tests/fixtures/`.
