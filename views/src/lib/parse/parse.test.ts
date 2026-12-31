import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { cacheHitRate, isBitbake, parseBitbake } from './bitbake';
import { segment, splitLines } from './console';
import { countOutcomes, isPytest, parsePytest, readNodeId } from './pytest';

const fixture = (name: string) => readFileSync(new URL(`../../../tests/fixtures/${name}`, import.meta.url), 'utf8');

describe('console segmentation (real build in progress)', () => {
	const log = segment(fixture('build-in-progress.txt'));

	it('finds both stages, their agents and the steps in each', () => {
		expect(log.stages.map((s) => s.name)).toEqual(['image', 'board']);
		expect(log.stages.map((s) => s.agent)).toEqual(['build-agent', 'board-agent']);
		const image = log.stages[0].steps.filter((s) => s.tool === 'sh').map((s) => s.command);
		expect(image[1]).toBe('mise exec -- uv run --locked just build');
		expect(log.stages[0].steps.map((s) => s.tool)).toContain('archiveArtifacts');
	});

	it('labels a shell step by the command that does the work, not the substitutions before it', () => {
		const step = log.stages[1].steps.filter((s) => s.tool === 'sh').at(-1)!;
		expect(step.command).toContain('pytest tests/target_suite');
		expect(step.command).not.toContain('rev-parse');
	});

	it('reads the commit and verdict', () => {
		expect(log.commit).toBe('b94ca0cfb1e1b252720e5fa2182cceb9950bf34b');
		expect(log.commitMessage).toBe("ci: keep the pipeline's outputs out of the source tree");
		expect(log.verdict).toBeNull();
	});

	it('strips Jenkins timestamps and keeps them as numbers', () => {
		const [line] = splitLines('[2026-12-31T09:22:55.061Z] Timeout set\nplain');
		expect(line).toEqual({ t: Date.parse('2026-12-31T09:22:55.061Z'), text: 'Timeout set' });
		expect(splitLines('[2026-12-31T09:22:55.061Z] x\nplain')[1].t).toBeNull();
	});
});

describe('bitbake', () => {
	const image = segment(fixture('build-in-progress.txt')).stages[0];
	const build = image.steps.find((s) => s.command.endsWith('just build'))!;

	it('recognises a bitbake step by content, not by command', () => {
		expect(isBitbake(build.lines)).toBe(true);
		expect(isBitbake(image.steps[0].lines)).toBe(false);
	});

	it('reads a finished kas-wrapped build', () => {
		const p = parseBitbake(build.lines);
		expect(p.machine).toBe('raspberrypi0-wifi');
		expect(p.sstate).toMatchObject({ wanted: 637, local: 629, missed: 8, current: 1871, matchPct: 98 });
		expect(cacheHitRate(p.sstate)).toBeCloseTo(629 / 637);
		expect(p.tasks).toEqual({ done: 5469, total: 5469 });
		expect(p.summary).toEqual({ attempted: 5469, notRerun: 5459, failed: 0 });
		expect(p.running).toEqual([]);
		expect(p.phase).toBe('finished');
		expect(p.parse).toEqual({ files: 3075, cached: 3023, parsed: 52 });
	});

	it('counts distinct warnings once even when kas and bitbake both print them', () => {
		const p = parseBitbake(build.lines);
		expect(p.warnings.some((w) => w.startsWith('WARNING: Host distribution'))).toBe(true);
		expect(p.errorCount).toBe(0);
	});

	it('reads a live setscene phase with tasks still running', () => {
		const p = parseBitbake(splitLines(fixture('bitbake-setscene.txt')));
		expect(p.sstate).toMatchObject({ wanted: 2508, local: 2415, missed: 93, matchPct: 96 });
		expect(p.setscene).toEqual({ done: 21, total: 2508 });
		expect(p.phase).toBe('setscene');
		expect(p.running.length).toBeGreaterThan(0);
		expect(p.running.map((r) => r.recipe)).toContain('rpi-config');
		expect(p.running.every((r) => r.since !== null)).toBe(true);
	});

	it('reports phases before any task runs', () => {
		const lines = splitLines('Loading cache...done.\nLoaded 5056 entries from dependency cache.\nParsing recipes...done.');
		expect(parseBitbake(lines).phase).toBe('initialising tasks');
		expect(parseBitbake(lines.slice(0, 1)).phase).toBe('parsing recipes');
		expect(parseBitbake([]).phase).toBe('starting');
	});

	it('picks up errors and failed tasks', () => {
		const p = parseBitbake(
			splitLines(
				[
					'NOTE: Running task 10 of 20 (/x/foo_1.0.bb:do_compile)',
					'NOTE: recipe foo-1.0-r0: task do_compile: Started',
					'ERROR: foo-1.0-r0 do_compile: oops',
					'NOTE: recipe foo-1.0-r0: task do_compile: Failed',
					"NOTE: Tasks Summary: Attempted 20 tasks of which 9 didn't need to be rerun and 1 tasks failed."
				].join('\n')
			)
		);
		expect(p.errors).toEqual(['ERROR: foo-1.0-r0 do_compile: oops']);
		expect(p.failedTasks).toEqual(['foo:do_compile']);
		expect(p.summary).toEqual({ attempted: 20, notRerun: 9, failed: 1 });
	});

	it('reads the cache push line', () => {
		const push = build.lines.length ? image.steps.find((s) => s.command === 'cache-push')! : null;
		expect(parseBitbake(push!.lines).cachePush).toEqual({ scanned: 14623, uploaded: 14, present: 14609, failed: 0 });
	});
});

