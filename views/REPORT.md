# Bench views: first version

A read-only SvelteKit (TypeScript) app that shows Jenkins builds and board runs, and bakery's caches. CI does not depend on it. It writes nothing to Jenkins or bakery.

## Start it

```
VIEWS_ENV_FILE=/path/to/views.env views/start.sh
```

`start.sh` runs `npm ci` and `npm run build` if needed, then serves on `127.0.0.1:18090`. `example.env` lists the variables. The server reads these; the browser never sees them.

| Variable | Meaning |
|---|---|
| `JENKINS_URL`, `JENKINS_USER`, `JENKINS_PASSWORD` | Jenkins, read access |
| `JENKINS_PUBLIC_URL` | optional, target of "Open in Jenkins" (default `JENKINS_URL`) |
| `BOARD_LABEL_PREFIX` | agents with a label starting like this are board benches (default `board-`) |
| `HISTORY_DEPTH` | builds read per job (default 30) |
| `BAKERY_URL`, `BAKERY_ORG`, `BAKERY_PROJECTS` (optional, default every project), `BAKERY_DEV_LOGIN=1` | bakery; leave `BAKERY_URL` out to hide cache data |

It is running now on `http://127.0.0.1:18090` (started with an env file kept outside the repository).

Commands from `views/`: `npm test` (27 tests), `npm run check` (svelte-check, 0 errors), and `node scripts/compare-with-jenkins.mjs` with the Jenkins variables set (compares the running app with Jenkins itself).

## Views, and where each number comes from

**Now (`/`, refreshes every 4s).**
- Agents and boards: Jenkins `/computer/api/json` (state, labels, current executable) and `/queue/api/json` (what waits, and why).
- Running builds: for each, the console is parsed (see below) and shown as stages, plus BitBake progress: phase, setscene done/total, tasks done/total, the tasks compiling now with elapsed time, share found in cache, warnings and errors.
- Recent builds: the history rows.

**Run (`/runs/<job>/<n>`, refreshes every 3s while running).**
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

- Jenkins' `progressiveText` leaves the `[Pipeline]` markers out, so the whole `consoleText` is fetched (a running build's log is reused for 3s; a finished build's is fetched once and its parsed view kept, up to 60 builds). A multi-megabyte log re-fetched every few seconds while someone watches a live run is the main cost.
- Jenkins or bakery down or restarting: each source keeps its last good result. The pages show a red notice saying what is unreachable and how old the data shown is; run pages retry every 5s. Error text names no address or credential (tested).
- Polling is gentle: server-side cache (agents 3s, build list 5s, job list 10s, bakery 60s), requests coalesced, timeouts of 8s, builds read two at a time. Browser timers are cleared on navigation and paused while the tab is hidden.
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
