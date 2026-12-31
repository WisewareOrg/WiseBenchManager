# Souschef: first version

A read-only SvelteKit (TypeScript) app that shows Jenkins builds and board runs, and bakery's caches. CI does not depend on it. It writes nothing to Jenkins or bakery.

## Start it

```
SOUSCHEF_ENV_FILE=/path/to/souschef.env souschef/start.sh
```

`start.sh` runs `npm ci` and `npm run build` if needed, then serves on `127.0.0.1:18090`. `example.env` lists the variables. The server reads these; the browser never sees them.

| Variable | Meaning |
|---|---|
| `JENKINS_URL`, `JENKINS_USER`, `JENKINS_PASSWORD` | Jenkins, read access |
| `JENKINS_PUBLIC_URL` | optional, target of "Open in Jenkins" (default `JENKINS_URL`) |
| `BOARD_LABEL_PREFIX` | agents with a label starting like this are board benches (default `board-`) |
| `HISTORY_DEPTH` | builds read per job (default 30) |
| `BAKERY_URL`, `BAKERY_ORG`, `BAKERY_PROJECTS` (optional, default every project), `BAKERY_DEV_LOGIN=1` | bakery; leave `BAKERY_URL` out to hide cache data |

Development instance: `http://127.0.0.1:18092` (see the end of this report).

Commands from `souschef/`: `npm test`, `npm run check` (svelte-check), and `node scripts/compare-with-jenkins.mjs` with the Jenkins variables set (compares the running app with Jenkins itself).

## Views, and where each number comes from (first version; superseded by "Design round" below where they differ)

**Now (`/`, live).**
- Agents and boards: Jenkins `/computer/api/json` (state, labels, current executable) and `/queue/api/json` (what waits, and why).
- Running builds: for each, the console is parsed (see below) and shown as stages, plus BitBake progress: phase, setscene done/total, tasks done/total, the tasks compiling now with elapsed time, share found in cache, warnings and errors.
- Recent builds: the history rows.

**Run (`/runs/<job>/<n>`, live while running).**
- Stage strip, status and timing come from Jenkins `wfapi/describe`. The steps inside each stage come from the console's `[Pipeline]` markers.
- A step that shows BitBake output (recognised by content, not by command) gets the BitBake panel. A step that shows pytest output gets the test panel:
  - With `-v --capture=tee-sys`, each test is a row with its outcome, timing and its own output, live (the open test is marked running). Failures carry the pytest failure section.
  - Without `-v` (builds 1 to 3), pytest names no tests. The panel then shows one row per test file with a dot per test, plus each failure section with its message.
- Every step links to its raw log (`/runs/<job>/<n>/log?stage=&step=`), and the whole console is one link away.
- Archived files with size and download (streamed through the app; only files Jenkins lists for that build are served).
- Test report from Jenkins' JUnit data: names, durations, failure details, captured output (finished builds only).
- "Why it failed": the failing test ids with messages, BitBake errors, or Jenkins' error line.

**History (`/history`).** Builds grouped by board type: result, build, commit, duration (bar scaled within the group), image stage and board stage durations and results, cache hit rate (bar), tests passed/failed/skipped. Board type is the `BENCH_MACHINE` parameter, else `MACHINE` from BitBake's own configuration printout (builds 1 and 2 predate the parameter).

**Images (`/images`).** Each archived file: board type, commit, build, size (Jenkins `wfapi/artifacts`), the board-stage result and test counts, download. "On a board" is the state of the stage that ran on an agent carrying a board label; "not tested" when none ran.

**Caches (`/caches`).** From bakery's API: per project and cache, objects, logical size, when measured, retention, quota; collector settings and run history. Plus "use by recent builds", from each build's own console: sstate wanted, found, missed, hit rate, and what `cache-push` uploaded.

## Cache hit rate

`(Local + Mirrors) / Wanted` from BitBake's "Sstate summary" line of the first BitBake step in the build. This is what BitBake found without building. It does not say whether bakery or the agent's own local sstate served it, so it is shown as "found without building", not as "bakery hits".

## Unavailable, shown as such (not invented)

