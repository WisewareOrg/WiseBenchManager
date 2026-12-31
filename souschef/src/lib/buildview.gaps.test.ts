import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import {
  cache,
  changes,
  chainBlocks,
  compiledCount,
  fullShare,
  imageByRecipe,
  outcomeSentence,
  recipes,
  tasks,
  timeSay,
  timeline,
  treemap,
  type ImageRecipe,
} from './buildview';
import type { BuildRecord, CallRecord } from './records';

const fixture = JSON.parse(
  readFileSync(new URL('../../tests/fixtures/build-record.json', import.meta.url), 'utf8'),
) as BuildRecord;
const call = (over: Partial<CallRecord> = {}): CallRecord => ({
  ...fixture.calls.at(0)!,
  started_ms: 0,
  duration_ms: 1000,
  tasks: [],
  restored: {},
  chain: [],
  load: null,
  image: null,
  layers: null,
  sstate: null,
  outcome: 'succeeded',
  ...over,
});
const recordOf = (...calls: CallRecord[]): BuildRecord => ({ ...fixture, calls });
type Task = CallRecord['tasks'][number];
const task = (recipe: string, name: string, start: number, end: number, cpu: number | null = 1): Task => [
  recipe,
  '1',
  name,
  start,
  end,
  0,
  cpu,
  1,
  0,
];

describe('the axis of a build', () => {
  it('is empty for a record with no call', () => {
    expect(timeline(recordOf())).toEqual({ origin: 0, length: 0, offsets: [] });
  });

  it('puts a call that gives no start at the origin, and places calls by the gaps between them', () => {
    const t = timeline(
      recordOf(call({ started_ms: 1000, duration_ms: 500 }), call({ started_ms: null, duration_ms: 200 })),
    );

    expect(t).toEqual({ origin: 1000, length: 500, offsets: [0, -1000] });
  });

  it('places each task of a later call after the earlier calls', () => {
    const placed = tasks(
      recordOf(call({ started_ms: 0 }), call({ started_ms: 5000, tasks: [task('a', 'fetch', 10, 20)] })),
    );

    expect(placed.map((t) => [t.start, t.end, t.call])).toEqual([[5010, 5020, 1]]);
  });
});

describe('the recipes of a build', () => {
  it('adds up time and processor time, counting a task that reported no processor time as none', () => {
    const r = recordOf(call({ tasks: [task('a', 'compile', 0, 100, 5), task('a', 'package', 100, 150, null)] }));

    expect(recipes(r)).toMatchObject([{ recipe: 'a', taskMs: 150, cpuMs: 5, ran: 2, compiled: true }]);
  });

  it('lists a recipe that was only restored, with no version and no time, after those that ran longer', () => {
    const r = recordOf(call({ tasks: [task('a', 'fetch', 0, 100)], restored: { b: 3 } }));

    expect(recipes(r).map((x) => [x.recipe, x.taskMs, x.restored, x.compiled])).toEqual([
      ['a', 100, 0, false],
      ['b', 0, 3, false],
    ]);
  });

  it('counts the recipes that compiled', () => {
    const r = recordOf(
      call({ tasks: [task('a', 'compile', 0, 1), task('b', 'fetch', 0, 1), task('c', 'compile', 0, 1)] }),
    );

    expect(compiledCount(r)).toBe(2);
  });
});

describe('the longest chain', () => {
  it('joins neighbouring tasks of one recipe, from an offset, and keeps the latest end', () => {
    const c = call({
      chain: [
        ['a', 'fetch', 0, 10],
        ['a', 'compile', 10, 5],
        ['b', 'compile', 20, 30],
      ],
    });

    expect(chainBlocks(c)).toEqual([
      { recipe: 'a', tasks: 2, start: 0, end: 10 },
      { recipe: 'b', tasks: 1, start: 20, end: 30 },
    ]);
    expect(chainBlocks(c, 100).at(1)).toEqual({ recipe: 'b', tasks: 1, start: 120, end: 130 });
  });
});

describe('how full the processor was', () => {
  it('is the share of measured moments at 95% or more, and unknown when none was measured', () => {
    const load = (processor: Array<number | null>) => call({ load: { bucket_s: 5, tasks: [], processor } });

    expect(fullShare(recordOf(load([1, 0.5, null, 0.95])))).toBeCloseTo(2 / 3);
    expect(fullShare(recordOf(load([null])))).toBeNull();
    expect(fullShare(recordOf(call()))).toBeNull();
  });
});

