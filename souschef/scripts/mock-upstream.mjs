/**
 * A mock Jenkins and bakery for trying the whole app without either: one job with a passed run, a run still going
 * and a run stopped by hand, a machine that is offline, and a test report that lists every test once per parallel
 * branch. The answers are built from the committed fixtures; nothing here is real.
 *
 * `MOCK_PORT` is the port (default 18191), `MOCK_HOST` the address (default 127.0.0.1). Jenkins is under `/jenkins`
 * and bakery under `/bakery`.
 */
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';

const HOST = process.env['MOCK_HOST'] ?? '127.0.0.1';
const PORT = Number(process.env['MOCK_PORT'] ?? 18191);
const ORIGIN = `http://${HOST}:${String(PORT)}`;
const FOLDER = 'team';
const JOB = 'demo';
const FULL = `${FOLDER}/${JOB}`;
const JOB_PATH = `/jenkins/job/${FOLDER}/job/${JOB}`;
const MACHINE = 'mach-a';
const MINUTE = 60_000;

const fixture = (/** @type {string} */ name) =>
  readFileSync(new URL(`../tests/fixtures/${name}`, import.meta.url), 'utf8');

/** One console line as Jenkins writes it: a timestamp span, then the text. */
function out(/** @type {number} */ node, /** @type {string} */ text) {
  const stamp = /^\[(\d{4}-\d\d-\d\dT(\d\d:\d\d:\d\d)[^\]]*)\] ?(.*)$/s.exec(text);
  const [, iso, clock, rest] = stamp ?? [null, '2026-01-01T00:00:00.000Z', '00:00:00', text];
  const body = (rest ?? '').replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
  return `<span class="pipeline-node-${String(node)}"><span class="timestamp"><b>${clock}</b> </span><span style="display: none">[${iso}]</span> ${body}\n</span>`;
}

/** A pipeline node opening, as the annotated console marks it. */
function node(
  /** @type {number} */ id,
  /** @type {number | null} */ enclosing,
  /** @type {string} */ name,
  /** @type {string | null} */ label = null,
  /** @type {boolean} */ block = false,
) {
  const attrs = [`nodeId="${String(id)}"`, block ? `startId="${String(id)}"` : '', enclosing ? `enclosingId="${String(enclosing)}"` : '']
    .filter(Boolean)
    .join(' ');
  return `<span class="pipeline-new-node" ${attrs}${label ? ` label="${label}"` : ''}>[Pipeline] ${name}\n</span>`;
}

const PLAN = {
  v: 2,
  lanes: [
    {
      lane: 'lane-a',
      steps: [
        { id: 'build', kind: 'build', label: 'Build', runs_on: 'builder' },
        { id: 'host', kind: 'test', label: 'Host tests', runs_on: 'builder', after: ['build'] },
      ],
    },
  ],
};

const bitbakeLines = fixture('bitbake-setscene.txt').split('\n').filter(Boolean);
const hostLines = fixture('host-suite-verbose.txt').split('\n').filter(Boolean);

/** The console of one run. `how` is how far it got: `done`, `going` (building) or `stopped` (host tests cut short). */
function consoleOf(/** @type {'done' | 'going' | 'stopped'} */ how) {
  const parts = [
    node(2, null, 'Start of Pipeline', null, true),
    node(3, 2, 'echo'),
    out(3, `[2026-01-01T00:00:01.000Z] bench-plan ${JSON.stringify(PLAN)}`),
    node(4, 2, 'parallel', null, true),
    node(5, 4, '{ (Branch: lane-a)', 'Branch: lane-a', true),
    node(6, 5, '{ (Build (lane-a))', 'Build (lane-a)', true),
    node(7, 6, 'node', null, true),
    out(7, '[2026-01-01T00:00:02.000Z] Running on builder in /w'),
    node(8, 7, 'sh'),
    out(8, '[2026-01-01T00:00:03.000Z] + bitbake demo-image'),
    out(8, `[2026-01-01T00:00:03.500Z] MACHINE              = "${MACHINE}"`),
    out(8, '[2026-01-01T00:00:03.600Z] BB_VERSION           = "2.8.0"'),
  ];
  const take = how === 'going' ? Math.floor(bitbakeLines.length / 2) : bitbakeLines.length;
  for (const l of bitbakeLines.slice(0, take)) parts.push(out(8, l));
  if (how !== 'going') {
    parts.push(
      out(8, "[2026-01-01T00:20:00.000Z] NOTE: Tasks Summary: Attempted 2508 tasks of which 2415 didn't need to be rerun and all succeeded."),
      node(9, 5, '{ (Host tests (lane-a))', 'Host tests (lane-a)', true),
      node(10, 9, 'node', null, true),
      out(10, '[2026-01-01T00:21:00.000Z] Running on builder in /w'),
      node(11, 10, 'sh'),
      out(11, '[2026-01-01T00:21:01.000Z] + python -m pytest tests/host_suite -v'),
    );
    const tests = how === 'stopped' ? hostLines.slice(0, 24) : hostLines;
    for (const l of tests) parts.push(out(11, l));
    if (how === 'stopped') {
      parts.push(
        '<span>Aborted by tester\n</span>',
        out(11, '[2026-01-01T00:22:00.000Z] error: recipe failed with exit code 143'),
      );
    }
  }
  if (how === 'done') parts.push('Finished: SUCCESS\n');
  if (how === 'stopped') parts.push('Finished: ABORTED\n');
  return parts.join('');
}

