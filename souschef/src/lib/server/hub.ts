/**
 * Holds what the pages show, in memory, and keeps it current from one background loop.
 * Requests read from here and never wait on Jenkins; each change is pushed to whoever is subscribed.
 * Finished builds are read from Jenkins once and kept on disk.
 */
import {
  Analyser,
  analyseStep,
  applyJunit,
  junitFailureText,
  type JenkinsBuild,
  type JunitReport,
  type Meta,
  type WorkflowStage,
} from '../analyse';
import { ConsoleModel } from '../parse/console';
import { HtmlLogParser } from '../parse/html';
import { derive, boardOf, type Derived } from '../entities';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { BuildRecord, PreviousBuild, RecordState } from '../records';
import { compiledCount } from '../buildview';
import type {
  AgentView,
  Artifact,
  BuildPage,
  BuildView,
  CacheSnapshot,
  Health,
  QueueItem,
  Snapshot,
  StepDetail,
  StepView,
  TestPage,
} from '../types';
import type { Bakery } from './bakery';
import type { Jenkins } from './jenkins';
import { MODEL_VERSION, PARSER_VERSION, type Store } from './store';
import { describeFailure } from './upstream';

/** What the hub is told about its surroundings. */
export interface HubConfig {
  jenkinsPublicUrl: string;
  bakeryPublicUrl: string;
  historyDepth: number;
  /** Poll period while someone is looking, and while nobody is. */
  watchedMs: number;
  idleMs: number;
  cachesMs: number;
  /** A folder of `<job>/<number>/build-<machine>.json`, read before Jenkins' archive; for trying pages without one. */
  recordsDir?: string | undefined;
}

interface Listed {
  number: number;
  building: boolean;
  result: string | null;
  timestamp: number;
  duration: number;
}

interface Entry {
  job: string;
  number: number;
  view: BuildView | null;
  /** Present while the build runs or was recently opened. */
  model: ConsoleModel | null;
  meta: Meta | null;
  offset: number;
  annotator: string | null;
  parser: HtmlLogParser;
  settled: boolean;
  artifactsKey: string;
}

type Listener = (payload: string) => void;

const BUILD_TREE =
  'number,result,building,timestamp,duration,estimatedDuration,actions[parameters[name,value],causes[shortDescription],lastBuiltRevision[SHA1]]';
const KEEP_MODELS = 3;

/** The name an entry is kept under: the job and the build number. */
const key = (job: string, number: number): string => `${job}#${String(number)}`;

/** One agent as Jenkins lists it. */
interface Computer {
  displayName: string;
  offline: boolean;
  offlineCauseReason?: string;
  numExecutors: number;
  assignedLabels: Array<{ name: string }>;
  executors: Array<{ currentExecutable: { url?: string; fullDisplayName?: string } | null }>;
}

/** The run an agent is working on, read from the address of that run; null when it works on none. */
function runningOn(exec: { url?: string; fullDisplayName?: string } | null): AgentView['running'] {
  const m = exec?.url ? /\/((?:job\/[^/]+\/)+)(\d+)\/?$/.exec(new URL(exec.url, 'http://x').pathname) : null;
  if (!m) return null;
  const [, path = '', n = ''] = m;
  const job = path
    .split('/')
    .filter((_, i) => i % 2 === 1)
    .map((part) => decodeURIComponent(part))
    .join('/');
  return { job, number: Number(n), display: exec?.fullDisplayName ?? `${job} #${n}` };
}

/** What one agent shows: its state, and the run it is working on. */
function agentView(c: Computer): AgentView {
  const exec = c.executors.map((e) => e.currentExecutable).find(Boolean) ?? null;
  const reason = c.offlineCauseReason ?? '';
  return {
    name: c.displayName,
    labels: c.assignedLabels.map((l) => l.name).filter((l) => l !== c.displayName),
    state: c.offline ? 'offline' : exec ? 'busy' : 'idle',
    offlineReason: c.offline && reason !== '' ? reason : null,
    running: runningOn(exec),
  };
}

