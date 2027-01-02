/** Builders for what Souschef's server answers, so a test states only what it is about. */
import {
  type Build,
  type BuildDetail,
  type BuildImage,
  type BuildRow,
  type BuildStep,
  type Cache,
  type Commit,
  getGetBuildUrl,
  getGetRunUrl,
  type Holder,
  type ImageHistory,
  type ImageRow,
  type Insights,
  type KeptImages,
  type LatestResult,
  type Limit,
  type Machine,
  type MadeAgain,
  type Margin,
  type Now,
  type Part,
  type PastBuild,
  type PastImage,
  type ProjectEntry,
  type Reliability,
  type Result,
  type Run,
  type Status,
  type TestHistory,
  type TestRow,
  type TestRun,
  type Value,
} from '../../src/lib/boundary';
import type { Body } from './souschef';

/** A time of the day on which every test takes place, which is noon there. */
export const at = (time: string): number => Date.parse(`2030-01-15T${time}Z`);

/** The day before, on which the past took place. */
const PAST = Date.parse('2030-01-14T09:00:00Z');
/** What every line of the past has: its run, which passed in an hour. */
const LINE = {
  job: 'orchard',
  run: '1',
  number: 1,
  state: 'passed',
  startedAt: PAST,
  durationMs: 3_600_000,
  commit: null,
} as const;
/** The same run, where only that and its time are told. */
const RUN = { job: 'orchard', run: '1', at: PAST } as const;

/** What every open page takes from the stream: all is well. */
export const status = (over: Partial<Status> = {}): Status => ({
  jenkins: { ok: true, error: null, at: null },
  keeping: { ok: true, error: null },
  history: 1,
  links: { jenkins: 'https://ci.example', bakery: null },
  ...over,
});

/** The image that the builds of a project make. */
export const IMAGE = { name: 'orchard-image', image: true };

/** A project with one kind of machine and nothing it makes. */
export const project = (over: Partial<ProjectEntry> = {}): ProjectEntry => ({
  project: 'https://git.example/group/orchard.git',
  name: 'orchard',
  machines: [{ machine: 'apple', products: [] }],
  ...over,
});

/** A line of the past builds: one that passed. */
export const buildRow = (over: Partial<BuildRow> = {}): BuildRow => ({
  ...LINE,
  part: 'apple.compile',
  inside: null,
  label: 'Compile',
  products: [],
  lookups: null,
  rebuilt: null,
  failures: [],
  ...over,
});

/** A past build of a product: an hour, and it passed. */
export const pastBuild = (over: Partial<PastBuild> = {}): PastBuild => ({
  ...RUN,
  part: 'apple.compile',
  state: 'passed',
  durationMs: 3_600_000,
  ...over,
});

/** A line of the past test runs: one of a single test, which passed. */
export const testRow = (over: Partial<TestRow> = {}): TestRow => ({
  ...LINE,
  durationMs: 120_000,
  part: 'apple.check',
  label: 'Board tests',
  strip: [{ outcome: 'passed', ms: 41_000 }],
  failures: [],
  ...over,
});

/** The latest result of a set of tests: its only test passed. */
export const latestResult = (over: Partial<LatestResult> = {}): LatestResult => ({
  ...RUN,
  label: 'Board tests',
  part: 'apple.check',
  state: 'passed',
  passed: 1,
  failed: 0,
  ...over,
});

/** A line of the past images: one that grew by 1 MiB since the one before, and nobody knows through what. */
export const imageRow = (over: Partial<ImageRow> = {}): ImageRow => ({
  ...LINE,
  run: '2',
  number: 2,
  commit: commit(),
  part: 'apple.compile',
  name: IMAGE.name,
  bytes: 300 * 2 ** 20,
  grew: 2 ** 20,
  since: { job: 'orchard', run: '1', part: 'apple.compile' },
  sized: true,
  changes: [],
  ...over,
});

