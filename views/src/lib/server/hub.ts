/**
 * Holds what the pages show, in memory, and keeps it current from one background loop.
 * Requests read from here and never wait on Jenkins; each change is pushed to whoever is subscribed.
 * Finished builds are read from Jenkins once and kept on disk.
 */
import { Analyser, analyseStep, junitDetail, type JenkinsBuild, type JunitReport, type Meta, type WorkflowStage } from '../analyse';
import { ConsoleModel } from '../parse/console';
import { HtmlLogParser } from '../parse/html';
import type { AgentView, Artifact, BuildRow, BuildView, CacheSnapshot, Health, JunitCaseDetail, LiveSummary, QueueItem, Snapshot, StepDetail } from '../types';
import type { Bakery } from './bakery';
import type { Jenkins } from './jenkins';
import { MODEL_VERSION, PARSER_VERSION, type Store } from './store';
import { describeFailure } from './upstream';

export interface HubConfig {
	boardLabelPrefix: string;
	jenkinsPublicUrl: string;
	bakeryPublicUrl: string;
	historyDepth: number;
	/** Poll period while someone is looking, and while nobody is. */
	watchedMs: number;
	idleMs: number;
	cachesMs: number;
}

type Listed = { number: number; building: boolean; result: string | null; timestamp: number; duration: number };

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

const BUILD_TREE = 'number,result,building,timestamp,duration,estimatedDuration,actions[parameters[name,value],causes[shortDescription],lastBuiltRevision[SHA1]]';
const KEEP_MODELS = 3;