- Bakery's own request and hit counts, and the hash-equivalence database's size: the metrics endpoint is not reachable from here, and the API reports no usage for hashserv. The pages say so.
- Bakery GC history: the collector is disabled on this instance and has no runs, so the page shows an empty state. The table layout comes from bakery's source, not from real rows.
- Per-test names and output for builds 1 to 3: pytest ran without `-v`. They appear for runs using the current Jenkinsfile (`-v --capture=tee-sys`). I could not see this path live because no such build ran while I worked. It is tested on real pytest `-v --capture=tee-sys` output (a small file generated locally, since no Jenkins log has it), and on the real Jenkins logs for the dots format.
- A live build, end to end: all three builds had finished by the time I could view pages. The live parsing is tested on the real log of build 3 taken while it was running (BitBake setscene phase, and the board suite part-way). The running-build page layout itself was not seen against a running build.
- Images that no build archived, and archived files of builds Jenkins has discarded (it keeps artifacts for 5 builds).
- Per-stage "which test is running" on a board for runs without `-v`: only the finished test file is known.

## Behaviour worth knowing

See "Data path" below for how data is fetched, kept and pushed. In short:
- Bakery's project usage endpoint re-measures usage when read, at most once a minute (that is its own freshness rule). It updates bakery's usage bookkeeping, not cache contents. I called it, so `measured_at` for the project moved to the time of my first read. I never called the measure (POST) endpoint or anything under GC.
- Bakery sign-in is the dev login only; there is no other bakery credential in this app.

## Verified, and how

- Parsers: 25 tests on sanitised excerpts of the real console logs of builds 1 to 3 (`tests/fixtures/`; paths, hostnames, remote and account names replaced). They cover stage and step splitting, commit and agent, BitBake phases, sstate summary, setscene and task counts, running tasks, the kas-wrapped and plain line forms, warning de-duplication, the dots format with failures, the narrow `= ... =` pytest banner, the warnings summary not leaking into a failure, and `-v` output with parameters and tee-sys output.
- Comparison with Jenkins itself: `scripts/compare-with-jenkins.mjs` checked, for builds 1, 2 and 3: result, duration, start time, each stage's status against `wfapi`, archived files and their sizes against Jenkins' headers, JUnit totals against `testReport`, and sstate wanted/found/missed and hit rate against an independent regex over the console. 31 checks passed. Seeding a wrong stage mapping makes it fail.
- The screenshots in `screenshots/` (`now`, `history`, `images`, `caches`, `run3`, `run1`, taken with headless Chromium at 1400px) were looked at; no console errors in the browser.
- Bakery figures on the Caches page were checked against its API output (14,623 sstate objects, 7.7 GiB), which agrees with the 14,623 objects scanned by build 3's `cache-push` line.

## Not done

- No component tests for the Svelte pages (rendered output was checked by screenshots and by reading the HTML); no browser end-to-end tests.
- No log-based reading of the host suite's `-v` per-test timing beyond what is in the parser.
- No authentication of the app itself: it binds to localhost only.
- Layout is desktop first; it reflows but there is no mobile design.
- Nothing is persisted: a restart re-reads Jenkins (30 builds per job).

## Contracts assumed (please confirm)

- Board benches are agents with a label starting `board-` (made configurable). The stage that ran on one is "the board stage".
- Board type comes from the `BENCH_MACHINE` build parameter, else BitBake's `MACHINE`.
- The `cache-push` output line format (`sstate push to ...: scanned N; uploaded N (...); already present N; failed N`) is read by pattern; if that tool's wording changes the push columns turn into "no push step".

## Data path (second round)

Measured on the same machine while a Yocto build ran (curl, warm, server side; before = first version, after = this one):