/** A past image, of 300 MiB. */
export const pastImage = (over: Partial<PastImage> = {}): PastImage => ({
  ...RUN,
  part: 'apple.compile',
  bytes: 300 * 2 ** 20,
  sized: true,
  ...over,
});

/** The past images of one name: a single one, with one piece of software in it. */
export const imageHistory = (over: Partial<ImageHistory> = {}): ImageHistory => ({
  images: [pastImage()],
  software: [{ software: 'fruit', version: '1.0', bytes: [100 * 2 ** 20] }],
  ...over,
});

/** What a project makes again: one piece of software, in one of two runs. */
export const madeAgain = (over: Partial<MadeAgain> = {}): MadeAgain => ({
  runs: 2,
  software: [{ software: 'fruit', ms: 60_000, runs: 1 }],
  ...over,
});

/** What goes on: nothing, and no machine or cache. */
export const now = (over: Partial<Now> = {}): Now => ({
  runs: [],
  queued: [],
  unread: [],
  machines: [],
  caches: [],
  images: images(),
  ...over,
});

/** A machine that does nothing. */
export const machine = (over: Partial<Machine> = {}): Machine => ({
  name: 'bigbox',
  state: 'idle',
  reason: null,
  on: [],
  ...over,
});

/** The images that are kept: none. */
export const images = (over: Partial<KeptImages> = {}): KeptImages => ({
  bytes: 0,
  knownBytes: 0,
  count: 0,
  sizeUnknown: 0,
  stale: false,
  ...over,
});

/** A build cache that is well and has no limit; what fills it is not known. */
export const cache = (over: Partial<Cache> = {}): Cache => ({
  project: 'orchard',
  kind: 'sstate',
  bytes: 8.7 * 2 ** 30,
  left: null,
  stale: false,
  at: null,
  software: null,
  ...over,
});

/** What a run is built from. */
export const commit = (over: Partial<Commit> = {}): Commit => ({
  id: '08d3b46c51e7a2f90b6d',
  message: 'feat: a longer ladder',
  ...over,
});

/** A run that goes on since 11:00, and in which nothing has started. */
export const run = (over: Partial<Run> = {}): Run => ({
  job: 'group/orchard',
  run: '7',
  number: 7,
  project: 'https://git.example/group/orchard.git',
  state: 'running',
  startedAt: at('11:00:00'),
  endedAt: null,
  commit: commit(),
  builds: [],
  tests: [],
  files: [],
  filesGoneEarly: false,
  log: 'kept',
  jenkins: null,
  ...over,
});

/** A part that runs since 11:30, on an apple. */
const part = (key: string, label: string): Part => ({
  part: key,
  label,
  machine: 'apple',
  state: 'running',
  silent: false,
  lastOutputAt: at('11:59:58'),
  startedAt: at('11:30:00'),
  endedAt: null,
  durationMs: null,
  commit: commit(),
  holder: null,
  waits: [],
});

/** A build that runs and is half done, between two steps. */
export const build = (over: Partial<Build> = {}): Build => ({
  ...part('apple.compile', 'Build'),
  inside: null,
  products: [],
  steps: { done: 50, total: 100 },
  working: [],
  lookups: null,
  failures: [],
  warnings: [],
  ...over,
});

/** A step of a build, which took a minute and passed. */
export const step = (over: Partial<BuildStep> = {}): BuildStep => ({
  software: 'fruit',
  version: '1.0',
  step: 'compile',
  start: at('09:00:00'),
  ms: 60_000,
  state: 'passed',
  ...over,
});

/** An image that a build made, with one piece of software in it, the first of its name. */
export const buildImage = (over: Partial<BuildImage> = {}): BuildImage => ({
  name: IMAGE.name,
  bytes: 300 * 2 ** 20,
  software: [{ name: 'libfruit', software: 'fruit', version: '1.0', bytes: 2 ** 20 }],
  since: null,
  changes: null,
  ...over,
});

