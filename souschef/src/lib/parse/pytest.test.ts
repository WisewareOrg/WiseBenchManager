import { describe, expect, it } from 'vitest';
import { countOutcomes, isPytest, parsePytest, readNodeId, summariseFailure } from './pytest';

const session = (...texts: string[]) => [
  { t: null, text: '= test session starts =' },
  ...texts.map((text, i) => ({ t: i * 1000 as number | null, text })),
];
const parse = (...texts: string[]) => parsePytest(session(...texts));

describe('readNodeId', () => {
  it('reads an id and what follows it', () => {
    expect(readNodeId('tests/a.py::test_b PASSED')).toEqual({ id: 'tests/a.py::test_b', rest: 'PASSED' });
  });

  it('keeps a bracketed parameter whole, nested brackets included', () => {
    expect(readNodeId('a.py::t[x[1]] FAILED')).toEqual({ id: 'a.py::t[x[1]]', rest: 'FAILED' });
  });

  it('is not an id when the bracket never closes or the line names no test', () => {
    expect(readNodeId('a.py::t[x[1]')).toBeNull();
    expect(readNodeId('collected 3 items')).toBeNull();
  });
});

describe('isPytest', () => {
  it('is true once the session banner has been printed', () => {
    expect(isPytest(session())).toBe(true);
    expect(isPytest([{ t: null, text: 'make all' }])).toBe(false);
  });
});

describe('what the session collected', () => {
  it('counts the selected tests as collected minus deselected', () => {
    const run = parse('collected 5 items / 2 deselected');

    expect([run.collected, run.deselected, run.selected]).toEqual([5, 2, 3]);
  });

  it('takes the number the session reports as selected', () => {
    const run = parse('collecting ... collected 5 items / 2 deselected / 3 selected');

    expect([run.collected, run.deselected, run.selected]).toEqual([5, 2, 3]);
  });

  it('selects everything when nothing is deselected', () => {
    const run = parse('collected 1 item');

    expect([run.collected, run.deselected, run.selected]).toEqual([1, 0, 1]);
  });
});

describe('verbose results', () => {
  it('closes a test on its own line, with the reason of a skip', () => {
    const run = parse('a.py::t1 PASSED', 'a.py::t2 SKIPPED (no board)');

    expect(run.verbose).toBe(true);
    expect(run.tests.map((t) => [t.outcome, t.message])).toEqual([
      ['passed', null],
      ['skipped', 'no board'],
    ]);
  });

  it('closes a test on a later line and keeps what it printed between', () => {
    const run = parse('a.py::t1 starting', 'noise', 'PASSED [ 50%]');

    expect(run.tests.map((t) => [t.outcome, t.output, t.ms])).toEqual([['passed', ['starting', 'noise'], 2000]]);
    expect(run.current).toBeNull();
  });

  it('closes a test whose successor starts before any result as an error', () => {
    const run = parse('a.py::t1', 'a.py::t2');

    expect(run.tests.map((t) => [t.outcome, t.message])).toEqual([
      ['error', 'no result reported'],
      ['running', null],
    ]);
    expect(run.current).toBe('a.py::t2');
  });

  it('gives a time of none to a test without timestamps', () => {
    const run = parsePytest([
      { t: null, text: 'test session starts' },
      { t: null, text: 'a.py::t1 PASSED' },
    ]);

    expect(run.tests.map((t) => t.ms)).toEqual([null]);
  });
});

describe('default reporter', () => {
  it('reads a line of dots per file and ignores any other line', () => {
    const run = parse('a.py .Fs', 'something else');

    expect(run.verbose).toBe(false);
    expect(run.files).toEqual([{ file: 'a.py', results: ['passed', 'failed', 'skipped'] }]);
  });
});

