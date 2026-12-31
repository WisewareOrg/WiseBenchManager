import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { ConsoleModel } from '../parse/console';
import { parsePytest } from '../parse/pytest';
import type { BuildView } from '../types';
import { Hub } from './hub';
import { Jenkins } from './jenkins';
import { MODEL_VERSION, PARSER_VERSION, Store } from './store';

const config = { boardLabelPrefix: 'board-', jenkinsPublicUrl: '', bakeryPublicUrl: '', historyDepth: 30, watchedMs: 1e9, idleMs: 1e9, cachesMs: 1e9 };
const dirs: string[] = [];
afterEach(async () => {
	await Promise.all(dirs.splice(0).map((d) => rm(d, { recursive: true, force: true })));
});

const view = (number: number): BuildView => ({
	job: 'j', number, state: 'passed', startedAt: 1, durationMs: 1, estimatedMs: null, cause: null, params: {}, commit: 'abc1234', commitMessage: 'm',
	lanes: [], stages: [], artifacts: [], junit: null, warnings: 0, errors: 0, failureLines: [], plan: null
});

describe('what the loop asks Jenkins', () => {
	it('never reads a finished build that is already on disk, across a restart, and asks little while nobody watches', async () => {
		const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
		dirs.push(dir);
		const store = new Store(dir);
		const meta = { build: { number: 1, result: 'SUCCESS', building: false, timestamp: 1, duration: 1, actions: [] }, stages: null, artifacts: [] };
		await store.save('j', 1, { parser: PARSER_VERSION, model: MODEL_VERSION, meta, view: view(1), hasJunit: false }, new ConsoleModel().save(), null);

		const asked: string[] = [];
		const mock = (async (url: string) => {
			asked.push(String(url));
			if (String(url).includes('/api/json?tree=jobs')) {
				return new Response(JSON.stringify({ jobs: [{ name: 'j', fullName: 'j', url: 'http://jenkins.invalid/job/j/', builds: [{ number: 1, building: false, result: 'SUCCESS', timestamp: 1, duration: 1 }] }] }));
			}
			if (String(url).includes('/computer/')) return new Response(JSON.stringify({ computer: [] }));
			return new Response(JSON.stringify({ items: [] }));
		}) as unknown as typeof fetch;

		const hub = new Hub(config, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mock), null, store);
		await hub.ready;
		hub.dispose();
		expect(hub.snapshot().builds).toEqual([]);
		expect(hub.run('j', 1)?.commit).toBe('abc1234');

		await hub.refresh();
		await hub.refresh();
		expect(asked.filter((u) => u.includes('/job/'))).toEqual([]);
		// With nobody watching, agents are read once and then left alone.
		expect(asked.filter((u) => u.includes('/computer/'))).toHaveLength(1);
		expect(asked.filter((u) => u.includes('tree=jobs'))).toHaveLength(2);
	});

	it('re-reads the stored console, not Jenkins, when the parsers have changed', async () => {
		const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
		dirs.push(dir);
		const store = new Store(dir);
		const meta = { build: { number: 2, result: 'FAILURE', building: false, timestamp: 1, duration: 1, actions: [] }, stages: null, artifacts: [] };
		await store.save('j', 2, { parser: PARSER_VERSION - 1, model: MODEL_VERSION, meta, view: { ...view(2), state: 'unknown' }, hasJunit: false }, new ConsoleModel().save(), null);
		const asked: string[] = [];
		const hub = new Hub(config, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, (async (u: string) => (asked.push(u), new Response('{}'))) as unknown as typeof fetch), null, store);
		await hub.ready;
		hub.dispose();
		expect(hub.run('j', 2)?.state).toBe('failed');
		expect(asked).toEqual([]);
		expect((await store.load('j', 2))?.parser).toBe(PARSER_VERSION);
	});
});

describe('reading a console that arrives in several chunks', () => {
	it('gives output in a later chunk to the step that was writing, and keeps the finished build on disk', async () => {
		const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
		dirs.push(dir);
		const first = readFileSync(new URL('../../../tests/fixtures/progressive-html.txt', import.meta.url), 'utf8');
		const second = '<span class="timestamp"><b>10:23:05</b> </span><span style="display: none">[2026-12-31T10:23:05.994Z]</span> NOTE: later chunk line\n';
		const writer = Number([...first.matchAll(/pipeline-node-(\d+)/g)].at(-1)![1]);
		const build = { number: 1, result: 'SUCCESS', building: false, timestamp: 1, duration: 1, actions: [] };
		const json = (o: unknown) => new Response(JSON.stringify(o));
		const mock = (async (url: string) => {
			const u = String(url);
			if (u.includes('tree=jobs')) return json({ jobs: [{ name: 'j', fullName: 'j', url: 'http://jenkins.invalid/job/j/', builds: [build] }] });
			if (u.includes('progressiveHtml?start=0')) return new Response(first, { headers: { 'x-text-size': '100', 'x-more-data': 'true' } });
			if (u.includes('progressiveHtml?start=100')) return new Response(second, { headers: { 'x-text-size': '150', 'x-more-data': 'false' } });
			if (u.includes('/api/json?tree=number')) return json(build);
			if (u.includes('/computer/')) return json({ computer: [] });
			if (u.includes('/queue/')) return json({ items: [] });
			return new Response('', { status: 404 });
		}) as unknown as typeof fetch;
		const store = new Store(dir);
		const hub = new Hub(config, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mock), null, store);
		await hub.ready;
		hub.dispose();
		await hub.refresh();
		expect(await hub.rawLog('j', 1, writer)).toContain('NOTE: later chunk line');
		expect((await store.load('j', 1))?.view.state).toBe('passed');
		expect((await store.loadModel('j', 1))?.nodes.find((n) => n.id === writer)?.lines.at(-1)?.[1]).toBe('NOTE: later chunk line');
	});
});

