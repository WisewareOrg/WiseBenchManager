/** A Jenkins to read from in tests: it answers the requests the hub makes from a state the test changes as it goes. */
import type { JunitReport, JenkinsBuild, WorkflowStage } from '../../src/lib/analyse';
import type { LogEvent } from '../../src/lib/parse/html';
import { fetchMock } from '../../src/lib/server/fetch-mock';

const escape = (s: string): string => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/** Events as the annotated console writes them. */
export function consoleHtml(events: LogEvent[]): string {
  return events
    .map((e) => {
      if (e.type === 'node') {
        const attrs = Object.entries({ nodeId: e.id, startId: e.startId, enclosingId: e.enclosingId, label: e.label })
          .filter(([, value]) => value !== null)
          .map(([name, value]) => `${name}="${escape(String(value))}"`);
        return `<span class="pipeline-new-node" ${attrs.join(' ')}>[Pipeline] ${escape(e.name)}</span>`;
      }
      const stamp =
        e.t === null
          ? ''
          : `<span class="timestamp"><b>00:00:00</b> </span>` +
            `<span style="display: none">[${new Date(e.t).toISOString()}]</span> `;
      return `<span class="pipeline-node-${String(e.node)}">${stamp}${escape(e.text)}\n</span>`;
    })
    .join('');
}

/** One build of a mock job. */
export interface MockBuild {
  number: number;
  building: boolean;
  result: string | null;
  timestamp: number;
  duration: number;
  events: LogEvent[];
  /** Null when Jenkins has no stage data for the build. */
  stages?: WorkflowStage[] | null;
  /** Null when Jenkins has no archive listing for the build. */
  artifacts?: Array<{ name: string; path: string; size?: number }> | null;
  /** Null when the build has no test report. */
  junit?: JunitReport | null;
  /** Null when Jenkins no longer knows the build. */
  gone?: boolean;
}

/** What the mock Jenkins holds and has been asked. */
export interface MockState {
  jobs: Partial<Record<'ci' | 'other' | 'team/ci', MockBuild[]>>;
  computers: unknown[];
  queue: unknown[];
  /** The contents of archived files by their path. */
  files: Record<string, string>;
  /** Paths (as asked, under the Jenkins root) that fail the way an unreachable Jenkins does. */
  unreachable: string[];
  /** Paths that Jenkins answers with "not found". */
  missing: string[];
  /** Replaces the job listing Jenkins gives, when set. */
  listing?: unknown;
  asked: string[];
}

/**
 *
 */
export const freshState = (): MockState => ({
  jobs: {},
  computers: [],
  queue: [],
  files: {},
  unreachable: [],
  missing: [],
  asked: [],
});

const json = (o: unknown, status = 200): Response => new Response(JSON.stringify(o), { status });
const missing = (): Response => new Response('', { status: 404 });

/** A job as the listing gives it: one level of folder for each part of a name with slashes. */
function listed(name: string, builds: MockBuild[]): unknown {
  const parts = name.split('/');
  const leaf = {
    name: parts.at(-1),
    fullName: name,
    url: `http://jenkins.invalid/job/${parts.map((p) => encodeURIComponent(p)).join('/job/')}/`,
    builds: builds.map(({ number, building, result, timestamp, duration }) => ({
      number,
      building,
      result,
      timestamp,
      duration,
    })),
  };
  return parts.slice(0, -1).reduceRight<unknown>((inner, folder) => ({ name: folder, jobs: [inner] }), leaf);
}

/** What Jenkins answers for a request about one build, by the part of the address after its number. */
function answerBuild(build: MockBuild, rest: string): Response {
  if (rest.startsWith('api/json')) {
    const { number, building, result, timestamp, duration } = build;
    return json({ number, building, result, timestamp, duration, actions: [] } satisfies JenkinsBuild);
  }
  if (rest.startsWith('wfapi/describe')) return build.stages ? json({ stages: build.stages }) : missing();
  if (rest.startsWith('wfapi/artifacts')) return build.artifacts ? json(build.artifacts) : missing();
  if (rest.startsWith('testReport/')) return build.junit ? json(build.junit) : missing();
  const html = consoleHtml(build.events);
  const start = Number(/start=(\d+)/.exec(rest)![1]);
  return new Response(html.slice(start), {
    headers: { 'x-text-size': String(html.length), 'x-more-data': String(build.building) },
  });
}

/** What Jenkins answers for a request about a job's build or one of its archived files. */
function answerJob(state: MockState, path: string): Response {
  const groups = /^(?<jobPath>(?:\/job\/[^/]+)+)\/(?<number>\d+)\/(?<rest>.*)$/.exec(path)!.groups as Record<
    'jobPath' | 'number' | 'rest',
    string
  >;
  const job = groups.jobPath
    .split('/')
    .filter((_, i) => i % 2 === 0 && i > 0)
    .map((part) => decodeURIComponent(part))
    .join('/');
  const { rest } = groups;
  const file = Object.entries(state.files).find(
    ([name]) => name === decodeURIComponent(rest.slice('artifact/'.length)),
  );
  if (rest.startsWith('artifact/')) return file ? new Response(file[1]) : missing();
  const builds = Object.entries(state.jobs).find(([name]) => name === job);
  const build = builds?.[1].find((b) => b.number === Number(groups.number));
  return build && !build.gone ? answerBuild(build, rest) : missing();
}

