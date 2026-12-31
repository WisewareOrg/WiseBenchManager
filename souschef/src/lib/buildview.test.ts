import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import {
  cache,
  chainBlocks,
  changes,
  fullShare,
  imageByRecipe,
  outcomeSentence,
  recipes,
  tasks,
  timeSay,
  timeline,
  treemap,
} from './buildview';
import type { BuildRecord, CallRecord } from './records';

// The collector's own output on its fixture build (a real build cut down, names replaced).
const record = JSON.parse(
  readFileSync(new URL('../../tests/fixtures/build-record.json', import.meta.url), 'utf8'),
) as BuildRecord;
const empty = (over: Partial<CallRecord> = {}): CallRecord => ({
  ...record.calls.at(0)!,
  tasks: [],
  restored: {},
  chain: [],
  load: null,
  image: null,
  sstate: null,
  ...over,
});
const compiled = (): BuildRecord => ({
  ...record,
  calls: [
    empty({
      started_ms: 0,
      duration_ms: 100000,
      tasks: [
        ['kernel', '1', 'fetch', 1000, 5000, 0, 10, 100, 0],
        ['kernel', '1', 'compile', 5000, 65000, 0, 5000, 900, 0],
        ['kernel', '1', 'package', 65000, 80000, 0, 50, 10, 0],
        ['glibc', '2', 'compile', 20000, 72000, 0, 2000, 100, 0],
        ['image', '1', 'rootfs', 80000, 95000, 0, 500, 20, 0],
      ],
      chain: [
        ['kernel', 'fetch', 1000, 5000],
        ['kernel', 'compile', 5000, 65000],
        ['kernel', 'package', 65000, 80000],
        ['image', 'rootfs', 80000, 95000],
      ],
      load: { bucket_s: 5, tasks: [1, 2], processor: [1, 0.5, 0.97, null] },
    }),
  ],
});

describe('a build record', () => {
  it('puts every task on one axis and every recipe in a row', () => {
    expect(tasks(record)).toHaveLength(15);
    const all = recipes(record);
    expect(all.find((r) => r.recipe === 'core-image-base')).toMatchObject({ layer: 'meta', ran: 8, compiled: false });
    expect(all.reduce((s, r) => s + r.restored, 0)).toBe(5);
    expect(all.at(0)!.taskMs).toBeGreaterThanOrEqual(all.at(-1)!.taskMs);
  });

  it('says that nothing was compiled, and what took the time', () => {
    expect(timeSay(record)).toMatch(
      /^Nothing was compiled\. BitBake took .+ to start its first task; .+ took most of the rest\.$/,
    );
    expect(outcomeSentence(record)).toBe('Nothing compiled, image repacked');
  });

  it('names the longest chain, how close the next recipe came, and how full the processor was', () => {
    const r = compiled();
    expect(timeSay(r)).toBe(
      'kernel was the longest chain: 3 tasks one after another, 1 m 19 s. ' +
        'The next recipe to finish, glibc, was only 8 s behind it. The processor was full for 67% of the build.',
    );
    expect(fullShare(r)).toBeCloseTo(2 / 3);
    expect(outcomeSentence(r)).toBe('2 recipes compiled');
  });

  it('joins neighbouring tasks of one recipe into one block', () => {
    expect(chainBlocks(compiled().calls.at(0)!).map((b) => [b.recipe, b.tasks])).toEqual([
      ['kernel', 3],
      ['image', 1],
    ]);
  });

  it('does not call an empty call a failure', () => {
    const r: BuildRecord = { ...record, calls: [empty({ duration_ms: 19000, started_ms: 0 })] };
    expect(timeSay(r)).toBe(
      'BitBake found nothing to do. All of the time went on reading recipes and checking the cache.',
    );
    expect(outcomeSentence(r)).toBe('Nothing to do');
    expect(timeline(r).length).toBe(19000);
  });

  it('splits the cache into builder, bakery and missing', () => {
    expect(cache(record)).toEqual({ wanted: 40, builder: 30, bakery: 4, missing: 6 });
  });

  it('shows the image by recipe, with what needs each package', () => {
    const image = imageByRecipe(record)!;
    expect(image.rootfsKib).toBe(1234);
    expect(image.recipes.map((r) => [r.recipe, r.sizeKib, r.licence])).toEqual([
      ['foo', 125, 'MIT'],
      ['bar', 50, ''],
    ]);
    const lib = image.recipes.at(0)!.packages.find((p) => p.name === 'libfoo')!;
    expect(lib.neededBy.sort()).toEqual(['bar', 'baz']);
  });
});

describe('the image map and what changed', () => {
  it('lays the largest recipes out in a box that they fill', () => {
    const tiles = treemap(imageByRecipe(record)!.recipes);
    expect(tiles.map((t) => t.recipe)).toEqual(['foo', 'bar']);
    expect(tiles.reduce((s, t) => s + (t.w * t.h) / 100, 0)).toBeCloseTo(100, 3);
    expect(tiles.at(0)!.w * tiles.at(0)!.h).toBeGreaterThan(tiles.at(1)!.w * tiles.at(1)!.h);
  });

  it('lists the layers and packages that differ from the previous build', () => {
    const before = {
      layers: { meta: 'main:old', 'proj-layer': 'HEAD:60bf954' },
      packages: [
        ['libfoo', 'foo', '0.9', 100],
        ['gone', 'g', '1', 1],
      ] as Array<[string, string, string, number]>,
      rootfs_kib: 1000,
    };
    const c = changes(record, before);
    expect(c.layers).toEqual([{ name: 'meta', rev: 'main:abc', was: 'main:old' }]);
    expect(c.added.sort()).toEqual(['bar', 'baz']);
    expect(c.removed).toEqual(['gone']);
    expect(c.changed).toEqual(['libfoo']);
    expect(c.rootfsDelta).toBe(234);
    expect(changes(record, null).layers).toEqual([]);
  });
});
