// Compares what the running app shows for every build with what Jenkins itself says.
// Needs JENKINS_URL, JENKINS_USER, JENKINS_PASSWORD and APP_URL (default http://127.0.0.1:18090).
import assert from 'node:assert/strict';

const { JENKINS_URL, JENKINS_USER, JENKINS_PASSWORD, APP_URL = 'http://127.0.0.1:18090' } = process.env;
const auth = {
  Authorization: `Basic ${Buffer.from(`${JENKINS_USER ?? ''}:${JENKINS_PASSWORD ?? ''}`).toString('base64')}`,
};

/**
 * One GET of a Jenkins path.
 *
 * @param {string} path Path under the Jenkins root.
 * @param {boolean} [text] Read the body as text instead of JSON.
 * @returns {Promise<any>} The body, or null on 404.
 */
const jenkins = async (path, text = false) => {
  const res = await fetch(`${JENKINS_URL}${path}`, { headers: auth });
  if (res.status === 404) return null;
  assert.ok(res.ok, `Jenkins ${res.status} for ${path}`);
  return text ? res.text() : res.json();
};

/**
 * One GET of an app path.
 *
 * @param {string} path Path under the app root.
 * @returns {Promise<any>} The JSON body.
 */
const app = async (path) => (await fetch(`${APP_URL}${path}`)).json();

/** @type {Record<string, string>} */
const resultToState = { SUCCESS: 'passed', FAILURE: 'failed', UNSTABLE: 'unstable', ABORTED: 'aborted' };
/** @type {Record<string, string>} */
const wfToState = {
  SUCCESS: 'passed',
  FAILED: 'failed',
  IN_PROGRESS: 'running',
  NOT_EXECUTED: 'skipped',
  ABORTED: 'aborted',
  UNSTABLE: 'unstable',
};
let checks = 0;

/**
 * Asserts two values are deeply equal and counts the check.
 *
 * @param {unknown} actual What the app shows.
 * @param {unknown} expected What Jenkins says.
 * @param {string} what Which check this is.
 * @returns {void}
 */
const same = (actual, expected, what) => {
  assert.deepEqual(actual, expected, what);
  checks++;
};

/** @type {{ jobs: Array<{ name: string; builds?: unknown }> }} */
const listing = await jenkins('/api/json?tree=jobs[name,builds[number]]');
const jobs = listing.jobs.filter((j) => j.builds).map((j) => j.name);
for (const job of jobs) {
  const { builds } = await jenkins(`/job/${job}/api/json?tree=builds[number]`);
  for (const { number } of builds) {
    const id = `${job} #${number}`;
    const j = await jenkins(
      `/job/${job}/${number}/api/json?tree=result,building,duration,timestamp,artifacts[relativePath]`,
    );
    if (j.building) continue;
    const mine = await app(`/api/runs/${job}/${number}`);
    same(mine.state, resultToState[j.result], `${id}: result`);
    same(mine.durationMs, j.duration, `${id}: duration`);
    same(mine.startedAt, j.timestamp, `${id}: start`);

    const wf = await jenkins(`/job/${job}/${number}/wfapi/describe`);
    for (const s of wf.stages) {
      const shown = /** @type {Array<{ name: string; state: string; steps: unknown[]; agent: unknown }>} */ (
        mine.stages
      ).find((x) => x.name === s.name);
      // A stage Jenkins calls failed, aborted or not executed, with no agent and no steps, is shown as not reached.
      if (shown?.state === 'notreached')
        same(
          [shown.steps.length, shown.agent, ['FAILED', 'ABORTED', 'NOT_EXECUTED'].includes(s.status)],
          [0, null, true],
          `${id}: stage ${s.name} not reached`,
        );
      else same(shown?.state, wfToState[s.status], `${id}: stage ${s.name}`);
    }

    /** @type {Array<{ path: string; name: string; size: number | null }>} */
    const archived = mine.artifacts;
    same(
      archived.map((a) => a.path),
      j.artifacts.map((/** @type {{ relativePath: string }} */ a) => a.relativePath),
      `${id}: archived files`,
    );
    for (const a of archived) {
      const head = await fetch(`${JENKINS_URL}/job/${job}/${number}/artifact/${a.path}`, {
        method: 'HEAD',
        headers: auth,
      });
      same(a.size, Number(head.headers.get('content-length')), `${id}: size of ${a.name}`);
    }

    const report = await jenkins(`/job/${job}/${number}/testReport/api/json?tree=failCount,passCount,skipCount`);
    if (report) {
      const total = report.failCount + report.passCount + report.skipCount;
      same(
        [mine.junit.total, mine.junit.failed, mine.junit.skipped],
        [total, report.failCount, report.skipCount],
        `${id}: test report totals`,
      );
    } else same(mine.junit, null, `${id}: no test report`);

    // Independent read of the console: every sstate summary line, taken with a plain regex. Each lane's numbers must be one of them.
    const log = await jenkins(`/job/${job}/${number}/consoleText`, true);
    const summaries = [...log.matchAll(/Sstate summary: Wanted (\d+) Local (\d+) Mirrors (\d+) Missed (\d+)/g)].map(
      (m) => [+m[1], +m[2] + +m[3], +m[4]].join(),
    );
    for (const lane of /** @type {Array<{ machine: string; cache?: { wanted: number; reused: number; missed: number; hitRate: number } }>} */ (
      mine.lanes
    )) {
      if (!lane.cache) continue;
      same(
        summaries.includes([lane.cache.wanted, lane.cache.reused, lane.cache.missed].join()),
        true,
        `${id} (${lane.machine}): cache numbers`,
      );
      same(
        Math.abs(lane.cache.hitRate - lane.cache.reused / lane.cache.wanted) < 1e-9,
        true,
        `${id} (${lane.machine}): hit rate`,
      );
    }
    const failedNames = [...log.matchAll(/^(?:\[[^\]]+\] )?FAILED (\S+::\S+)/gm)].length;
    if (failedNames) same(mine.junit?.failed ?? failedNames, failedNames, `${id}: failures named in the console`);
    console.log(`ok  ${id}`);
  }
}
console.log(`${checks} checks passed`);