/** Every test in the host suite once per parallel branch: the report holds both branches' results. */
function junit() {
  const cases = hostLines
    .map((l) => /(tests\/[\w/]+\.py)::(?:(\w+)::)?(\w+)/.exec(l))
    .filter((m) => m !== null)
    .map((m) => ({
      className: `${(m[1] ?? '').replace(/\.py$/, '').replaceAll('/', '.')}${m[2] ? `.${m[2]}` : ''}`,
      name: m[3],
      status: 'PASSED',
      duration: 0.4,
      errorDetails: null,
      errorStackTrace: null,
      stdout: null,
      stderr: null,
    }));
  return { suites: [{ cases }, { cases }] };
}

const record = JSON.parse(fixture('build-record.json'));
Object.assign(record, { machine: MACHINE, job: FULL, number: 1 });
const RECORD_PATH = `records/build-${MACHINE}.json`;

const now = Date.now();
const RUNS = {
  1: { result: 'SUCCESS', building: false, timestamp: now - 90 * MINUTE, duration: 24 * MINUTE, console: consoleOf('done') },
  2: { result: null, building: true, timestamp: now - 10 * MINUTE, duration: 0, console: consoleOf('going') },
  3: { result: 'ABORTED', building: false, timestamp: now - 40 * MINUTE, duration: 22 * MINUTE, console: consoleOf('stopped') },
};

/** The run a path names, or null. */
const runOf = (/** @type {string} */ path) => {
  const m = new RegExp(`^${JOB_PATH}/(\\d+)/`).exec(path);
  return m ? (RUNS[/** @type {1 | 2 | 3} */ (Number(m[1]))] ?? null) : null;
};

const json = (/** @type {import('node:http').ServerResponse} */ res, /** @type {unknown} */ body, status = 200) => {
  res.writeHead(status, { 'content-type': 'application/json' });
  res.end(JSON.stringify(body));
};