export const key = (job: string, number: number) => `${job}#${number}`;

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

	constructor(
		readonly cfg: HubConfig,
		private jenkins: Jenkins,
		private bakery: Bakery | null,
		private store: Store
	) {
		if (!bakery) this.cachesSnap = { health: { ok: false, error: 'Bakery is not configured', at: null }, data: null };
		this.ready = this.restore().then(() => this.schedule(0));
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
				view = this.analyser.analyse(job, { ...stored.meta, junit }, model);
				this.analyser.forget(job, number);
				await this.store.save(job, number, { ...stored, parser: PARSER_VERSION, view }, saved, junit);
			}
			this.entries.set(key(job, number), this.blank(job, number, view, true));
		}
	}

	private blank(job: string, number: number, view: BuildView | null, settled: boolean): Entry {
		return { job, number, view, model: null, meta: null, offset: 0, annotator: null, parser: new HtmlLogParser(), settled, artifactsKey: '' };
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
		const m = /^run:(.+)#(\d+)$/.exec(topic);
		return JSON.stringify(m ? (this.entries.get(key(m[1], +m[2]))?.view ?? null) : null);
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
			void this.tick().finally(() => this.schedule(this.watched ? this.cfg.watchedMs : this.cfg.idleMs));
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
		type Item = { fullName?: string; name: string; url?: string; builds?: Listed[]; jobs?: Item[] };
		const builds = `builds[number,building,result,timestamp,duration]{0,${this.cfg.historyDepth}}`;
		const level = (inner: string) => `name,fullName,url,${builds},jobs[${inner}]`;
		const tree = `jobs[${level(level(level('name,fullName,url')))}]`;
		const root = await this.jenkins.json<{ jobs: Item[] }>(`/api/json?tree=${tree}`);
		const out: Array<[string, Listed[]]> = [];
		const walk = (items: Item[]) => {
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
		const computers = await this.jenkins.json<{
			computer: Array<{
				displayName: string;
				offline: boolean;
				offlineCauseReason?: string;
				numExecutors: number;
				assignedLabels: Array<{ name: string }>;
				executors: Array<{ currentExecutable: { url?: string; fullDisplayName?: string } | null }>;
			}>;
		}>('/computer/api/json?tree=computer[displayName,offline,offlineCauseReason,numExecutors,assignedLabels[name],executors[currentExecutable[url,fullDisplayName]]]');
		this.agents = (computers?.computer ?? [])
			.filter((c) => c.numExecutors > 0)
			.map((c) => {
				const exec = c.executors.map((e) => e.currentExecutable).find(Boolean) ?? null;
				const m = exec?.url ? /\/((?:job\/[^/]+\/)+)(\d+)\/?$/.exec(new URL(exec.url, 'http://x').pathname) : null;
				const job = m ? m[1].split('/').filter((_, i) => i % 2 === 1).map(decodeURIComponent).join('/') : null;
				return {
					name: c.displayName,
					labels: c.assignedLabels.map((l) => l.name).filter((l) => l !== c.displayName),
					state: c.offline ? 'offline' : exec ? 'busy' : 'idle',
					offlineReason: c.offline ? c.offlineCauseReason || null : null,
					running: job && m ? { job, number: +m[2], display: exec?.fullDisplayName ?? `${job} #${m[2]}` } : null
				} satisfies AgentView;
			});
		const q = await this.jenkins.json<{ items: Array<{ id: number; why: string | null; inQueueSince: number; stuck: boolean; task: { name: string } }> }>(
			'/queue/api/json?tree=items[id,why,inQueueSince,stuck,task[name]]'
		);
		this.nodesRead = true;
		this.queue = (q?.items ?? []).map((i) => ({ id: i.id, job: i.task.name, why: i.why ?? '', since: i.inQueueSince, stuck: i.stuck }));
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
		const base = `${this.jenkins.jobPath(e.job)}/${e.number}`;
		e.model ??= new ConsoleModel();
		const build = await this.jenkins.json<JenkinsBuild>(`${base}/api/json?tree=${BUILD_TREE}`);
		if (!build) {
			this.entries.delete(key(e.job, e.number));
			return;
		}
		const wf = await this.jenkins.json<{ stages: WorkflowStage[] }>(`${base}/wfapi/describe`).catch(() => null);
		const signature = (wf?.stages ?? []).map((s) => `${s.id}${s.status}`).join();
		let artifacts = e.meta?.artifacts ?? [];
		if (build.building ? signature !== e.artifactsKey : true) {
			const listed = await this.jenkins.json<Artifact[]>(`${base}/wfapi/artifacts`).catch(() => null);
			if (listed) artifacts = listed.map((a) => ({ name: a.name, path: a.path, size: a.size ?? null }));
			e.artifactsKey = signature;
		}
		let changed = false;
		for (;;) {
			const chunk = await this.jenkins.consoleHtml(e.job, e.number, e.offset, e.annotator);
			if (!chunk) break;
			const progressed = chunk.next > e.offset;
			if (progressed) {
				const touched = e.model.apply(e.parser.feed(chunk.html));
				changed ||= touched.size > 0;
			}
			e.offset = chunk.next;
			e.annotator = chunk.annotator ?? e.annotator;
			// A running build reports more data to come even when nothing is left to read now.
			if (!chunk.more || !progressed) break;
		}
		const junit = build.building ? null : await this.jenkins.json<JunitReport>(
			`${base}/testReport/api/json?tree=suites[cases[className,name,status,duration,errorDetails,errorStackTrace,stdout,stderr]]`
		).catch(() => null);
		const meta: Meta = { build, stages: wf?.stages ?? null, artifacts, junit };
		const same = !changed && e.view && JSON.stringify(e.meta?.build) === JSON.stringify(build) && JSON.stringify(e.meta?.stages) === JSON.stringify(meta.stages) && JSON.stringify(e.meta?.artifacts) === JSON.stringify(artifacts);
		e.meta = meta;
		if (same) return;
		e.view = this.analyser.analyse(e.job, meta, e.model);
		if (!build.building) await this.settle(e, meta, junit);
		this.publish(`run:${key(e.job, e.number)}`);
	}

	/** A finished build is written to disk and its console dropped from memory; it is not read again. */
	private async settle(e: Entry, meta: Meta, junit: JunitReport | null): Promise<void> {
		const { junit: _, ...rest } = meta;
		await this.store.save(e.job, e.number, { parser: PARSER_VERSION, model: MODEL_VERSION, meta: rest, view: e.view!, hasJunit: junit !== null }, e.model!.save(), junit);
		e.settled = true;
		e.model = null;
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

	snapshot(): Snapshot {
		const views = [...this.entries.values()].map((e) => e.view).filter((v): v is BuildView => v !== null);
		const boards = new Set(this.agents.filter((a) => a.labels.some((l) => l.startsWith(this.cfg.boardLabelPrefix))).map((a) => a.name));
		const rows = views.flatMap((v) => toRows(v, boards)).sort((a, b) => b.startedAt - a.startedAt || b.number - a.number);
		return {
			now: Date.now(),
			jenkins: this.health,
			agents: this.agents,
			queue: this.queue,
			running: views.filter((v) => v.state === 'running').map(liveSummary),
			rows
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
			this.models.set(k, model);
			while (this.models.size > KEEP_MODELS) this.models.delete(this.models.keys().next().value as string);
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
			return analyseStep(step, view?.state === 'running', false);
		}
		return null;
	}

	/** Raw console text of one step, or of the whole build, with Jenkins' timestamps removed. */
	async rawLog(job: string, number: number, id?: number): Promise<string | null> {
		const e = this.entries.get(key(job, number));
		const model = e && (await this.modelOf(e));
		if (!model) return null;
		return model.linesOf(id).map((l) => l.text).join('\n');
	}

	async junitCase(job: string, number: number, index: number): Promise<JunitCaseDetail | null> {
		const report = await this.store.loadJunit(job, number);
		return report ? junitDetail(report, index) : null;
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
				const withData = await Promise.all(projects.map(async (p) => ({ ...p, usage: await bakery.usage(p.slug), backends: await bakery.backends(p.slug) })));
				const [gcActivity, gcRuns, instance] = await Promise.all([bakery.gcActivity(), bakery.gcRuns(), bakery.instance()]);
				this.cachesOk = Date.now();
				this.cachesSnap = { health: { ok: true, error: null, at: null }, data: { projects: withData, gcActivity, gcRuns, instance } };
			} catch (e) {
				this.cachesSnap = { health: { ok: false, error: describeFailure('Bakery', e), at: this.cachesOk }, data: this.cachesSnap.data };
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
		return this.jenkins.fetch(`${this.jenkins.jobPath(job)}/${number}/artifact/${path.split('/').map(encodeURIComponent).join('/')}`);
	}

	bakeryLink(): string | null {
		return this.cfg.bakeryPublicUrl || null;
	}

	jenkinsLink(job: string, number?: number): string | null {
		if (!this.cfg.jenkinsPublicUrl) return null;
		return `${this.cfg.jenkinsPublicUrl.replace(/\/+$/, '')}${this.jenkins.jobPath(job)}${number ? `/${number}/` : '/'}`;
	}
}

export function toRows(v: BuildView, boardAgents: Set<string>): BuildRow[] {
	return v.lanes.map((lane) => {
		const mine = v.stages.filter((s) => s.lane === lane.machine);
		const stageMs: BuildRow['stageMs'] = {};
		const stageState: BuildRow['stageState'] = {};
		let boardState: BuildRow['boardState'] = null;
		for (const s of mine) {
			const kind = s.name.replace(/\s*\(.*\)$/, '');
			stageMs[kind] = s.durationMs;
			stageState[kind] = s.state;
			if (s.agent && boardAgents.has(s.agent)) boardState = s.state === 'skipped' ? null : s.state;
		}
		return {
			job: v.job, number: v.number, state: lane.state, runState: v.state,
			startedAt: lane.startedAt ?? v.startedAt, durationMs: lane.durationMs ?? (v.state === 'running' ? null : v.durationMs),
			machine: lane.machine, shared: v.lanes.length > 1,
			commit: v.commit, commitMessage: v.commitMessage,
			stageMs, stageState, cache: lane.cache, tests: lane.tests, artifacts: lane.artifacts, boardState
		};
	});
}

/** What the Now page says about a live build. */
export function liveSummary(v: BuildView): LiveSummary {
	return {
		job: v.job, number: v.number, startedAt: v.startedAt, estimatedMs: v.estimatedMs, commit: v.commit, commitMessage: v.commitMessage,
		lanes: v.lanes.map((lane) => {
			const mine = v.stages.filter((s) => s.lane === lane.machine);
			const stage = [...mine].reverse().find((s) => s.state === 'running') ?? mine.at(-1);
			const step = stage?.steps.findLast((s) => s.state === 'running');
			return {
				machine: lane.machine,
				stages: mine.map((s) => ({ name: s.name, state: s.state, agent: s.agent })),
				doing: describeStep(stage?.name, step),
				bitbake: step?.bitbake ? { ...step.bitbake, warnings: [], errors: [] } : null
			};
		})
	};
}

function describeStep(stage: string | undefined, step: import('../types').StepView | undefined): string {
	if (!stage) return 'starting';
	if (step?.bitbake) {
		const p = step.bitbake;
		if (p.phase === 'setscene' && p.setscene) return `${stage}: restoring from cache ${p.setscene.done}/${p.setscene.total}`;
		if (p.tasks) return `${stage}: task ${p.tasks.done}/${p.tasks.total}`;
		return `${stage}: bitbake ${p.phase}`;
	}
	if (step?.pytest) {
		const t = step.pytest;
		const n = t.tests.filter((x) => x.outcome !== 'running').length + t.files.reduce((s, f) => s + f.results.length, 0);
		return `${stage}: ${t.current ?? `tests ${n}/${t.selected ?? '?'}`}`;
	}
	return `${stage}: ${step?.command ?? 'starting'}`;
}
