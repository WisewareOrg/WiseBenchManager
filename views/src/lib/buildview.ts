/** Figures and sentences for a build page, worked out from its record. Pure: the same record always gives the same page. */
import type { BuildRecord, CallRecord } from './records';
import { dur, n, pct, plural } from './words';

export interface TaskRow {
	recipe: string;
	version: string;
	task: string;
	/** Milliseconds from the start of the build's first call. */
	start: number;
	end: number;
	outcome: number;
	cpuMs: number | null;
	rssKib: number | null;
	written: number | null;
	call: number;
}

export interface RecipeRow {
	recipe: string;
	version: string;
	layer: string;
	/** Task times added up: tasks overlap, so the sum exceeds the build. */
	taskMs: number;
	cpuMs: number;
	ran: number;
	restored: number;
	compiled: boolean;
	tasks: TaskRow[];
}

/** Every call laid on one axis, in order, with the gaps between them as they were. */
export function timeline(r: BuildRecord): { origin: number; length: number; offsets: number[] } {
	const starts = r.calls.map((c) => c.started_ms ?? 0);
	const origin = starts[0] ?? 0;
	const offsets = starts.map((s) => s - origin);
	const length = Math.max(0, ...r.calls.map((c, i) => offsets[i] + c.duration_ms));
	return { origin, length, offsets };
}

export function tasks(r: BuildRecord): TaskRow[] {
	const { offsets } = timeline(r);
	return r.calls.flatMap((c, call) =>
		c.tasks.map(([recipe, version, task, start, end, outcome, cpu, rss, written]) => ({
			recipe, version, task, start: start + offsets[call], end: end + offsets[call], outcome, cpuMs: cpu, rssKib: rss, written, call
		}))
	);
}

export function recipes(r: BuildRecord): RecipeRow[] {
	const by = new Map<string, RecipeRow>();
	const row = (recipe: string, call: CallRecord, version = ''): RecipeRow => {
		let x = by.get(recipe);
		if (!x) by.set(recipe, (x = { recipe, version, layer: '', taskMs: 0, cpuMs: 0, ran: 0, restored: 0, compiled: false, tasks: [] }));
		x.layer ||= call.recipe_layers[recipe] ?? '';
		return x;
	};
	for (const t of tasks(r)) {
		const x = row(t.recipe, r.calls[t.call], t.version);
		x.version ||= t.version;
		x.taskMs += t.end - t.start;
		x.cpuMs += t.cpuMs ?? 0;
		x.ran++;
		x.compiled ||= t.task === 'compile';
		x.tasks.push(t);
	}
	for (const c of r.calls) for (const [recipe, count] of Object.entries(c.restored)) row(recipe, c).restored += count;
	return [...by.values()].sort((a, b) => b.taskMs - a.taskMs);
}

/** The recipe's time on the longest chain: neighbouring tasks of one recipe join into one block. */
export function chainBlocks(c: CallRecord, offset = 0): Array<{ recipe: string; tasks: number; start: number; end: number }> {
	const out: Array<{ recipe: string; tasks: number; start: number; end: number }> = [];
	for (const [recipe, , start, end] of c.chain) {
		const last = out.at(-1);
		if (last?.recipe === recipe) {
			last.tasks++;
			last.end = Math.max(last.end, end + offset);
		} else out.push({ recipe, tasks: 1, start: start + offset, end: end + offset });
	}
	return out;
}

/** The share of the build during which the processor was full (95% or more), over the time it was measured. */
export function fullShare(r: BuildRecord): number | null {
	let full = 0;
	let seen = 0;
	for (const c of r.calls) for (const p of c.load?.processor ?? []) if (p !== null) (seen++, p >= 0.95 && full++);
	return seen ? full / seen : null;
}