/** Jenkins' answers. */
function jenkins(/** @type {string} */ path, /** @type {URL} */ url, /** @type {import('node:http').IncomingMessage} */ req, /** @type {import('node:http').ServerResponse} */ res) {
  if (path === '/jenkins/api/json') {
    const builds = Object.entries(RUNS)
      .map(([number, r]) => ({ number: Number(number), building: r.building, result: r.result, timestamp: r.timestamp, duration: r.duration }))
      .reverse();
    return json(res, { jobs: [{ name: FOLDER, fullName: FOLDER, url: `${ORIGIN}/jenkins/job/${FOLDER}/`, jobs: [{ name: JOB, fullName: FULL, url: `${ORIGIN}${JOB_PATH}/`, builds, jobs: [] }] }] });
  }
  if (path === '/jenkins/computer/api/json') {
    const busy = { currentExecutable: { url: `${ORIGIN}${JOB_PATH}/2/`, fullDisplayName: `${FOLDER} » ${JOB} #2` } };
    return json(res, {
      computer: [
        { displayName: 'builder', offline: false, numExecutors: 2, assignedLabels: [{ name: 'builder' }], executors: [busy, { currentExecutable: null }] },
        { displayName: 'rig-a', offline: true, offlineCauseReason: 'Switched off for the test.', numExecutors: 1, assignedLabels: [{ name: 'rig' }], executors: [{ currentExecutable: null }] },
      ],
    });
  }
  if (path === '/jenkins/queue/api/json') {
    const task = { name: JOB, url: `${ORIGIN}${JOB_PATH}/` };
    return json(res, { items: [{ id: 1, why: 'Waiting for the mock rig', inQueueSince: now - MINUTE, stuck: false, task }] });
  }
  const run = runOf(path);
  if (!run) return json(res, {}, 404);
  const tail = path.replace(new RegExp(`^${JOB_PATH}/\\d+`), '');
  if (tail === '/api/json') {
    return json(res, {
      number: Number(/\/(\d+)\//.exec(path)?.[1]),
      result: run.result,
      building: run.building,
      timestamp: run.timestamp,
      duration: run.duration,
      estimatedDuration: 20 * MINUTE,
      actions: [{ causes: [{ shortDescription: 'Started by the mock' }], lastBuiltRevision: { SHA1: '0123456789abcdef0123456789abcdef01234567' } }],
    });
  }
  if (tail === '/wfapi/describe') return json(res, { stages: [] });
  if (tail === '/wfapi/artifacts') {
    return json(res, path.includes('/1/') ? [{ name: `build-${MACHINE}.json`, path: RECORD_PATH, size: 1000 }] : []);
  }
  if (tail === `/artifact/${RECORD_PATH}`) return json(res, record);
  if (tail === '/testReport/api/json') return path.includes('/1/') ? json(res, junit()) : json(res, {}, 404);
  if (tail === '/logText/progressiveHtml') {
    const start = Number(url.searchParams.get('start') ?? 0);
    const bytes = Buffer.from(run.console, 'utf8');
    res.writeHead(200, {
      'content-type': 'text/html',
      'x-text-size': String(bytes.length),
      'x-more-data': String(run.building),
    });
    return res.end(bytes.subarray(Math.min(start, bytes.length)));
  }
  void req;
  return json(res, {}, 404);
}

/** Bakery's answers. */
function bakery(/** @type {string} */ path, /** @type {import('node:http').IncomingMessage} */ req, /** @type {import('node:http').ServerResponse} */ res) {
  if (path === '/bakery/api/v1/auth/dev-login' && req.method === 'POST') {
    res.writeHead(200, { 'set-cookie': 'bakery_session=mock; Path=/', 'content-type': 'application/json' });
    return res.end('{}');
  }
  const api = path.replace('/bakery/api/v1', '');
  if (api === '/orgs/org/projects') return json(res, { items: [{ slug: 'proj', name: 'proj' }] });
  if (api === '/orgs/org/projects/proj/usage') {
    return json(res, {
      items: [
        { kind: 'sstate', objects_count: 1200, logical_bytes: 3 * 2 ** 30, measured_at: new Date().toISOString(), quota_bytes: null, retention_window: '2160h' },
        { kind: 'downloads', objects_count: 0, logical_bytes: 0, measured_at: new Date().toISOString(), quota_bytes: null, retention_window: null },
      ],
    });
  }
  if (api === '/orgs/org/projects/proj/backends') {
    return json(res, { items: [{ kind: 'sstate', enabled: true, retention_window: '2160h', quota_bytes: null, deleting_at: null }] });
  }
  if (api === '/orgs/org/gc/activity' || api === '/gc/runs') return json(res, { items: [] });
  if (api === '/instance') {
    return json(res, { version: 'mock', gc_enabled: false, gc_interval: '24h', gc_grace_period: '1h', usage_freshness: '1h', storage_driver: 'fs' });
  }
  return json(res, {}, 404);
}

createServer((req, res) => {
  const url = new URL(req.url ?? '/', ORIGIN);
  const path = url.pathname;
  if (path.startsWith('/jenkins')) return jenkins(path, url, req, res);
  if (path.startsWith('/bakery')) return bakery(path, req, res);
  return json(res, {}, 404);
}).listen(PORT, HOST, () => {
  console.log(`Mock Jenkins and bakery on ${ORIGIN}`);
});
