/** One list of tests per step, whichever source names them. */
import { testName } from './words';
import type { StepView } from './types';

export type CellState = 'passed' | 'failed' | 'skipped' | 'running';

export interface TestItem {
	id: string;
	suite: string;
	/** Null when the run printed no test names, only results per file. */
	name: string | null;
	tag: string | null;
	state: CellState;
	ms: number | null;
	t0: number | null;
	message: string | null;
	row: NonNullable<StepView['pytest']>['tests'][number] | null;
}

const cell = (o: string): CellState => (o === 'error' || o === 'failed' ? 'failed' : o === 'xfailed' || o === 'skipped' ? 'skipped' : o === 'running' ? 'running' : 'passed');

export function listTests(step: StepView, now: number): TestItem[] {
	const p = step.pytest;
	if (!p) return [];
	if (p.tests.length) {
		return p.tests.map((t) => ({
			...testName(t.id), id: t.id, state: cell(t.outcome),
			ms: t.outcome === 'running' ? (t.t0 ? now - t.t0 : null) : (t.ms ?? null),
			t0: t.t0, message: t.message, row: t
		}));
	}
	return p.files.flatMap((f) =>
		f.results.map((r, i) => ({ suite: testName(f.file).suite, name: null, tag: null, id: `${f.file} #${i + 1}`, state: cell(r), ms: null, t0: null, message: null, row: null }))
	);
}

export function unnamedFailures(step: StepView): Array<{ id: string; name: string; tag: string | null; suite: string; message: string | null; summary: NonNullable<StepView['pytest']>['unnamed'][number]['summary'] }> {
	return (step.pytest?.unnamed ?? []).map((u) => {
		const t = testName('x::' + u.name.replace(/^[^.[]+\./, ''));
		return { id: u.name, name: t.name, tag: t.tag, suite: t.suite, message: u.message, summary: u.summary };
	});
}

export const count = (list: TestItem[], s: CellState) => list.filter((t) => t.state === s).length;

/** How many tests the step will run: the suite's own number, or the list once the run ended. Never a guess. */
export const totalOf = (step: StepView, list: TestItem[]): number | null => step.pytest?.selected || (step.pytest?.summary ? list.length : null);