describe('which agent is a board', () => {
	it('classifies a test run again when the boards become known after the build was restored', async () => {
		const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
		dirs.push(dir);
		const store = new Store(dir);
		const pytest = parsePytest([{ t: 1, text: '= test session starts =' }, { t: 1, text: '= 1 passed in 1s =' }]);
		const stage = { id: 1, name: 'board (a)', lane: 'a', agent: 'bench', state: 'passed' as const, startedAt: 1, firstStepAt: 1, waitedMs: 0, endedAt: 2, durationMs: 1,
			steps: [{ id: 2, tool: 'sh', command: 'pytest tests/target_suite', kind: 'pytest' as const, lineCount: 1, startedAt: 1, endedAt: 2, lastAt: 2, state: 'passed' as const, bitbake: null, pytest, tail: [], cachePush: null }] };
		const meta = { build: { number: 1, result: 'SUCCESS', building: false, timestamp: 1, duration: 1, actions: [] }, stages: null, artifacts: [] };
		await store.save('j', 1, { parser: PARSER_VERSION, model: MODEL_VERSION, meta, view: { ...view(1), stages: [stage] }, hasJunit: false }, new ConsoleModel().save(), null);
		const mock = (async (u: string) => {
			if (String(u).includes('/computer/')) return new Response(JSON.stringify({ computer: [{ displayName: 'bench', offline: false, numExecutors: 1, assignedLabels: [{ name: 'board-a' }], executors: [{ currentExecutable: null }] }] }));
			if (String(u).includes('/queue/')) return new Response(JSON.stringify({ items: [] }));
			return new Response(JSON.stringify({ jobs: [] }));
		}) as unknown as typeof fetch;
		const hub = new Hub(config, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mock), null, store);
		await hub.ready;
		hub.dispose();
		expect(hub.snapshot().tests.map((t) => t.suite)).toEqual(['host']);
		await hub.refresh();
		expect(hub.snapshot().tests.map((t) => t.suite)).toEqual(['board']);
	});
});

describe('the record a run archived for a build', () => {
	const recordJson = JSON.stringify({ schema: 1, machine: 'a', job: 'j', number: 1, commit: null, finished: true, result: 'passed', image: null, calls: [], collector: { version: 1, baseline: [], errors: [], updated: 0 } });
	const settled = async (artifacts: Array<{ name: string; path: string; size: number | null }>) => {
		const dir = await mkdtemp(join(tmpdir(), 'souschef-'));
		dirs.push(dir);
		const store = new Store(dir);
		const meta = { build: { number: 1, result: 'SUCCESS', building: false, timestamp: 1, duration: 1, actions: [] }, stages: null, artifacts };
		await store.save('j', 1, { parser: PARSER_VERSION, model: MODEL_VERSION, meta, view: { ...view(1), artifacts }, hasJunit: false }, new ConsoleModel().save(), null);
		return store;
	};

	it('is read from Jenkins once and then from disk, and says plainly when the run archived none', async () => {
		const store = await settled([{ name: 'build-a.json', path: 'records/build-a.json', size: 10 }]);
		let reads = 0;
		const mock = (async (u: string) => {
			if (String(u).includes('/artifact/records/build-a.json')) {
				reads++;
				return new Response(recordJson);
			}
			return new Response('{}');
		}) as unknown as typeof fetch;
		const hub = new Hub(config, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mock), null, store);
		await hub.ready;
		hub.dispose();
		expect((await hub.record('j', 1, 'a')).status).toBe('ready');
		expect((await hub.record('j', 1, 'a')).status).toBe('ready');
		expect(reads).toBe(1);
		expect(await store.loadRecord('j', 1, 'a')).toBe(recordJson);
		expect(await hub.record('j', 1, 'b')).toEqual({ status: 'none' });
	});

	it('reports a record it cannot read, and reads one from the records folder when that is set', async () => {
		const store = await settled([{ name: 'build-a.json', path: 'records/build-a.json', size: 10 }]);
		const hub = new Hub(config, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, (async () => new Response('not json')) as unknown as typeof fetch), null, store);
		await hub.ready;
		hub.dispose();
		expect((await hub.record('j', 1, 'a')).status).toBe('error');
		const folder = await mkdtemp(join(tmpdir(), 'souschef-'));
		dirs.push(folder);
		await mkdir(join(folder, 'j', '1'), { recursive: true });
		await writeFile(join(folder, 'j', '1', 'build-a.json'), recordJson);
		const withFolder = new Hub({ ...config, recordsDir: folder }, new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, (async () => new Response('x', { status: 503 })) as unknown as typeof fetch), null, store);
		await withFolder.ready;
		withFolder.dispose();
		expect((await withFolder.record('j', 1, 'a')).status).toBe('ready');
	});
});