describe('what the time meant', () => {
  const chain = (c: Partial<CallRecord>) => call({ duration_ms: 100_000, ...c });

  it('says BitBake found nothing to do when no task ran', () => {
    expect(timeSay(recordOf(call()))).toBe(
      'BitBake found nothing to do. All of the time went on reading recipes and checking the cache.',
    );
  });

  it('says nothing was compiled, with how long the first task took to start and who took most of the rest', () => {
    const r = recordOf(call({ tasks: [task('a', 'fetch', 4000, 9000), task('b', 'package', 5000, 6000)] }));

    expect(timeSay(r)).toBe('Nothing was compiled. BitBake took 4 s to start its first task; a took most of the rest.');
  });

  it('names the longest chain, the recipe that finished just before it and how close it came, and the processor', () => {
    const r = recordOf(
      chain({
        tasks: [
          task('kernel', 'compile', 0, 60_000),
          task('glibc', 'compile', 0, 59_500),
          task('late', 'fetch', 0, 70_000),
        ],
        chain: [['kernel', 'compile', 0, 60_000]],
        load: { bucket_s: 5, tasks: [], processor: [1, 1, 0.5, 0.5] },
      }),
    );

    expect(timeSay(r)).toBe(
      'kernel was the longest chain: 1 task one after another, 1 m 00 s. ' +
        'The next recipe to finish, glibc, was under a second behind it. The processor was full for 50% of the build.',
    );
  });

  it('says how far behind in time when it was a second or more, and leaves out what it does not know', () => {
    const r = recordOf(
      chain({
        tasks: [task('kernel', 'compile', 0, 60_000), task('glibc', 'compile', 0, 50_000)],
        chain: [['kernel', 'compile', 0, 60_000]],
      }),
    );

    expect(timeSay(r)).toBe(
      'kernel was the longest chain: 1 task one after another, 1 m 00 s.' +
        ' The next recipe to finish, glibc, was only 10 s behind it.',
    );
  });

  it('says nothing of a next recipe when none finished before it', () => {
    const r = recordOf(
      chain({ tasks: [task('kernel', 'compile', 0, 60_000)], chain: [['kernel', 'compile', 0, 60_000]] }),
    );

    expect(timeSay(r)).toBe('kernel was the longest chain: 1 task one after another, 1 m 00 s.');
  });

  it('names the closest of several recipes that finished before the longest chain', () => {
    const r = recordOf(
      chain({
        tasks: [
          task('kernel', 'compile', 0, 60_000),
          task('far', 'compile', 0, 10_000),
          task('near', 'compile', 0, 55_000),
        ],
        chain: [['kernel', 'compile', 0, 60_000]],
      }),
    );

    expect(timeSay(r)).toContain('The next recipe to finish, near, was only 5 s behind it.');
  });

  it('names a recipe of the chain that ran no task of its own, with nothing finished before it', () => {
    const r = recordOf(chain({ tasks: [task('other', 'compile', 0, 10)], chain: [['ghost', 'compile', 0, 5000]] }));

    expect(timeSay(r)).toBe('ghost was the longest chain: 1 task one after another, 5 s.');
  });

  it('takes the chain of the call that spent longest on it', () => {
    const short = call({ tasks: [task('a', 'compile', 0, 10)], chain: [['a', 'compile', 0, 10]] });
    const long = call({ started_ms: 10_000, tasks: [task('b', 'compile', 0, 90)], chain: [['b', 'compile', 0, 90]] });

    expect(timeSay(recordOf(short, long))).toMatch(/^b was the longest chain/);
  });
});

describe('the cache of a build', () => {
  it('adds up what each call that counted found, and nothing for a call that did not', () => {
    const sstate = { wanted: 10, local: 6, mirrors: 3, missed: 1, current: 0 };

    expect(cache(recordOf(call({ sstate }), call({ sstate }), call()))).toEqual({
      wanted: 20,
      builder: 12,
      bakery: 6,
      missing: 2,
    });
  });
});

describe('the image by recipe', () => {
  const image = {
    rootfs_kib: 100,
    packages: [
      ['libc', 'glibc', '2', 60],
      ['libm', 'glibc', '2', 10],
      ['app', 'myapp', '1', 30],
    ] as Array<[string, string, string, number]>,
    needs: [
      [2, 0],
      [2, 1],
    ] as Array<[number, number]>,
    licences: { glibc: 'LGPL' },
  };

  it('is nothing when no call built an image', () => {
    expect(imageByRecipe(recordOf(call()))).toBeNull();
  });

  it('lists the recipes by size with their packages, what needs each, and a licence when one is known', () => {
    const got = imageByRecipe(recordOf(call({ image })));

    expect(got).toMatchObject({ rootfsKib: 100, packages: 3 });
    expect(got?.recipes.map((r) => [r.recipe, r.sizeKib, r.licence])).toEqual([
      ['glibc', 70, 'LGPL'],
      ['myapp', 30, ''],
    ]);
    expect(got?.recipes.at(0)?.packages).toEqual([
      { name: 'libc', sizeKib: 60, neededBy: ['app'] },
      { name: 'libm', sizeKib: 10, neededBy: ['app'] },
    ]);
  });
});

