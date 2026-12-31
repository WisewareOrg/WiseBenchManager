import { describe, expect, it } from 'vitest';
import { cacheHitRate, isBitbake, parseBitbake, parseCachePush } from './bitbake';

const at = (...texts: string[]) => texts.map((text, i) => ({ t: i * 10, text }));
const kas = (level: string, text: string) => `2026-01-02 03:04:05 - ${level}     - ${text}`;

describe('cache hit rate', () => {
  it('is unknown without a summary or without any wanted object', () => {
    expect(cacheHitRate(null)).toBeNull();
    expect(
      cacheHitRate({ wanted: 0, local: 0, mirrors: 0, missed: 0, current: 0, matchPct: 0, completePct: 0 }),
    ).toBeNull();
  });

  it('counts local and mirror hits against the wanted', () => {
    const rate = cacheHitRate({ wanted: 10, local: 5, mirrors: 3, missed: 2, current: 0, matchPct: 0, completePct: 0 });

    expect(rate).toBe(0.8);
  });
});

describe('recognising and reading a cache push report', () => {
  it('finds the report in any line', () => {
    const lines = at('x', 'sstate push to bakery: scanned 10; uploaded 4 (1.0 MiB); already present 5; failed 1');

    expect(parseCachePush(lines)).toEqual({ scanned: 10, uploaded: 4, present: 5, failed: 1 });
  });

  it('is null when no line reports one', () => {
    expect(parseCachePush(at('x'))).toBeNull();
  });

  it('is read into the progress of a step that carries the report', () => {
    const p = parseBitbake(at('sstate push to b: scanned 1; uploaded 1 (1 B); already present 0; failed 0'));

    expect(p.cachePush).toEqual({ scanned: 1, uploaded: 1, present: 0, failed: 0 });
  });
});

describe('isBitbake', () => {
  it.each([
    'Sstate summary: Wanted 1',
    'NOTE: Running task 1 of 2',
    'NOTE: Running noexec task 1 of 2',
    'BB_VERSION  = "2"',
  ])('is true for %s', (text) => {
    expect(isBitbake(at(text))).toBe(true);
  });
});

describe('phases', () => {
  it('moves from starting through parsing to initialising as the log reports each done', () => {
    const phase = (...t: string[]) => parseBitbake(at(...t)).phase;

    expect(phase('anything')).toBe('starting');
    expect(phase('Parsing recipes...done.')).toBe('starting');
    expect(phase('Loading cache...done.')).toBe('parsing recipes');
    expect(phase('Loading cache...done.', 'Parsing recipes...done.')).toBe('initialising tasks');
  });

  it('counts noexec and normal tasks as running tasks and setscene ones as setscene', () => {
    expect(parseBitbake(at('NOTE: Running noexec task 3 of 4')).tasks).toEqual({ done: 3, total: 4 });
    expect(parseBitbake(at('NOTE: Running setscene task 1 of 9'))).toMatchObject({
      setscene: { done: 1, total: 9 },
      phase: 'setscene',
    });
  });
});

describe('tasks', () => {
  it('lists a started task under its recipe and drops it when it ends any way', () => {
    const running = (outcome: string) =>
      parseBitbake(
        at(
          'NOTE: recipe busybox-1.36.1-r0: task do_compile: Started',
          `NOTE: recipe busybox-1.36.1-r0: task do_compile: ${outcome}`,
        ),
      ).running;

    expect(parseBitbake(at('NOTE: recipe busybox-1.36.1-r0: task do_compile: Started')).running).toEqual([
      { recipe: 'busybox', task: 'do_compile', since: 0 },
    ]);
    expect(running('Succeeded')).toEqual([]);
    expect(running('Skipped')).toEqual([]);
  });

  it('keeps a recipe name that has no version and revision whole', () => {
    expect(parseBitbake(at('NOTE: recipe base: task do_x: Started')).running.at(0)?.recipe).toBe('base');
  });

  it('records a failed task under its recipe', () => {
    const p = parseBitbake(at('NOTE: recipe busybox-1.36.1-r0: task do_compile: Failed'));

    expect(p.failedTasks).toEqual(['busybox:do_compile']);
  });

  it('reads the task summary with and without failures', () => {
    const summary = (tail: string) =>
      parseBitbake(at(`NOTE: Tasks Summary: Attempted 10 tasks of which 2 didn't need to be rerun and ${tail}`));

    expect(summary('all succeeded').summary).toEqual({ attempted: 10, notRerun: 2, failed: 0 });
    expect(summary('1 task failed').summary).toEqual({ attempted: 10, notRerun: 2, failed: 1 });
    expect(summary('1 task failed').phase).toBe('finished');
  });
});

describe('warnings and errors', () => {
  it('counts each distinct one once, by its text or by the level kas gave it', () => {
    const p = parseBitbake(
      at(
        'WARNING: w1',
        kas('WARNING', 'WARNING: w1'),
        kas('WARNING', 'w2'),
        'ERROR: e1',
        kas('ERROR', 'e2'),
        kas('CRITICAL', 'e3'),
        kas('INFO', 'fine'),
        'fine',
      ),
    );

    expect([p.warningCount, p.errorCount]).toEqual([2, 3]);
    expect(p.warnings).toEqual(['WARNING: w1', 'w2']);
    expect(p.errors).toEqual(['ERROR: e1', 'e2', 'e3']);
  });

  it('counts a warning and an error of the same text apart', () => {
    const p = parseBitbake(at(kas('WARNING', 'same'), kas('ERROR', 'same')));

    expect([p.warningCount, p.errorCount]).toEqual([1, 1]);
  });

  it('counts every one but keeps the first forty', () => {
    const p = parseBitbake(at(...Array.from({ length: 45 }, (_, i) => `WARNING: w${String(i)}`)));

    expect(p.warningCount).toBe(45);
    expect(p.warnings).toHaveLength(40);
  });
});

describe('setup', () => {
  it('reads the machine', () => {
    expect(parseBitbake(at('MACHINE      = "qemux86-64"')).machine).toBe('qemux86-64');
  });
});