/** What a build did that has ended: one step, for which the caches had nothing, and no image. */
export const detail = (over: Partial<BuildDetail> = {}): BuildDetail => ({
  steps: [step()],
  load: { bucketMs: 60_000, processor: [0.5], memory: [0.5] },
  outputs: [],
  rebuilt: [],
  images: [],
  layers: [],
  ...over,
});

/** A test run that runs, of two tests of which none has begun. */
export const testRun = (over: Partial<TestRun> = {}): TestRun => ({
  ...part('apple.check', 'Board tests'),
  total: 2,
  printed: null,
  results: [],
  ...over,
});

/** A test that passed in 41 s. */
export const result = (over: Partial<Result> = {}): Result => {
  const name = over.name ?? 'test_boots';
  return {
    test: `checks/board/test_power.py::${name}`,
    file: 'checks/board/test_power.py',
    name,
    requirement: null,
    outcome: 'passed',
    order: 1,
    startedAt: null,
    ms: 41_000,
    reason: null,
    values: [],
    ...over,
  };
};

/** What a part waits for: words of Jenkins. */
export const holder = (over: Partial<Holder> = {}): Holder => ({
  kind: 'jenkins',
  text: 'Waiting for next available executor',
  parts: [],
  machines: [],
  ...over,
});

/** A run that passed: from 9:00 to 10:00, as long as nothing else is said. */
export const ended = (over: Partial<Run> = {}): Run =>
  run({ state: 'passed', startedAt: at('09:00:00'), endedAt: at('10:00:00'), ...over });

/** The answers for run 7 of the past with one build, which took 200 s from 9:00 on, and for what that build did. */
export const baked = (what: Partial<BuildDetail> = {}, over: Partial<Build> = {}): Record<string, Body> => {
  const one = build({ state: 'passed', startedAt: at('09:00:00'), durationMs: 200_000, steps: null, ...over });
  const { job, run: of } = ended();
  return {
    [getGetRunUrl(job, of)]: ended({ state: one.state, builds: [one] }),
    [getGetBuildUrl(job, of, one.part)]: detail(what),
  };
};

/** The largest that a value may be, and how far it is from that. */
export const max = (bound: number, requirement: string | null, distance: number): Limit => ({
  kind: 'max',
  bound,
  requirement,
  distance,
});

/** The smallest that a value may be, and how far it is from that. */
export const min = (bound: number, requirement: string | null, distance: number): Limit => ({
  ...max(bound, requirement, distance),
  kind: 'min',
});

/** A measured value with a largest limit, of which a third is left. */
export const value = (over: Partial<Value> = {}): Value => ({
  name: 'boot time',
  value: 40,
  unit: 's',
  limits: [max(60, 'SRS012', 20)],
  left: 1 / 3,
  standing: 'within',
  ...over,
});

/** How often a test passes: always, in the one run that held it. */
export const reliability = (over: Partial<Reliability> = {}): Reliability => ({
  test: 'checks/board/test_power.py::test_boots',
  name: 'test_boots',
  label: 'Board tests',
  passes: 1,
  runs: 1,
  latest: [{ ...RUN, outcome: 'passed' }],
  ...over,
});

/** A measured value as the latest run has it, of which a third is left. */
export const margin = (over: Partial<Margin> = {}): Margin => ({
  test: 'checks/board/test_power.py::test_boots',
  file: 'checks/board/test_power.py',
  name: 'test_boots',
  value: value(),
  ...RUN,
  latest: [{ job: 'orchard', run: '1', left: 1 / 3 }],
  ...over,
});

/** What the tests tell: one that passed, and no measured value. */
export const insights = (over: Partial<Insights> = {}): Insights => ({
  until: PAST,
  reliability: [reliability()],
  margins: [],
  zero: [],
  ...over,
});

/** What a test did in the past runs: it passed in one, and measured nothing. */
export const testHistory = (over: Partial<TestHistory> = {}): TestHistory => ({
  results: [{ ...RUN, part: 'apple.check', outcome: 'passed', ms: 41_000, reason: null }],
  values: [],
  ...over,
});