/** Whether two reads of a build hold the same build, stages and artifacts. */
function sameMeta(held: Meta | null, read: Meta): boolean {
  return (
    JSON.stringify(held?.build) === JSON.stringify(read.build) &&
    JSON.stringify(held?.stages) === JSON.stringify(read.stages) &&
    JSON.stringify(held?.artifacts) === JSON.stringify(read.artifacts)
  );
}

/** Everything the pages show, kept current from Jenkins and bakery. */
export class Hub {
  private entries = new Map<string, Entry>();
  private agents: AgentView[] = [];
  private queue: QueueItem[] = [];
  private nodesRead = false;
  private lastOk: number | null = null;
  private health: Health = { ok: true, error: null, at: null };
  private listeners = new Map<string, Set<Listener>>();
  private lastPayload = new Map<string, string>();
  private timer: ReturnType<typeof setTimeout> | null = null;
  private ticking: Promise<void> | null = null;
  private lastTick = 0;
  private lastTouched = 0;
  private cachesSnap: CacheSnapshot = { health: { ok: false, error: null, at: null }, data: null };
  private cachesAt = 0;
  private cachesOk: number | null = null;
  private cachesLoading: Promise<void> | null = null;
  private models = new Map<string, ConsoleModel>();
  private analyser = new Analyser();
  private disposed = false;
  readonly ready: Promise<void>;
  readonly cfg: HubConfig;
  private readonly jenkins: Jenkins;
  private readonly bakery: Bakery | null;
  private readonly store: Store;

  /** Reads what finished builds are on disk, then starts the loop. */
  constructor(cfg: HubConfig, jenkins: Jenkins, bakery: Bakery | null, store: Store) {
    this.cfg = cfg;
    this.jenkins = jenkins;
    this.bakery = bakery;
    this.store = store;
    if (!bakery) this.cachesSnap = { health: { ok: false, error: 'Bakery is not configured', at: null }, data: null };
    this.ready = this.restore().then(() => {
      this.schedule(0);
    });
  }

  /** Stops the loop; used by tests and on shutdown. */
  dispose(): void {
    this.disposed = true;
    if (this.timer) clearTimeout(this.timer);
  }

  private async restore(): Promise<void> {
    for (const [job, number] of await this.store.list()) {
      const stored = await this.store.load(job, number);
      if (!stored) continue;
      if (stored.model !== MODEL_VERSION) {
        await this.store.remove(job, number);
        continue;
      }
      let view = stored.view;
      if (stored.parser !== PARSER_VERSION) {
        const saved = await this.store.loadModel(job, number);
        if (!saved) continue;
        const junit = stored.hasJunit ? await this.store.loadJunit(job, number) : null;
        const model = ConsoleModel.load(saved);
        model.complete = true;
        view = this.analyser.analyse(job, { ...stored.meta, junit }, model);
        this.analyser.forget(job, number);
        await this.store.save(job, number, { ...stored, parser: PARSER_VERSION, view }, saved, junit);
      }
      this.entries.set(key(job, number), this.blank(job, number, view, true));
    }
  }

  private blank(job: string, number: number, view: BuildView | null, settled: boolean): Entry {
    return {
      job,
      number,
      view,
      model: null,
      meta: null,
      offset: 0,
      annotator: null,
      parser: new HtmlLogParser(),
      settled,
      artifactsKey: '',
    };
  }

  // ---- who is looking -------------------------------------------------------------------------------------------

  private get watched(): boolean {
    return [...this.listeners.values()].some((s) => s.size > 0) || Date.now() - this.lastTouched < 15000;
  }

  /** A request arrived: make the next refresh prompt, and refresh now if the data is stale. */
  touch(): void {
    this.lastTouched = Date.now();
    if (Date.now() - this.lastTick > this.cfg.watchedMs) this.schedule(0);
  }