describe('how the build ended', () => {
  it('says BitBake failed, nothing to do, how many recipes compiled, or that the image was repacked', () => {
    expect(outcomeSentence(recordOf(call({ outcome: 'failed' })))).toBe('BitBake failed');
    expect(outcomeSentence(recordOf(call()))).toBe('Nothing to do');
    expect(outcomeSentence(recordOf(call({ tasks: [task('a', 'compile', 0, 1)] })))).toBe('1 recipes compiled');
    expect(outcomeSentence(recordOf(call({ tasks: [task('a', 'fetch', 0, 1)] })))).toBe(
      'Nothing compiled, image repacked',
    );
  });
});

describe('the treemap of the image', () => {
  const recipe = (name: string, sizeKib: number): ImageRecipe => ({
    recipe: name,
    version: '1',
    licence: '',
    sizeKib,
    packages: [],
  });
  const area = (t: Array<{ w: number; h: number }>) => t.reduce((s, x) => s + x.w * x.h, 0);

  it('fills the box, each recipe in proportion to its size', () => {
    const tiles = treemap([recipe('a', 50), recipe('b', 30), recipe('c', 20)]);

    expect(area(tiles)).toBeCloseTo(10_000);
    expect(tiles.find((t) => t.recipe === 'a')!.w * tiles.find((t) => t.recipe === 'a')!.h).toBeCloseTo(5000);
  });

  it('gathers the recipes beyond the limit into one tile named other, and leaves out those of no size', () => {
    const tiles = treemap([recipe('a', 50), recipe('b', 30), recipe('c', 15), recipe('d', 5), recipe('e', 0)], 2);

    expect(tiles.map((t) => [t.recipe, t.sizeKib]).sort()).toEqual([
      ['a', 50],
      ['b', 30],
      ['other', 20],
    ]);
  });

  it('is empty when nothing has a size', () => {
    expect(treemap([])).toEqual([]);
    expect(treemap([recipe('a', 0)])).toEqual([]);
  });

  it('lays a long thin recipe list across the box in both directions', () => {
    const tiles = treemap(Array.from({ length: 12 }, (_, i) => recipe(`r${String(i)}`, 100 - i * 7)));

    expect(area(tiles)).toBeCloseTo(10_000);
    expect(tiles.every((t) => t.x >= 0 && t.y >= 0 && t.x + t.w <= 100.001 && t.y + t.h <= 100.001)).toBe(true);
  });
});

describe('what changed since the build before', () => {
  const now = (
    layers: Record<string, string> | null,
    packages: Array<[string, string, string, number]>,
    rootfs: number | null = 10,
  ) => recordOf(call({ layers, image: { rootfs_kib: rootfs, packages, needs: [], licences: {} } }));
  const pkg = (name: string, version: string): [string, string, string, number] => [name, 'r', version, 1];

  it('lists nothing when there is no build before', () => {
    expect(changes(now({ meta: 'a' }, [pkg('x', '1')]), null)).toEqual({
      layers: [],
      added: [],
      removed: [],
      changed: [],
      rootfsDelta: null,
    });
  });

  it('lists the layers that moved, with the revision they were at, and a layer the build before did not have', () => {
    const got = changes(now({ meta: 'b', same: 's', fresh: 'f' }, []), {
      layers: { meta: 'a', same: 's' },
      packages: null,
      rootfs_kib: null,
    });

    expect(got.layers).toEqual([
      { name: 'meta', rev: 'b', was: 'a' },
      { name: 'fresh', rev: 'f', was: null },
    ]);
  });

  it('lists added, removed and changed packages and the change of size', () => {
    const got = changes(now({}, [pkg('kept', '1'), pkg('new', '1'), pkg('bumped', '2')], 15), {
      layers: null,
      packages: [pkg('kept', '1'), pkg('gone', '1'), pkg('bumped', '1')],
      rootfs_kib: 10,
    });

    expect(got).toMatchObject({ added: ['new'], removed: ['gone'], changed: ['bumped'], rootfsDelta: 5, layers: [] });
  });

  it('gives no change of size when either size is unknown, and no package changes when there is no image', () => {
    const before = { layers: null, packages: [pkg('a', '1')], rootfs_kib: 10 };

    expect(changes(now({}, [pkg('a', '1')], null), before).rootfsDelta).toBeNull();
    expect(changes(now({}, [pkg('a', '1')]), { ...before, rootfs_kib: null }).rootfsDelta).toBeNull();
    expect(changes(recordOf(call()), before)).toMatchObject({ added: [], removed: [], rootfsDelta: null });
  });

  it('has no layers to compare when the record holds none', () => {
    expect(changes(recordOf(call()), { layers: { a: '1' }, packages: null, rootfs_kib: null }).layers).toEqual([]);
  });
});