/** One sentence that says what the time meant. It is worked out here, never written by hand. */
export function timeSay(r: BuildRecord): string {
	const ran = tasks(r);
	if (!ran.length) return 'BitBake found nothing to do. All of the time went on reading recipes and checking the cache.';
	const compiled = ran.some((t) => t.task === 'compile');
	if (!compiled) {
		const first = Math.min(...ran.map((t) => t.start));
		const top = recipes(r)[0];
		return `Nothing was compiled. BitBake took ${dur(first)} to start its first task; ${top.recipe} took most of the rest.`;
	}
	const { offsets } = timeline(r);
	const longest = r.calls
		.map((c, i) => ({ blocks: chainBlocks(c, offsets[i]), i }))
		.sort((a, b) => b.blocks.reduce((s, x) => s + x.end - x.start, 0) - a.blocks.reduce((s, x) => s + x.end - x.start, 0))[0];
	const byRecipe = new Map<string, { time: number; tasks: number }>();
	for (const b of longest.blocks) {
		const x = byRecipe.get(b.recipe) ?? { time: 0, tasks: 0 };
		byRecipe.set(b.recipe, { time: x.time + b.end - b.start, tasks: x.tasks + b.tasks });
	}
	const [name, top] = [...byRecipe].sort((a, b) => b[1].time - a[1].time)[0];
	const finished = new Map<string, number>();
	for (const t of ran) finished.set(t.recipe, Math.max(finished.get(t.recipe) ?? 0, t.end));
	const mine = finished.get(name) ?? 0;
	const next = [...finished].filter(([k, e]) => k !== name && e <= mine).sort((a, b) => b[1] - a[1])[0];
	const full = fullShare(r);
	return [
		`${name} was the longest chain: ${plural(top.tasks, 'task')} one after another, ${dur(top.time)}.`,
		next ? ` The next recipe to finish, ${next[0]}, was ${mine - next[1] < 1000 ? 'under a second' : `only ${dur(mine - next[1])}`} behind it.` : '',
		full === null ? '' : ` The processor was full for ${Math.round(full * 100)}% of the build.`
	].join('');
}

export function cache(r: BuildRecord): { wanted: number; builder: number; bakery: number; missing: number } {
	const s = r.calls.map((c) => c.sstate).filter((x) => x !== null);
	return { wanted: s.reduce((a, x) => a + x.wanted, 0), builder: s.reduce((a, x) => a + x.local, 0), bakery: s.reduce((a, x) => a + x.mirrors, 0), missing: s.reduce((a, x) => a + x.missed, 0) };
}

export interface ImageRecipe {
	recipe: string;
	version: string;
	licence: string;
	sizeKib: number;
	packages: Array<{ name: string; sizeKib: number; neededBy: string[] }>;
}

/** The image by recipe, largest first; what needs a package is read from the dependency edges. */
export function imageByRecipe(r: BuildRecord): { rootfsKib: number | null; recipes: ImageRecipe[]; packages: number } | null {
	const call = r.calls.findLast((c) => c.image);
	const image = call?.image;
	if (!image) return null;
	const needers = new Map<number, string[]>();
	for (const [a, b] of image.needs) needers.set(b, [...(needers.get(b) ?? []), image.packages[a][0]]);
	const by = new Map<string, ImageRecipe>();
	image.packages.forEach(([name, recipe, version, size], i) => {
		const x = by.get(recipe) ?? { recipe, version, licence: image.licences[recipe] ?? '', sizeKib: 0, packages: [] };
		x.sizeKib += size;
		x.packages.push({ name, sizeKib: size, neededBy: needers.get(i) ?? [] });
		by.set(recipe, x);
	});
	const list = [...by.values()].sort((a, b) => b.sizeKib - a.sizeKib);
	for (const x of list) x.packages.sort((a, b) => b.sizeKib - a.sizeKib);
	return { rootfsKib: image.rootfs_kib, recipes: list, packages: image.packages.length };
}

/** What a call said about itself in one line, for lists. */
export const callName = (c: CallRecord) => c.targets[0]?.split(':')[0] ?? c.id;