/** The `fetch` of a Jenkins that holds `state`. */
export function mockJenkins(state: MockState): typeof fetch {
  return fetchMock((url) => {
    const path = new URL(url).pathname + new URL(url).search;
    state.asked.push(path);
    if (state.unreachable.some((p) => path.includes(p))) throw new TypeError('fetch failed');
    if (state.missing.some((p) => path.includes(p))) return missing();
    if (path.includes('tree=jobs')) {
      if (state.listing !== undefined) return json(state.listing);
      return json({ jobs: Object.entries(state.jobs).map(([name, builds]) => listed(name, builds)) });
    }
    if (path.startsWith('/computer/')) return json({ computer: state.computers });
    if (path.startsWith('/queue/')) return json({ items: state.queue });
    return answerJob(state, path);
  });
}

const node = (id: number, enclosing: number | null, name: string, label: string | null = null): LogEvent => ({
  type: 'node',
  id,
  startId: label === null ? null : id,
  enclosingId: enclosing,
  label,
  name,
});
const say = (n: number, t: number, text: string): LogEvent => ({ type: 'line', node: n, t, text });

/** The pytest lines of a host suite with one test that passed and one that failed. */
export const HOST_FAILED: string[] = [
  '= test session starts =',
  'collected 2 items',
  'tests/host_suite/test_x.py::test_a PASSED [ 50%]',
  'tests/host_suite/test_x.py::test_b FAILED [100%]',
  '= FAILURES =',
  '___ test_b ___',
  'E   assert 1 == 2',
  '= short test summary info =',
  'FAILED tests/host_suite/test_x.py::test_b - assert 1 == 2',
  '= 1 failed, 1 passed in 2s =',
];

/** The pytest lines of a host suite that passed. */
export const HOST_PASSED: string[] = [
  '= test session starts =',
  'collected 2 items',
  'tests/host_suite/test_x.py::test_a PASSED [ 50%]',
  'tests/host_suite/test_x.py::test_b PASSED [100%]',
  '= 2 passed in 2s =',
];

/** The plan a pipeline declares: a build, host tests and board tests on one lane. */
const PLAN = {
  v: 2,
  lanes: [
    {
      lane: 'a',
      steps: [
        { id: 'build', kind: 'build', label: 'Build', runs_on: 'builder' },
        { id: 'host', kind: 'test', label: 'Host tests', runs_on: 'builder', after: ['build'] },
        { id: 'board', kind: 'test', label: 'Board tests', runs_on: 'rig', after: ['host'] },
      ],
    },
  ],
};

/**
 * The console of one image stage that built for machine `lane` and ran a host suite; times start at `t0`. A second
 * stage of the same run is made with another `base`, which shifts its node ids and leaves out the plan.
 */
export function imageRun(
  o: { t0?: number; host?: string[]; plan?: boolean; closed?: boolean; lane?: string; base?: number } = {},
): LogEvent[] {
  const t0 = o.t0 ?? 1_000_000;
  const lane = o.lane ?? 'a';
  const b = o.base ?? 0;
  const events: LogEvent[] = [];
  if (b === 0) events.push(node(1, null, 'echo'));
  if (o.plan) events.push(say(1, t0, `bench-plan ${JSON.stringify(PLAN)}`));
  events.push(
    node(b + 2, null, `{ (image (${lane}))`, `image (${lane})`),
    node(b + 3, b + 2, 'sh'),
    node(b + 4, b + 2, 'sh'),
    say(b + 3, t0 + 1000, 'Running on box in /w'),
    { type: 'line', node: b + 3, t: null, text: 'Cloning into the workspace' },
    say(b + 3, t0 + 1100, '+ just build'),
    say(b + 3, t0 + 1200, `MACHINE = "${lane}"`),
    say(b + 3, t0 + 1300, 'Sstate summary: Wanted 10 Local 8 Mirrors 1 Missed 1 Current 0 (90% match, 90% complete)'),
    say(b + 3, t0 + 1400, 'NOTE: Running task 1 of 2 (/x.bb:do_fetch)'),
    say(
      b + 3,
      t0 + 1500,
      "NOTE: Tasks Summary: Attempted 2 tasks of which 1 didn't need to be rerun and all succeeded.",
    ),
  );
  events.push(say(b + 4, t0 + 2000, '+ pytest tests/host_suite -v'));
  (o.host ?? HOST_PASSED).forEach((text, i) => events.push(say(b + 4, t0 + 2100 + i * 100, text)));
  if (o.closed) events.push({ type: 'node', id: b + 90, startId: b + 2, enclosingId: null, label: null, name: 'end' });
  return events;
}

/** The events of a stage that stopped before any BitBake or pytest: it ran one step and went no further. */
export function stoppedStage(o: { base: number; lane: string; t0?: number }): LogEvent[] {
  const t0 = o.t0 ?? 1_000_000;
  return [
    node(o.base + 2, null, `{ (board (${o.lane}))`, `board (${o.lane})`),
    node(o.base + 3, o.base + 2, 'sh'),
    say(o.base + 3, t0 + 1000, 'Running on rig in /w'),
    say(o.base + 3, t0 + 1100, '+ unstash'),
    say(o.base + 3, t0 + 1200, 'ERROR: script returned exit code 1'),
    { type: 'node', id: o.base + 90, startId: o.base + 2, enclosingId: null, label: null, name: 'end' },
  ];
}