describe('pytest dots output (real host suite, failed)', () => {
	const run = parsePytest(splitLines(fixture('host-suite-failed.txt')));

	it('reads the totals and the failures with their messages', () => {
		expect(run.collected).toBe(31);
		expect(run.summary?.counts).toMatchObject({ failed: 3, passed: 28 });
		expect(run.summary?.duration).toBe('271.53s');
		expect(run.verbose).toBe(false);
		expect(countOutcomes(run).passed).toBe(28);
		expect(countOutcomes(run).failed).toBe(3);
		expect(run.files.length).toBeGreaterThan(5);
	});
});

describe('pytest in progress (real board suite, dots)', () => {
	const board = segment(fixture('build-in-progress.txt')).stages[1];
	const step = board.steps.filter((s) => s.tool === 'sh').at(-1)!;

	it('is a pytest step, still open, with per-file results', () => {
		expect(isPytest(step.lines)).toBe(true);
		const run = parsePytest(step.lines);
		expect(run.summary).toBeNull();
		expect(run.collected).toBe(44);
		expect(run.deselected).toBe(13);
		expect(run.selected).toBe(31);
		const motion = run.files.find((f) => f.file.endsWith('test_motion.py'))!;
		expect(motion.results).toEqual(['failed']);
		const first = run.files[0];
		expect(first.results).toHaveLength(14);
		expect(first.results.filter((r) => r === 'skipped')).toHaveLength(2);
	});
});

describe('pytest dots output, finished with a narrow banner (real board suite)', () => {
	const run = parsePytest(splitLines(`= test session starts =\n${fixture('board-suite-finished.txt')}`));

	it('reads the banner that has a single = on each side', () => {
		expect(run.summary?.counts).toMatchObject({ failed: 3, passed: 24, skipped: 4, deselected: 13 });
		expect(run.summary?.duration).toBe('2135.75s');
	});

	it('does not read the warnings summary as part of a failure', () => {
		const text = run.tests.flatMap((t) => t.failure).join('\n');
		expect(text).not.toContain('PytestWarning');
		expect(countOutcomes(run)).toMatchObject({ passed: 24, failed: 3, skipped: 4 });
	});

	it('keeps each failure section with its message although no test names were printed', () => {
		expect(run.unnamed.map((f) => f.name)).toEqual([
			'TestMotion.test_motion_stutter[cards4-live]',
			'TestStartLogsDeletedInOrder.test_start_marker_deleted_no_sooner_than_older_logs[TST037]',
			'TestSystemBack.test_back_after_a_fault[TST015]'
		]);
		expect(run.unnamed[0].message).toBe('AssertionError: App.complete_report read nothing within 180 s');
		expect(run.unnamed[0].lines.join('\n')).toContain('Error');
	});
});

describe('pytest -v with tee-sys (real pytest output)', () => {
	const run = parsePytest(splitLines(`============================= test session starts ==============================\n${fixture('pytest-verbose.txt').split('\n').slice(1).join('\n')}`));

	it('gives each test its outcome and its own output', () => {
		expect(run.verbose).toBe(true);
		expect(run.tests.map((t) => [t.id, t.outcome])).toEqual([
			['tests/test_a.py::test_ok', 'passed'],
			['tests/test_a.py::test_bad', 'failed'],
			['tests/test_a.py::test_skip', 'skipped'],
			['tests/test_a.py::TestK::test_p[a[1]]', 'passed'],
			['tests/test_a.py::TestK::test_p[b]', 'passed']
		]);
		expect(run.tests[0].output).toEqual(['hello out']);
		expect(run.tests[3].output).toEqual(['p a[1]']);
		expect(run.tests[2].message).toBe('no');
	});

	it('attaches the failure section and short message to the failed test', () => {
		const bad = run.tests[1];
		expect(bad.message).toBe('assert 1 == 2');
		expect(bad.failure.join('\n')).toContain('assert 1 == 2');
		expect(bad.failure.join('\n')).toContain('Captured stdout call');
		expect(run.summary?.counts).toEqual({ failed: 1, passed: 3, skipped: 1 });
		expect(run.current).toBeNull();
	});

	it('shows the open test while the run is live', () => {
		const live = parsePytest(splitLines('= test session starts =\ncollected 2 items\n\nt.py::a PASSED [ 50%]\nt.py::b working on it'));
		expect(live.current).toBe('t.py::b');
		expect(live.tests[1]).toMatchObject({ outcome: 'running', output: ['working on it'] });
	});

	it('reads node ids with bracketed parameters and spaces', () => {
		expect(readNodeId('t.py::case[a b-/c d] PASSED')).toEqual({ id: 't.py::case[a b-/c d]', rest: 'PASSED' });
		expect(readNodeId('t.py::C::m[x[1]] out')).toEqual({ id: 't.py::C::m[x[1]]', rest: 'out' });
		expect(readNodeId('not a test line')).toBeNull();
	});
});