describe('the final banner and sections', () => {
  it('reads the counts and the duration of the final banner', () => {
    const run = parse('=== 1 failed, 2 passed in 3.50s ===');

    expect(run.summary).toEqual({
      counts: { failed: 1, passed: 2 },
      duration: '3.50s',
      text: '1 failed, 2 passed in 3.50s',
    });
  });

  it('reads a run that collected nothing', () => {
    const run = parse('=== no tests ran in 0.01s ===');

    expect(run.summary).toMatchObject({ counts: {}, duration: '0.01s' });
  });

  it('keeps no summary for a banner that is neither a section nor the end', () => {
    const run = parse('=== some other banner ===');

    expect(run.summary).toBeNull();
  });

  it('reads no test from the warnings summary', () => {
    const run = parse('=== warnings summary ===', 'a.py::t PASSED');

    expect(run.tests).toEqual([]);
  });

  it('gives the failure section to its test with the short message', () => {
    const run = parse(
      'a.py::t1 FAILED',
      '=== FAILURES ===',
      '___ t1 ___',
      '    """Checks it."""',
      '>   assert 1 == 2',
      'E   assert 1 == 2',
      '=== short test summary info ===',
      'FAILED a.py::t1 - assert 1 == 2',
      'FAILED a.py::t9',
    );

    expect(run.tests[0]).toMatchObject({
      message: 'assert 1 == 2',
      failure: ['    """Checks it."""', '>   assert 1 == 2', 'E   assert 1 == 2'],
      summary: { doc: 'Checks it.', call: 'assert 1 == 2' },
    });
  });

  it('matches a parametrised test to its failure section by name', () => {
    const run = parse('a.py::TestX::t1[p] FAILED', '=== FAILURES ===', '___ TestX.t1[p] ___', 'E   boom');

    expect(run.tests[0]?.failure).toEqual(['E   boom']);
    expect(run.unnamed).toEqual([]);
  });

  it('keeps a failure no test claims, with the message from the short summary', () => {
    const run = parse(
      '=== ERRORS ===',
      'stray line before any heading',
      '___ ERROR at setup of mod.t1 ___',
      'E   fixture missing',
      '=== short test summary info ===',
      'ERROR a.py::mod.t1 - fixture missing',
    );

    expect(run.unnamed).toEqual([
      expect.objectContaining({ name: 'ERROR at setup of mod.t1', lines: ['E   fixture missing'] }),
    ]);
  });

  it('gives an unclaimed failure the message of the short summary line that ends in its name', () => {
    const run = parse(
      '=== FAILURES ===',
      '___ t1 ___',
      'E   boom',
      '=== short test summary info ===',
      'FAILED x.py::t1 - boom',
    );

    expect(run.unnamed.map((u) => [u.name, u.message])).toEqual([['t1', 'boom']]);
  });

  it('stops keeping the lines of one failure after the cap', () => {
    const run = parse('=== FAILURES ===', '___ t1 ___', ...Array.from({ length: 250 }, (_, i) => `line ${String(i)}`));

    expect(run.unnamed[0]?.lines).toHaveLength(200);
  });
});

describe('countOutcomes', () => {
  it('counts named tests and dots together', () => {
    const run = parse('a.py::t1 PASSED', 'a.py::t2 FAILED');
    run.files.push({ file: 'b.py', results: ['passed', 'xfailed'] });

    expect(countOutcomes(run)).toEqual({
      passed: 2,
      failed: 1,
      skipped: 0,
      error: 0,
      xfailed: 1,
      xpassed: 0,
      running: 0,
    });
  });
});

describe('summariseFailure', () => {
  it('reads the docstring, the marked call and the place in the test file', () => {
    const summary = summariseFailure([
      '    """Boots."""',
      '>   assert up()',
      'E   assert False',
      'tests/test_a.py:12: AssertionError',
    ]);

    expect(summary).toEqual({ doc: 'Boots.', call: 'assert up()', at: 'tests/test_a.py:12', lines: 4 });
  });

  it('reads a docstring that is not closed on its line', () => {
    expect(summariseFailure(['    """Boots and goes on']).doc).toBe('Boots and goes on');
  });

  it('falls back to the last place named when none is in the tests folder', () => {
    const summary = summariseFailure(['>   x()', 'lib/util.py:5: ValueError', 'lib/other.py:9: KeyError']);

    expect(summary.at).toBe('lib/other.py:9');
  });

  it('says nothing it did not find', () => {
    expect(summariseFailure(['E   boom'])).toEqual({ doc: null, call: null, at: null, lines: 1 });
  });
});

describe('the final banner without a duration', () => {
  it('reads a banner that names no duration', () => {
    expect(parse('=== no tests ran ===').summary).toMatchObject({ counts: {}, duration: '' });
  });

});