| | before | after |
|---|---|---|
| `/` | 0.30 to 1.05 s, 121 KB | 0.003 to 0.025 s, 11.5 KB (gzip) |
| `/runs/kiosk/4` (live run) | 0.19 s, 226 KB | 0.005 s, 54 KB (the run's own data is about 25 KB) |
| `/runs/kiosk/3` | 0.012 s, 94 KB | 0.014 s, 76 KB |
| `/history`, `/images`, `/caches` | 0.004 to 0.1 s | 0.003 to 0.005 s |
| idle app, process CPU | about 2% | under 1 s of CPU in 3 minutes (0.9% average) |

How it works:
- **One loop reads Jenkins; requests only read memory.** A single background loop (`src/lib/server/hub.ts`) refreshes the job and build list, agents and queue, and each running build. No request waits on Jenkins. While someone is watching (an open event stream, or a request in the last 15 s) it runs every 3 s; otherwise every 30 s, and then it reads only the build list, and the agents once. A running build is not followed while nobody watches.
- **Jenkins' annotated console, read from an offset.** `logText/progressiveHtml` carries pipeline node markers and resumes from a byte offset, so only new bytes are fetched, and each line belongs to the node (step) that wrote it. This fixes parallel runs: a `Branch: <name>` node is a lane, not a stage; output of two branches cannot mix. (The plain `progressiveText` leaves the markers out, which is why version one fetched the whole console each time.)
- **A finished run is read once.** When a build finishes, its view, Jenkins' stage data, its console (gzip) and its JUnit report are written under the data directory; after a restart they are loaded from disk and Jenkins is not asked. If the parser changes (`PARSER_VERSION`) the view is rebuilt from the stored console; if the console splitting changes (`MODEL_VERSION`) the build is read again. A build Jenkins has discarded is removed from disk.
- **Pushed, not polled.** The browser holds one event stream (`/api/live`) for the topics it needs: `core` (agents, queue, summaries of running builds, the history rows), `run:<job>#<n>` while a run page is open, `caches` while the Caches page is open. A topic is sent only when its content changed. The layout no longer reloads pages; navigation between Now, History, Images and Caches uses data already in the browser, and links preload on hover. The stream closes while the tab is hidden and re-opens, with a fresh snapshot, when it returns.
- **Redraw only what changed.** Keyed lists and fine-grained state: a progress number changes one text node; open sections stay open. Elapsed times tick from one clock per second in the browser.
- **Logs and test output on demand.** The run's data omits test output, failure text and the full warning list (flagged `more`); they are fetched when a section is opened (`/api/runs/<job>/<n>/step/<node>`, `/case/<i>`, raw log `/runs/<job>/<n>/log?node=`) and re-fetched while an open step is still growing.
- **Outage handling kept**: if Jenkins stops answering the pages keep the last data and show a banner with what failed and how old the data is; the message names no address or credential. The loop keeps trying.

Fixes to what the pages show:
- A scripted pipeline's parallel branch is no longer a stage called "Branch: ..." marked skipped.
- "Why it failed" now names the failing tests with their reasons when pytest printed no test names (the failure sections are kept), and uses BitBake errors otherwise.
- `collecting ... collected 44 items / 13 deselected / 31 selected` (pytest `-v`) is read, so the progress bar has its total.
- A run is not one board type: it has one lane per board type (a lane is a parallel branch, else the BitBake `MACHINE`, else the `BENCH_MACHINE` parameter). History lists a run in each board type's group with that lane's own result, duration, cache hit and tests, marked "shared run" when it covers several. Archived files are assigned to a lane when their name contains the board type; with one lane all belong to it.
- Multibranch and nested jobs are found (`kiosk-queue/<branch>`), using the job paths Jenkins reports; the job list is read in one request.

Found by checking against the real running build: Jenkins continues an annotated console without repeating the node markers, so output in later chunks must go to the node that was writing. The first implementation lost it; this is now tested.

Verified in this round: the comparison script passes for builds 1 to 3 (31 checks); the live stream for the running build was compared with Jenkins' own console at the same moment (task counters agree); hub tests use a mock Jenkins to prove a finished build on disk is never requested (including after a restart), nothing is read per build while nobody watches, outage text is clean and recovery works, and a console arriving in several chunks lands in the right step.

## Container

`souschef/Dockerfile` (multi-stage, base `node:24-alpine` pinned by digest) and `.dockerignore`. The image runs as 1000:100, works with a read-only root filesystem, listens on `0.0.0.0:18090`, and keeps its data only in the volume at `/data`. `HEALTHCHECK` calls `/healthz`, which does not ask Jenkins or bakery, so it says only whether the app is up (tested with Jenkins and bakery unreachable: healthy, and the page shows the outage banner).

Environment variables:

| Variable | Meaning | Default |
|---|---|---|
| `JENKINS_URL` | Jenkins as the server reaches it | required |
| `JENKINS_USER`, `JENKINS_PASSWORD` | Jenkins read access | required |
| `JENKINS_PUBLIC_URL` | Jenkins as the browser reaches it ("Open in Jenkins") | `JENKINS_URL` |
| `BAKERY_URL` | bakery as the server reaches it; unset hides cache data | unset |
| `BAKERY_PUBLIC_URL` | bakery as the browser reaches it ("Open bakery") | `BAKERY_URL` |
| `BAKERY_ORG` | org to read (required with `BAKERY_URL`) | |
| `BAKERY_PROJECTS` | comma-separated projects | all in the org |
| `BAKERY_DEV_LOGIN` | `1` signs in with the dev login | off |
| `BOARD_LABEL_PREFIX` | agent label prefix that marks a board bench | `board-` |
| `HISTORY_DEPTH` | builds read per job | 30 |
| `SOUSCHEF_DATA_DIR` | where finished builds are kept | `data` (`/data` in the image) |
| `WATCHED_POLL_MS`, `IDLE_POLL_MS` | loop period while watched, and idle | 3000, 30000 |
| `HOST`, `PORT` | listen address | `127.0.0.1`, `18090` (image: `0.0.0.0`, `18090`) |

Volume path: `/data` (must be writable by uid 1000 gid 100; a named volume takes the image's ownership on first use). Tested with `docker run --read-only --user 1000:100` and a named volume, then removed.

## Design round (builds and test runs; supersedes the page descriptions above)

Built from `views-design/DESIGN.md` and its mockups, with the later change that builds and test runs are separate things. Screenshots of the real pages are not committed (they show agent names); they were taken with headless Chromium at 1400 px (`bench`, `builds`, `tests`, `images`, `test3` failed on a board, `test4live` live on a board, `test2` host suite whose log named no tests, `build5`).

What exists: side bar (Bench, Builds, Tests, Images, Caches; running builds and test runs with progress; the last six finished; source status), Bench (machine tiles, timeline, last finished run per board), Builds and Tests lists (board and host/board filters), the test run page (tape, failure sheets, live split with the selected test's output, all tests), a build page, Images, Caches, `/runs/<job>/<n>` and `/history` redirects, a live region announcing a finish, old-data and lost-connection notices, tokens and fonts from the design served from the app.

A Jenkins run has no page. `src/lib/entities.ts` derives from it: a **build** per image stage (state from its BitBake steps only; "Stopped at checkout" when it stopped before BitBake) and a **test run** per pytest session (state from pytest only; a board stage that stopped before pytest is a failed test run "Stopped at unstash"). A stage never reached makes no row. A test run links to the build of the same Jenkins run and board type; otherwise it says the build is not known (no image sha256 is available to match).

Data faults from section 9 of the design: 1 `collecting ... collected` read; 2 stage with no agent and no steps is `notreached` (the compare script now expects that); 3 the recording step is blamed only if nothing else in the stage failed; 4 "why it failed" names tests (earlier round); 5 a stage's work starts at its first step and the wait is reported (`waitedMs`); 6 lists carry builds and test runs with stage, agent, start, wait, progress and failing tests; 7 test output is sent for the selected test only (`/api/tests/<job>/<n>/<board>/<suite dir>?id=&after=`), whole failure text only when its section is opened; 8 a suite whose console named no tests gets its tests, results and times from Jenkins' test report, matched by the files it ran (kiosk #1 to #3 host suites); 9 the fixtures hold no site addresses (an address in a fixture and a test was replaced with a documentation-range one); 10 a build Jenkins answers "not found" for once while restarting keeps its data until the job's list drops it; 11 each step carries the time of its last output line (the "last output" note shows after 3 minutes of silence).

**Event-log boundary**: `src/lib/parse/bitbake-source.ts` defines `BitbakeSource` (recognises, progress, cachePush). `analyse` reads BitBake only through it; the console reader is the one implementation. A source reading the builder's structured event log replaces it without the pages or `analyse` changing.

Differences from the design, and why:
- **Build sections** (`/time`, `/recipes`, `/image`, `/setup`) are not built. They need BitBake's event log, buildstats and buildhistory, which this service cannot read yet. The section part of the address is accepted and ignored. The build page shows each BitBake call from the console (progress, running tasks, cache found and missing, warnings), the cache split with "from bakery" (Mirrors), links to its test runs and the image. The first few warnings and errors only; the raw log has the rest.
- Addresses use the suite directory and board type as in the revised design; tape cells and rows link to `/t/<test id>`. A stage-and-step address from the first design is not used.
- **Between tests**: with `-v` the console shows a test's name only once it prints a line or finishes, so a running board test often cannot be named. The tile and the live list then say "Between tests" while a test is in fact running. The design assumed the running test is always known.
- First-load skeleton shapes are not drawn (pages arrive with data); the "last output" and stale treatments are drawn.
- The layouts below 1241 px come from the design's CSS and were not looked at in a browser.
- Caches: the collector's actions and per-cache management buttons are not drawn (as the design says). "Found" is the builder's own store plus bakery; the build page shows the bakery part (Mirrors is 0 in every run so far).
- Image to build link is by same Jenkins run and board type only.
- The coordinator's report that the host suite of kiosk #5 listed 29 of 31 tests could not be reproduced with this version: it lists 31 (checked against the console).

Bugs found while building and fixed: a classification cached before the agents were known made board suites show as host tests until restart (now recomputed when the set of boards changes, with a test); a duplicate list key blanked the Tests page.

The development instance runs on 127.0.0.1:18092 with the same data directory layout (`data/`).

Later changes in the design round: once a suite has finished, its tests and times come from the test report (all of them, a test the console lost is restored and put first, a test the console saw keeps its own output) and the totals come from pytest's summary. While a suite runs, a failed test's sheet says pytest reports the reason when the suite ends and links to what the test printed. A failure message loses its whole exception class name (dots included) and shows at most four lines.

## What is still to come

Jenkins tells nothing about steps a scripted pipeline has not reached: their nodes do not exist yet. So the pipeline declares them. As the first thing it does, it writes one console line:

```
bench-plan {"v":1,"lanes":[{"board":"<board type>","parts":["build","host","board"]}, ...]}
```

One lane per board type; `parts` in running order (`build` is the image stage's BitBake work, `host` the host tests, `board` the board tests; with BUILD off, `["board"]`). The app reads it from the console (`ConsoleModel.plan`, `readPlan`); a line of another shape is ignored; a run without the line shows no parts to come. Nothing is guessed from earlier runs.

For a running run the app then lists each declared part that has not started (`derive().coming`) with what holds it: "after the build" (the part above has not finished), its own turn (the machine is named from Jenkins' agents: "waits for bench-b, busy with kiosk #5", or "which is offline"), or "will not run, the build failed". The side list groups a running run's parts by board type, joined by a line, finished parts staying until the run ends; the Tests list shows test runs to come at the top; the build page shows dashed chips on "Tests of this image"; Bench counts builds and test runs, not Jenkins runs.

## Build records

A finished build's page is made from `records/build-<machine>.json`, a Jenkins artifact of the run, written by `collector/` (see its README for the schema). Souschef reads the artifact through Jenkins when the run settles, keeps it in the data directory (`record-<machine>.json` beside the build) and never reads the builder. While the run is still going the page says the record is coming; a run that archived none (runs 1 to 6) says "Nothing was handed over for this build" and keeps what the console gives. `SOUSCHEF_RECORDS_DIR` (a folder of `<job>/<number>/build-<machine>.json`) is read first, for trying the pages without a pipeline.

Sections: Overview (time in BitBake and one sentence worked out from the record, the build clock, compiled, cache split into builder, bakery and missing, image map, what changed since the previous build of the board, warnings with their recipe), Time, Recipes (compiled, not compiled, all; find; a recipe opens to its tasks), Image (by recipe, with licence, packages and what needs each), Setup (the ten settings and the layers).