export const outcomeSentence = (r: BuildRecord): string => {
	const all = recipes(r);
	const compiled = all.filter((x) => x.compiled).length;
	if (r.calls.some((c) => c.outcome === 'failed')) return 'BitBake failed';
	if (!all.length) return 'Nothing to do';
	return compiled ? `${n(compiled)} recipes compiled` : 'Nothing compiled, image repacked';
};

export { pct };

export interface Tile {
	recipe: string;
	sizeKib: number;
	x: number;
	y: number;
	w: number;
	h: number;
}

/** A squarified treemap in a 100 by 100 box: the 40 largest recipes and one tile, "other", for the rest. */
export function treemap(recipes: ImageRecipe[], limit = 40): Tile[] {
	const top = recipes.slice(0, limit);
	const rest = recipes.slice(limit).reduce((s, r) => s + r.sizeKib, 0);
	const items = [...top.map((r) => ({ recipe: r.recipe, sizeKib: r.sizeKib })), ...(rest ? [{ recipe: 'other', sizeKib: rest }] : [])].filter((i) => i.sizeKib > 0);
	const total = items.reduce((s, i) => s + i.sizeKib, 0) || 1;
	const out: Tile[] = [];
	let box = { x: 0, y: 0, w: 100, h: 100 };
	let queue = items.map((i) => ({ ...i, area: (i.sizeKib / total) * 10000 }));
	const worst = (row: typeof queue, side: number) => {
		const sum = row.reduce((s, i) => s + i.area, 0);
		return Math.max(...row.map((i) => Math.max((side * side * i.area) / (sum * sum), (sum * sum) / (side * side * i.area))));
	};
	while (queue.length) {
		const side = Math.min(box.w, box.h);
		let row = [queue[0]];
		let i = 1;
		while (i < queue.length && worst([...row, queue[i]], side) <= worst(row, side)) row.push(queue[i++]);
		queue = queue.slice(row.length);
		const sum = row.reduce((s, r) => s + r.area, 0);
		const thick = sum / side;
		let offset = 0;
		for (const r of row) {
			const length = r.area / thick;
			out.push(box.w >= box.h ? { recipe: r.recipe, sizeKib: r.sizeKib, x: box.x, y: box.y + offset, w: thick, h: length } : { recipe: r.recipe, sizeKib: r.sizeKib, x: box.x + offset, y: box.y, w: length, h: thick });
			offset += length;
		}
		box = box.w >= box.h ? { x: box.x + thick, y: box.y, w: box.w - thick, h: box.h } : { x: box.x, y: box.y + thick, w: box.w, h: box.h - thick };
	}
	return out;
}

/** Layers whose revision differs from the previous build's, and packages added, removed or changed. */
export function changes(now: BuildRecord, before: { layers: Record<string, string> | null; packages: Array<[string, string, string, number]> | null; rootfs_kib: number | null } | null) {
	const layers = now.calls.findLast((c) => c.layers)?.layers ?? {};
	const image = now.calls.findLast((c) => c.image)?.image ?? null;
	const out = { layers: Object.entries(layers).filter(([k, v]) => before?.layers && before.layers[k] !== v).map(([name, rev]) => ({ name, rev, was: before!.layers![name] ?? null })), added: [] as string[], removed: [] as string[], changed: [] as string[], rootfsDelta: null as number | null };
	if (before?.packages && image) {
		const old = new Map(before.packages.map((p) => [p[0], p[2]]));
		const now2 = new Map(image.packages.map((p) => [p[0], p[2]]));
		out.added = [...now2.keys()].filter((k) => !old.has(k));
		out.removed = [...old.keys()].filter((k) => !now2.has(k));
		out.changed = [...now2].filter(([k, v]) => old.has(k) && old.get(k) !== v).map(([k]) => k);
		out.rootfsDelta = image.rootfs_kib !== null && before.rootfs_kib !== null ? image.rootfs_kib - before.rootfs_kib : null;
	}
	return out;
}
