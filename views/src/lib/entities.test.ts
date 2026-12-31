import { describe, expect, it } from 'vitest';
import { applyJunit, type JunitReport } from './analyse';
import { derive } from './entities';
import { parsePytest } from './parse/pytest';
import type { BuildView, StageView, StepView } from './types';

const step = (over: Partial<StepView>): StepView => ({
	id: 1, tool: 'sh', command: 'x', kind: 'other', lineCount: 1, startedAt: 1000, endedAt: 2000, lastAt: 2000, state: 'passed', bitbake: null, pytest: null, tail: [], cachePush: null, ...over
});
const stage = (over: Partial<StageView>): StageView => ({
	id: 1, name: 'image (a)', lane: 'a', agent: 'builder', state: 'passed', startedAt: 0, firstStepAt: 1000, waitedMs: 0, endedAt: 9000, durationMs: 9000, steps: [], ...over
});
const view = (stages: StageView[]): BuildView => ({
	job: 'j', number: 1, state: 'failed', startedAt: 0, durationMs: 1, estimatedMs: null, cause: null, params: {}, commit: 'abc', commitMessage: 'm', lanes: [], stages, artifacts: [], junit: null, warnings: 0, errors: 0, failureLines: []
});

describe('builds and test runs from a Jenkins run', () => {
	it('keeps a build passed when only its host tests failed, and gives the board stage that never started no row', () => {
		const run = parsePytest([{ t: 1, text: '= test session starts =' }, { t: 1, text: 'collected 1 items' }, { t: 1, text: 't.py::a FAILED [100%]' }, { t: 2, text: '= 1 failed in 1s =' }]);
		const bake = step({ id: 2, kind: 'bitbake', command: 'just build', bitbake: { phase: 'finished', summary: { attempted: 2, notRerun: 1, failed: 0 } } as never });
		const tests = step({ id: 3, kind: 'pytest', command: 'mise exec -- uv run --locked pytest tests/host_suite -v', state: 'failed', pytest: run });
		const d = derive(view([stage({ steps: [bake, tests] }), stage({ id: 9, name: 'board (a)', agent: null, state: 'notreached' })]), () => false);
		expect(d.builds.map((b) => [b.board, b.state])).toEqual([['a', 'passed']]);
		expect(d.tests.map((t) => [t.suite, t.dir, t.state])).toEqual([['host', 'host_suite', 'failed']]);
		expect(d.tests[0].build).toBe('j#1:a');
	});

	it('makes a board stage that stopped before pytest a failed test run, and a stage that stopped before BitBake a failed build', () => {
		const d = derive(
			view([
				stage({ id: 1, state: 'failed', steps: [step({ id: 5, command: 'checkout', state: 'failed' })] }),
				stage({ id: 2, name: 'board (a)', agent: 'bench', state: 'failed', steps: [step({ id: 6, tool: 'unstash', command: 'unstash', state: 'failed' })] })
			]),
			(agent) => agent === 'bench'
		);
		expect(d.builds[0]).toMatchObject({ state: 'failed', stoppedAt: 'Stopped at checkout' });
		expect(d.tests[0]).toMatchObject({ suite: 'board', state: 'failed', stoppedAt: 'Stopped at unstash', stepId: null });
	});

	it('numbers a suite that runs twice in one run', () => {
		const t = (id: number) => step({ id, kind: 'pytest', command: 'pytest tests/target_suite -v', pytest: parsePytest([{ t: 1, text: '= test session starts =' }, { t: 1, text: '= 1 passed in 1s =' }]) });
		const d = derive(view([stage({ agent: 'bench', steps: [t(1), t(2)] })]), () => true);
		expect(d.tests.map((x) => x.dir)).toEqual(['target_suite', 'target_suite~2']);
	});
});

describe('a suite that printed no test names', () => {
	it('gets its tests, results and times from the test report', () => {
		const p = parsePytest([{ t: 1, text: '= test session starts =' }, { t: 1, text: 'collected 2 items' }, { t: 1, text: 'tests/host_suite/test_a.py .F  [100%]' }, { t: 2, text: '= 1 failed, 1 passed in 3s =' }]);
		const report: JunitReport = {
			suites: [{ cases: [
				{ className: 'tests.host_suite.test_a.TestA', name: 'test_ok', status: 'PASSED', duration: 1.5, errorDetails: null, errorStackTrace: null, stdout: null, stderr: null },
				{ className: 'tests.host_suite.test_a.TestA', name: 'test_bad[x]', status: 'FAILED', duration: 0.2, errorDetails: 'AssertionError: no\nmore', errorStackTrace: null, stdout: null, stderr: null }
			] }]
		};
		const mapped = applyJunit(step({ kind: 'pytest', pytest: p }), report).pytest!;
		expect(mapped.tests.map((t) => [t.id, t.outcome, t.ms])).toEqual([
			['tests/host_suite/test_a.py::TestA::test_ok', 'passed', 1500],
			['tests/host_suite/test_a.py::TestA::test_bad[x]', 'failed', 200]
		]);
		expect(mapped.tests[1].message).toBe('AssertionError: no');
		expect(mapped.files).toEqual([]);
	});
});

describe('a finished suite takes its list from the test report', () => {
	it('restores a test the console lost, keeps the output of those it saw, and puts the lost one first', () => {
		const p = parsePytest([
			{ t: 1, text: '= test session starts =' }, { t: 1, text: 'collected 2 items' },
			{ t: 1, text: 'tests/s/test_a.py::TestA::test_two PASSED [ 100%]' }, { t: 2, text: '= 2 passed in 1s =' }
		]);
		p.tests[0].output = ['printed'];
		const report: JunitReport = { suites: [{ cases: ['test_one', 'test_two'].map((name) => ({ className: 'tests.s.test_a.TestA', name, status: 'PASSED', duration: 1, errorDetails: null, errorStackTrace: null, stdout: null, stderr: null })) }] };
		const mapped = applyJunit(step({ kind: 'pytest', pytest: p }), report).pytest!;
		expect(mapped.tests.map((t) => t.id.split('::').at(-1))).toEqual(['test_one', 'test_two']);
		expect(mapped.tests[1].output).toEqual(['printed']);
		expect(mapped.summary?.counts).toEqual({ passed: 2 });
	});
});
