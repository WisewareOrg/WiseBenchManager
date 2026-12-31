/** The words the pages use for durations, test ids and steps. Pure, shared by the server (verdicts) and the pages. */

export const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
export const n = (x: number) => x.toLocaleString('en-US');
export const plural = (x: number, w: string) => `${n(x)} ${w}${x === 1 ? '' : 's'}`;
export const pct = (a: number, b: number) => (b ? (a / b) * 100 : 0);
export const short = (c: string | null | undefined) => (c ?? '').slice(0, 7);

/** `38 m 03 s`, `1 h 12 m`, `28 s`; empty when unknown. */
export function dur(ms: number | null | undefined): string {
	if (ms === null || ms === undefined || !Number.isFinite(ms)) return '';
	const s = Math.max(0, Math.round(ms / 1000));
	const h = Math.floor(s / 3600);
	const m = Math.floor((s % 3600) / 60);
	return h ? `${h} h ${m} m` : m ? `${m} m ${String(s % 60).padStart(2, '0')} s` : `${s} s`;
}

export const clock = (t: number) => new Date(t).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });

export function size(b: number | null): string {
	if (b === null) return '';
	return b >= 2 ** 30 ? `${(b / 2 ** 30).toFixed(1)} GiB` : `${(b / 2 ** 20).toFixed(1)} MiB`;
}

const words = (s: string) => cap(s.replace(/^test_/, '').replace(/_/g, ' '));

/** `tests/x/test_a_b.py::TestC::test_d_e[TST001]` becomes suite "A b", name "D e", tag "TST001". */
export function testName(id: string): { suite: string; name: string; tag: string | null } {
	const m = /^(.*?)(?:\[(.*)\])?$/.exec(id)!;
	const parts = m[1].split('::');
	const file = parts[0].split('/').pop()!.replace(/\.py$/, '');
	return { suite: words(file), name: words(parts.at(-1)!), tag: m[2] ?? null };
}

/** A step's command without the tool wrappers and options. `pytest tests/host_suite` is "Host suite". */
export function stepName(command: string): string {
	return command
		.replace(/^mise exec -- (uv run --locked )?/, '')
		.replace(/^pytest (\S+).*/, (_, p: string) => words(p.split('/').pop()!))
		.split(' --')[0];
}

/** `image (raspberrypi3-64)` is "Image". */
export const stageLabel = (name: string) => cap(name.replace(/ \(.*\)$/, ''));

/** Consecutive equal lines become one line with a count; `== ` lines are marked for emphasis, `E ` lines as errors. */
export function collapse(lines: string[]): Array<{ text: string; times: number; kind: 'plain' | 'strong' | 'error' }> {
	const out: Array<{ text: string; times: number; kind: 'plain' | 'strong' | 'error' }> = [];
	for (const l of lines) {
		const last = out.at(-1);
		if (last?.text === l) last.times++;
		else out.push({ text: l, times: 1, kind: l.startsWith('== ') ? 'strong' : /^E {2,}/.test(l) ? 'error' : 'plain' });
	}
	return out;
}