  subscribe(topic: string, listener: Listener): () => void {
    let set = this.listeners.get(topic);
    if (!set) this.listeners.set(topic, (set = new Set()));
    set.add(listener);
    listener(this.payload(topic));
    this.touch();
    if (topic === 'caches') void this.refreshCaches();
    return () => {
      set.delete(listener);
      if (!set.size) this.listeners.delete(topic);
    };
  }

  private payload(topic: string): string {
    if (topic === 'core') return JSON.stringify(this.snapshot());
    if (topic === 'caches') return JSON.stringify(this.cachesSnap);
    const t = /^test:(.+)#(\d+):([^:]+):(.+)$/.exec(topic);
    if (t) {
      const [, job = '', number = '', board = '', dir = ''] = t;
      return JSON.stringify(this.testPage(job, Number(number), board, dir));
    }
    const b = /^build:(.+)#(\d+):([^:]+)$/.exec(topic);
    if (!b) return 'null';
    const [, job = '', number = '', board = ''] = b;
    return JSON.stringify(this.buildPage(job, Number(number), board));
  }

  private publish(topic: string): void {
    const set = this.listeners.get(topic);
    if (!set?.size) return;
    const payload = this.payload(topic);
    const stable = topic === 'core' ? payload.replace(/^\{"now":\d+/, '{"now":0') : payload;
    if (this.lastPayload.get(topic) === stable) return;
    this.lastPayload.set(topic, stable);
    for (const l of set) l(payload);
  }

  private publishAll(): void {
    for (const topic of this.listeners.keys()) this.publish(topic);
  }

  // ---- the loop -------------------------------------------------------------------------------------------------

  private schedule(ms: number): void {
    if (this.disposed) return;
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      this.timer = null;
      void this.tick().finally(() => {
        this.schedule(this.watched ? this.cfg.watchedMs : this.cfg.idleMs);
      });
    }, ms);
  }

  private tick(): Promise<void> {
    this.ticking ??= this.refresh().finally(() => {
      this.ticking = null;
      this.lastTick = Date.now();
    });
    return this.ticking;
  }

  /** One pass: the job and build list, agents and queue, then every build that is not settled. */
  async refresh(): Promise<void> {
    try {
      const listed = await this.list();
      const watched = this.watched;
      if (watched || !this.nodesRead) await this.loadNodes();
      if (watched) void this.refreshCaches();
      for (const [job, builds] of listed) {
        for (const b of builds) await this.follow(job, b, watched);
        await this.prune(job, builds);
      }
      this.lastOk = Date.now();
      this.health = { ok: true, error: null, at: null };
    } catch (e) {
      this.health = { ok: false, error: describeFailure('Jenkins', e), at: this.lastOk };
    }
    this.publishAll();
  }

  private async list(): Promise<Array<[string, Listed[]]>> {
    interface Item {
      fullName?: string;
      name: string;
      url?: string;
      builds?: Listed[];
      jobs?: Item[];
    }
    const builds = `builds[number,building,result,timestamp,duration]{0,${String(this.cfg.historyDepth)}}`;
    const level = (inner: string): string => `name,fullName,url,${builds},jobs[${inner}]`;
    const tree = `jobs[${level(level(level('name,fullName,url')))}]`;
    const root = await this.jenkins.json<{ jobs: Item[] }>(`/api/json?tree=${tree}`);
    const out: Array<[string, Listed[]]> = [];
    const walk = (items: Item[]): void => {
      for (const i of items) {
        const name = i.fullName ?? i.name;
        if (i.builds) {
          if (i.url) this.jenkins.register(name, i.url);
          out.push([name, i.builds]);
        }
        if (i.jobs) walk(i.jobs);
      }
    };
    walk(root?.jobs ?? []);
    return out;
  }

  private async loadNodes(): Promise<void> {
    const computers = await this.jenkins.json<{ computer: Computer[] }>(
      '/computer/api/json?tree=computer[displayName,offline,offlineCauseReason,numExecutors,assignedLabels[name],executors[currentExecutable[url,fullDisplayName]]]',
    );
    this.agents = (computers?.computer ?? []).filter((c) => c.numExecutors > 0).map((c) => agentView(c));
    const q = await this.jenkins.json<{
      items: Array<{
        id: number;
        why: string | null;
        inQueueSince: number;
        stuck: boolean;
        task: { name: string; url?: string };
      }>;
    }>('/queue/api/json?tree=items[id,why,inQueueSince,stuck,task[name,url]]');
    this.nodesRead = true;
    this.queue = (q?.items ?? []).map((i) => ({
      id: i.id,
      job: (i.task.url ? this.jenkins.nameOf(i.task.url) : null) ?? i.task.name,
      why: i.why ?? '',
      since: i.inQueueSince,
      stuck: i.stuck,
    }));
  }

  /** Brings one listed build up to date; a settled build costs nothing. */
  private async follow(job: string, b: Listed, watched: boolean): Promise<void> {
    const k = key(job, b.number);
    let e = this.entries.get(k);
    if (e?.settled) return;
    if (!e) {
      e = this.blank(job, b.number, null, false);
      this.entries.set(k, e);
    }
    if (b.building && e.view && !watched) return;
    try {
      await this.update(e);
    } catch (err) {
      if (!e.view) this.entries.delete(k);
      throw err;
    }
  }

  private async update(e: Entry): Promise<void> {
    const base = `${this.jenkins.jobPath(e.job)}/${String(e.number)}`;
    const model = (e.model ??= new ConsoleModel());
    const build = await this.jenkins.json<JenkinsBuild>(`${base}/api/json?tree=${BUILD_TREE}`);
    // One "not found" while Jenkins restarts is not a deletion: a held build stays until the job's list drops it.
    if (!build) {
      if (!e.view) this.entries.delete(key(e.job, e.number));
      return;
    }
    const wf = await this.jenkins.json<{ stages: WorkflowStage[] }>(`${base}/wfapi/describe`).catch(() => null);
    const artifacts = await this.readArtifacts(
      e,
      base,
      build.building,
      (wf?.stages ?? []).map((s) => `${s.id}${s.status}`).join(),
    );
    const changed = await this.readConsole(e, model);
    const junit = build.building
      ? null
      : await this.jenkins
          .json<JunitReport>(
            `${base}/testReport/api/json?tree=suites[cases[className,name,status,duration,errorDetails,errorStackTrace,stdout,stderr]]`,
          )
          .catch(() => null);
    const meta: Meta = { build, stages: wf?.stages ?? null, artifacts, junit };
    const same = !changed && e.view !== null && sameMeta(e.meta, meta);
    e.meta = meta;
    if (same) return;
    e.view = this.analyser.analyse(e.job, meta, model);
    if (!build.building) await this.settle(e, meta, junit);
    this.publishAll();
  }

  /** The archived files of a build; a running build is asked again only when its stages moved on. */
  private async readArtifacts(e: Entry, base: string, building: boolean, signature: string): Promise<Artifact[]> {
    let artifacts = e.meta?.artifacts ?? [];
    if (!building || signature !== e.artifactsKey) {
      const listed = await this.jenkins.json<Artifact[]>(`${base}/wfapi/artifacts`).catch(() => null);
      if (listed) artifacts = listed.map((a) => ({ name: a.name, path: a.path, size: a.size ?? null }));
      e.artifactsKey = signature;
    }
    return artifacts;
  }

  /** Feeds the console from where the last read stopped into the model. True when any node changed. */
  private async readConsole(e: Entry, model: ConsoleModel): Promise<boolean> {
    let changed = false;
    for (;;) {
      const chunk = await this.jenkins.consoleHtml(e.job, e.number, e.offset, e.annotator);
      if (!chunk) break;
      const progressed = chunk.next > e.offset;
      if (progressed) {
        const touched = model.apply(e.parser.feed(chunk.html));
        changed ||= touched.size > 0;
      }
      e.offset = chunk.next;
      e.annotator = chunk.annotator ?? e.annotator;
      // A running build reports more data to come even when nothing is left to read now.
      if (!chunk.more || !progressed) break;
    }
    return changed;
  }

  /** A finished build is written to disk and its console dropped from memory; it is not read again. */
  private async settle(e: Entry, meta: Meta, junit: JunitReport | null): Promise<void> {
    const rest: Omit<Meta, 'junit'> = { build: meta.build, stages: meta.stages, artifacts: meta.artifacts };
    await this.store.save(
      e.job,
      e.number,
      { parser: PARSER_VERSION, model: MODEL_VERSION, meta: rest, view: e.view!, hasJunit: junit !== null },
      e.model!.save(),
      junit,
    );
    e.settled = true;
    e.model = null;
    void this.keepRecords(e);
    e.meta = null;
    this.analyser.forget(e.job, e.number);
  }

  private async prune(job: string, builds: Listed[]): Promise<void> {
    if (!builds.length) return;
    const keep = new Set(builds.map((b) => b.number));
    for (const e of [...this.entries.values()]) {
      if (e.job === job && !keep.has(e.number)) {
        this.entries.delete(key(job, e.number));
        await this.store.remove(job, e.number);
      }
    }
  }

  // ---- reading --------------------------------------------------------------------------------------------------

  private derivations = new WeakMap<BuildView, Derived>();

  private derived(v: BuildView): Derived {
    let d = this.derivations.get(v);
    if (!d) this.derivations.set(v, (d = derive(v)));
    return d;
  }

  private views(): BuildView[] {
    return [...this.entries.values()].map((e) => e.view).filter((v): v is BuildView => v !== null);
  }

  snapshot(): Snapshot {
    const all = this.views().map((v) => this.derived(v));
    const newest = <T extends { startedAt: number | null; number: number }>(a: T, b: T): number =>
      (b.startedAt ?? 0) - (a.startedAt ?? 0) || b.number - a.number;
    return {
      now: Date.now(),
      jenkins: this.health,
      bakery: this.bakery ? this.cachesSnap.health : null,
      agents: this.agents,
      queue: this.queue,
      builds: all.flatMap((d) => d.builds).sort(newest),
      tests: all.flatMap((d) => d.tests).sort(newest),
      coming: all.flatMap((d) => d.coming),
    };
  }

  private pageParts(job: string, number: number) {
    const view = this.run(job, number);
    return view ? { view, d: this.derived(view) } : null;
  }

  private others(
    d: Derived,
    skip: { kind: 'build' | 'test'; board: string | null; dir: string | null },
    skipBuildOf?: string | null,
  ): TestPage['others'] {
    return [
      ...d.builds.map((b) => ({
        kind: 'build' as const,
        label: b.label,
        board: b.board,
        dir: null,
        verdict: b.verdict,
        state: b.state,
      })),
      ...d.tests.map((t) => ({
        kind: 'test' as const,
        label: t.label,
        board: t.board,
        dir: t.dir,
        verdict: t.verdict,
        state: t.state,
      })),
    ].filter(
      (o) =>
        !(o.kind === skip.kind && o.board === skip.board && o.dir === skip.dir) &&
        !(o.kind === 'build' && skipBuildOf !== undefined && o.board === skipBuildOf),
    );
  }

  testPage(job: string, number: number, board: string, dir: string): TestPage | null {
    const p = this.pageParts(job, number);
    const run = p?.d.tests.find((t) => t.board === boardOf(board) && t.dir === dir);
    if (!p || !run) return null;
    const step =
      run.stepId === null
        ? null
        : (p.view.stages.find((s) => s.id === run.stageId)?.steps.find((s) => s.id === run.stepId) ?? null);
    const build = p.d.builds.find((b) => b.board === run.board) ?? null;
    return {
      run,
      step: step && this.withEarlier(step, p.view, run.board, run.dir),
      build,
      others: this.others(p.d, { kind: 'test', board: run.board, dir: run.dir }, run.board),
      jenkinsLink: this.jenkinsLink(job, number),
    };
  }

  buildPage(job: string, number: number, board: string): BuildPage | null {
    const p = this.pageParts(job, number);
    const build = p?.d.builds.find((b) => b.board === boardOf(board));
    if (!p || !build) return null;
    const stage = p.view.stages.find((s) => s.id === build.stageId);
    return {
      build,
      steps: (stage?.steps ?? []).filter((s) => build.stepIds.includes(s.id)),
      tests: p.d.tests.filter((t) => t.board === build.board),
      coming: p.d.coming.filter((c) => c.board === build.board && c.kind === 'test'),
      others: this.others(p.d, { kind: 'build', board: build.board, dir: null }),
      jenkinsLink: this.jenkinsLink(job, number),
    };
  }

  /** For each failed test: the last earlier run of the same board and suite that ran it, and how it went. */
  private withEarlier(step: StepView, view: BuildView, board: string | null, dir: string): StepView {
    if (!step.pytest?.tests.some((t) => t.outcome === 'failed' || t.outcome === 'error')) return step;
    const earlier = this.views()
      .filter((v) => v !== view && v.startedAt < view.startedAt)
      .sort((a, b) => b.startedAt - a.startedAt);
    const found = new Map<string, { job: string; number: number; failed: boolean }>();
    for (const v of earlier) {
      const t = this.derived(v).tests.find((x) => x.board === board && x.dir === dir && x.stepId !== null);
      const s = t && v.stages.find((x) => x.id === t.stageId)?.steps.find((x) => x.id === t.stepId);
      for (const row of s?.pytest?.tests ?? []) {
        if (!found.has(row.id)) {
          found.set(row.id, {
            job: v.job,
            number: v.number,
            failed: row.outcome === 'failed' || row.outcome === 'error',
          });
        }
      }
    }
    return {
      ...step,
      pytest: {
        ...step.pytest,
        tests: step.pytest.tests.map((t) =>
          t.outcome === 'failed' || t.outcome === 'error' ? { ...t, earlier: found.get(t.id) ?? null } : t,
        ),
      },
    };
  }

  run(job: string, number: number): BuildView | null {
    return this.entries.get(key(job, number))?.view ?? null;
  }

  /** Waits for the first pass over Jenkins only when there is nothing at all to show yet. */
  async firstPass(timeoutMs: number): Promise<void> {
    if (this.lastTick > 0 || this.entries.size > 0) return;
    await Promise.race([this.tick(), new Promise((r) => setTimeout(r, timeoutMs))]);
  }

  /** A build the loop has not met yet (a link typed by hand): read it now. */
  async open(job: string, number: number): Promise<BuildView | null> {
    this.touch();
    const k = key(job, number);
    if (!this.entries.has(k)) {
      const e = this.blank(job, number, null, false);
      this.entries.set(k, e);
      try {
        await this.update(e);
      } catch (err) {
        this.entries.delete(k);
        throw err;
      }
      if (!e.view) this.entries.delete(k);
    }
    return this.entries.get(k)?.view ?? null;
  }

  private async modelOf(e: Entry): Promise<ConsoleModel | null> {
    if (e.model) return e.model;
    const k = key(e.job, e.number);
    let model = this.models.get(k);
    if (!model) {
      const saved = await this.store.loadModel(e.job, e.number);
      if (!saved) return null;
      model = ConsoleModel.load(saved);
      model.complete = e.settled;
      this.models.set(k, model);
      while (this.models.size > KEEP_MODELS) this.models.delete(this.models.keys().next().value!);
    }
    return model;
  }

  /** One step with its bulk text, read from the live console or the one on disk. */
  async stepDetail(job: string, number: number, id: number): Promise<StepDetail | null> {
    const e = this.entries.get(key(job, number));
    const model = e && (await this.modelOf(e));
    if (!e || !model) return null;
    for (const stage of model.stages()) {
      const step = stage.steps.find((s) => s.id === id);
      if (!step) continue;
      const view = e.view?.stages.flatMap((s) => s.steps).find((s) => s.id === id);
      return applyJunit(
        analyseStep(step, view?.state === 'running', view?.state === 'aborted'),
        e.settled ? await this.store.loadJunit(job, number) : null,
      );
    }
    return null;
  }

  /** Raw console text of one step, or of the whole build, with Jenkins' timestamps removed. */
  async rawLog(job: string, number: number, id?: number): Promise<string | null> {
    const e = this.entries.get(key(job, number));
    const model = e && (await this.modelOf(e));
    if (!model) return null;
    return model
      .linesOf(id)
      .map((l) => l.text)
      .join('\n');
  }

  /** One test's output from line `after`, and its failure text; read from the live console or the stored one. */
  async testOutput(
    job: string,
    number: number,
    board: string,
    dir: string,
    testId: string,
    after: number,
  ): Promise<{ lines: string[]; total: number; failure: string[] } | null> {
    const page = this.testPage(job, number, board, dir);
    const e = this.entries.get(key(job, number));
    const model = e && (await this.modelOf(e));
    if (!page || page.run.stepId === null || !model) return null;
    const stage = model.stages().find((s) => s.id === page.run.stageId);
    const log = stage?.steps.find((s) => s.id === page.run.stepId);
    if (!log) return null;
    let step = analyseStep(log, page.step?.state === 'running', page.step?.state === 'aborted');
    const junit = e.settled ? await this.store.loadJunit(job, number) : null;
    step = applyJunit(step, junit);
    const row = step.pytest?.tests.find((t) => t.id === testId);
    if (!row) return null;
    const failure = row.failure.length ? row.failure : junit ? (junitFailureText(junit, testId) ?? []) : [];
    return { lines: row.output.slice(after), total: row.output.length, failure };
  }

  /**
   * The record a finished build's run archived (`records/build-<machine>.json`). It is read from Jenkins once, when the
   * run is over, and kept on disk; before that, or when the run archived none, the answer says so.
   */
  async record(job: string, number: number, board: string): Promise<RecordState> {
    const machine = boardOf(board);
    const e = this.entries.get(key(job, number));
    if (!e?.view || !machine) return { status: 'none' };
    const file = `build-${machine}.json`;
    const parse = (text: string): RecordState => {
      try {
        const record = JSON.parse(text) as { schema?: unknown } | null;
        return record?.schema === 1
          ? { status: 'ready', record: record as BuildRecord, previous: null, earlierCompiled: [] }
          : { status: 'error', message: 'The record is of a kind this page does not read' };
      } catch {
        return { status: 'error', message: 'The record could not be read' };
      }
    };
    if (this.cfg.recordsDir) {
      const path = join(this.cfg.recordsDir, job, String(number), file);
      if (existsSync(path)) return this.withPrevious(parse(readFileSync(path, 'utf8')), job, number, machine);
    }
    if (e.view.state === 'running' || !e.settled) return { status: 'pending' };
    const kept = await this.store.loadRecord(job, number, machine);
    if (kept) return this.withPrevious(parse(kept), job, number, machine);
    const artifact = e.view.artifacts.find((a) => a.path === `records/${file}` || a.path.endsWith(`/records/${file}`));
    if (!artifact) return { status: 'none' };
    try {
      const res = await this.download(job, number, artifact.path);
      if (!res) return { status: 'none' };
      const text = await res.text();
      const state = parse(text);
      if (state.status === 'ready') await this.store.saveRecord(job, number, machine, text);
      return await this.withPrevious(state, job, number, machine);
    } catch (err) {
      return { status: 'error', message: describeFailure('Jenkins', err) };
    }
  }

  private async withPrevious(state: RecordState, job: string, number: number, machine: string): Promise<RecordState> {
    if (state.status !== 'ready') return state;
    const earlier = [...this.entries.values()]
      .filter((x) => x.job === job && x.number < number && x.view)
      .map((x) => x.number)
      .sort((a, b) => b - a)
      .slice(0, 10);
    let previous: PreviousBuild | null = null;
    const earlierCompiled: number[] = [];
    for (const n of earlier) {
      const text = await this.keptRecord(job, n, machine);
      if (!text) continue;
      try {
        const r = JSON.parse(text) as BuildRecord;
        earlierCompiled.push(compiledCount(r));
        const last = r.calls.findLast((c) => c.image);
        previous ??= {
          job,
          number: n,
          layers: r.calls.findLast((c) => c.layers)?.layers ?? null,
          packages: last?.image?.packages ?? null,
          rootfs_kib: last?.image?.rootfs_kib ?? null,
        };
      } catch {
        continue;
      }
    }
    return { ...state, previous, earlierCompiled };
  }

  /** The text of an earlier build's record: the stored one, else the records folder's; null when neither is there. */
  private async keptRecord(job: string, number: number, machine: string): Promise<string | null> {
    const stored = await this.store.loadRecord(job, number, machine);
    if (stored) return stored;
    if (!this.cfg.recordsDir) return null;
    const path = join(this.cfg.recordsDir, job, String(number), `build-${machine}.json`);
    return existsSync(path) ? readFileSync(path, 'utf8') : null;
  }

  /** A finished run's records are read once, when it settles, so a page never waits for Jenkins to show them. */
  private async keepRecords(e: Entry): Promise<void> {
    for (const a of e.view?.artifacts ?? []) {
      const m = /(?:^|\/)records\/build-(.+)\.json$/.exec(a.path);
      const [, machine = ''] = m ?? [];
      if (!m || (await this.store.loadRecord(e.job, e.number, machine))) continue;
      try {
        const res = await this.download(e.job, e.number, a.path);
        if (res) await this.store.saveRecord(e.job, e.number, machine, await res.text());
      } catch {
        /* the page asks again when it is opened */
      }
    }
  }

  // ---- bakery ---------------------------------------------------------------------------------------------------

  caches(): CacheSnapshot {
    if (Date.now() - this.cachesAt > this.cfg.cachesMs) void this.refreshCaches();
    return this.cachesSnap;
  }

  async refreshCaches(): Promise<void> {
    if (!this.bakery || this.cachesLoading || Date.now() - this.cachesAt < this.cfg.cachesMs) return;
    const bakery = this.bakery;
    this.cachesLoading = (async () => {
      try {
        const projects = await bakery.projects();
        const withData = await Promise.all(
          projects.map(async (p) => ({
            ...p,
            usage: await bakery.usage(p.slug),
            backends: await bakery.backends(p.slug),
          })),
        );
        const [gcActivity, gcRuns, instance] = await Promise.all([
          bakery.gcActivity(),
          bakery.gcRuns(),
          bakery.instance(),
        ]);
        this.cachesOk = Date.now();
        this.cachesSnap = {
          health: { ok: true, error: null, at: null },
          data: { projects: withData, gcActivity, gcRuns, instance },
        };
      } catch (e) {
        this.cachesSnap = {
          health: { ok: false, error: describeFailure('Bakery', e), at: this.cachesOk },
          data: this.cachesSnap.data,
        };
      }
      this.cachesAt = Date.now();
      this.publish('caches');
    })().finally(() => {
      this.cachesLoading = null;
    });
    await this.cachesLoading;
  }

  get hasBakery(): boolean {
    return this.bakery !== null;
  }

  download(job: string, number: number, path: string): Promise<Response> | null {
    const view = this.run(job, number);
    if (!view?.artifacts.some((a) => a.path === path)) return null;
    return this.jenkins.fetch(
      `${this.jenkins.jobPath(job)}/${String(number)}/artifact/${path
        .split('/')
        .map((part) => encodeURIComponent(part))
        .join('/')}`,
    );
  }

  bakeryLink(): string | null {
    return this.cfg.bakeryPublicUrl || null;
  }

  jenkinsLink(job: string, number?: number): string | null {
    if (!this.cfg.jenkinsPublicUrl) return null;
    const root = this.cfg.jenkinsPublicUrl.replace(/\/+$/, '');
    return `${root}${this.jenkins.jobPath(job)}${number ? `/${String(number)}/` : '/'}`;
  }
}
