import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { cacheHitRate, isBitbake, parseBitbake, parseCachePush } from './bitbake';
import type { Line } from './console';
import { countOutcomes, isPytest, parsePytest, readNodeId } from './pytest';

const fixture = (name: string) => readFileSync(new URL(`../../../tests/fixtures/${name}`, import.meta.url), 'utf8');

/** Reads a plain `consoleText` fixture into its `sh` steps; enough to feed the BitBake and pytest readers real output. */
function splitLines(text: string): Line[] {
  return text
    .split('\n')
    .filter((l, i, all) => i < all.length - 1 || l)
    .map((raw) => {
      const m = /^\[(\d{4}-\d\d-\d\dT[\d:.]+Z)\] ?/.exec(raw);
      return m ? { t: Date.parse(m.at(1)!), text: raw.slice(m[0].length) } : { t: null, text: raw };
    });
}

function shSteps(text: string): Array<{ command: string; lines: Line[] }> {
  const out: Array<{ command: string; lines: Line[] }> = [];
  let current: (typeof out)[number] | null = null;
  for (const line of splitLines(text)) {
    if (line.text.startsWith('[Pipeline] ')) {
      current = line.text === '[Pipeline] sh' ? { command: '', lines: [] } : null;
      if (current) out.push(current);
    } else if (current) {
      if (!current.command && line.text.startsWith('+ ')) current.command = line.text.slice(2);
      current.lines.push(line);
    }
  }
  return out;
}

describe('bitbake', () => {
  const steps = shSteps(fixture('build-in-progress.txt'));
  const build = steps.find((s) => s.command.endsWith('just build'))!;

  it('recognises a bitbake step by content, not by command', () => {
    expect(isBitbake(build.lines)).toBe(true);
    expect(isBitbake(steps.at(0)!.lines)).toBe(false);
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
    const lines = splitLines(
      'Loading cache...done.\nLoaded 5056 entries from dependency cache.\nParsing recipes...done.',
    );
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
          "NOTE: Tasks Summary: Attempted 20 tasks of which 9 didn't need to be rerun and 1 tasks failed.",
        ].join('\n'),
      ),
    );
    expect(p.errors).toEqual(['ERROR: foo-1.0-r0 do_compile: oops']);
    expect(p.failedTasks).toEqual(['foo:do_compile']);
    expect(p.summary).toEqual({ attempted: 20, notRerun: 9, failed: 1 });
  });

  it('reads the cache push line', () => {
    const push = steps.find((s) => s.command === 'cache-push')!;
    expect(parseCachePush(push.lines)).toEqual({ scanned: 14623, uploaded: 14, present: 14609, failed: 0 });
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
  const step = shSteps(fixture('build-in-progress.txt')).at(-1)!;

  it('is a pytest step, still open, with per-file results', () => {
    expect(isPytest(step.lines)).toBe(true);
    const run = parsePytest(step.lines);
    expect(run.summary).toBeNull();
    expect(run.collected).toBe(44);
    expect(run.deselected).toBe(13);
    expect(run.selected).toBe(31);
    const motion = run.files.find((f) => f.file.endsWith('test_motion.py'))!;
    expect(motion.results).toEqual(['failed']);
    const first = run.files.at(0)!;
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
      'TestSystemBack.test_back_after_a_fault[TST015]',
    ]);
    expect(run.unnamed.at(0)!.message).toBe('AssertionError: App.complete_report read nothing within 180 s');
    expect(run.unnamed.at(0)!.lines.join('\n')).toContain('Error');
  });
});

describe('pytest -v with tee-sys (real pytest output)', () => {
  const run = parsePytest(
    splitLines(
      `============================= test session starts ==============================\n${fixture('pytest-verbose.txt').split('\n').slice(1).join('\n')}`,
    ),
  );

  it('gives each test its outcome and its own output', () => {
    expect(run.verbose).toBe(true);
    expect(run.tests.map((t) => [t.id, t.outcome])).toEqual([
      ['tests/test_a.py::test_ok', 'passed'],
      ['tests/test_a.py::test_bad', 'failed'],
      ['tests/test_a.py::test_skip', 'skipped'],
      ['tests/test_a.py::TestK::test_p[a[1]]', 'passed'],
      ['tests/test_a.py::TestK::test_p[b]', 'passed'],
    ]);
    expect(run.tests.at(0)!.output).toEqual(['hello out']);
    expect(run.tests.at(3)!.output).toEqual(['p a[1]']);
    expect(run.tests.at(2)!.message).toBe('no');
  });

  it('attaches the failure section and short message to the failed test', () => {
    const bad = run.tests.at(1)!;
    expect(bad.message).toBe('assert 1 == 2');
    expect(bad.failure.join('\n')).toContain('assert 1 == 2');
    expect(bad.failure.join('\n')).toContain('Captured stdout call');
    expect(run.summary?.counts).toEqual({ failed: 1, passed: 3, skipped: 1 });
    expect(run.current).toBeNull();
  });

  it('shows the open test while the run is live', () => {
    const live = parsePytest(
      splitLines('= test session starts =\ncollected 2 items\n\nt.py::a PASSED [ 50%]\nt.py::b working on it'),
    );
    expect(live.current).toBe('t.py::b');
    expect(live.tests[1]).toMatchObject({ outcome: 'running', output: ['working on it'] });
  });

  it('reads node ids with bracketed parameters and spaces', () => {
    expect(readNodeId('t.py::case[a b-/c d] PASSED')).toEqual({ id: 't.py::case[a b-/c d]', rest: 'PASSED' });
    expect(readNodeId('t.py::C::m[x[1]] out')).toEqual({ id: 't.py::C::m[x[1]]', rest: 'out' });
    expect(readNodeId('not a test line')).toBeNull();
  });
});

describe('pytest -v as the pipeline now runs it (real runs)', () => {
  it('reads every test of a finished host suite with its result and time', () => {
    const run = parsePytest(splitLines(fixture('host-suite-verbose.txt')));
    expect(run.verbose).toBe(true);
    expect(run.collected).toBe(31);
    expect(run.selected).toBe(31);
    expect(run.tests).toHaveLength(31);
    expect(run.tests.every((t) => t.outcome === 'passed')).toBe(true);
    expect(run.tests.at(0)!.id).toBe(
      'tests/host_suite/test_boot_config.py::TestBootConfig::test_wpa_supplicant_reads_its_conf_from_the_cleaned_copy',
    );
    expect(run.summary?.counts).toEqual({ passed: 31 });
  });

  it('shows the test open on a board and the output it has printed so far', () => {
    const run = parsePytest(splitLines(fixture('board-suite-verbose-live.txt')));
    expect(run.collected).toBe(44);
    expect(run.selected).toBe(31);
    expect(run.current).toBe(
      'tests/target_suite/test_back_on_the_panel.py::TestBackOnThePanel::test_back_after_a_fault[TST001]',
    );
    const open = run.tests.at(0)!;
    expect(open.outcome).toBe('running');
    expect(open.output.length).toBeGreaterThan(10);
    expect(open.output.some((l) => l.includes('Booted from'))).toBe(true);
    expect(run.summary).toBeNull();
  });
});
