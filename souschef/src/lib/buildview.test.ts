import { describe, expect, it } from 'vitest';
import {
  cache,
  compiledCount,
  fullShare,
  imageByRecipe,
  recipes,
  tasks,
  timeline,
  timeSay,
  treemap,
  type ImageRecipe,
} from './buildview';
import type { BuildRecord, CallRecord, Task } from './boundary';

const call = (over: Partial<CallRecord> = {}): CallRecord => ({
  id: '1',
  outcome: 'succeeded',
  settings: {},
  started_ms: 0,
  duration_ms: 60_000,
  sstate: null,
  recipe_layers: {},
  tasks: [],
  restored: {},
  load: null,
  issues: [],
  image: null,
  layers: {},
  ...over,
});
const build = (...calls: CallRecord[]): BuildRecord => ({ machine: 'm', commit: 'abcdef0123', calls });
const task = (recipe: string, name: string, start: number, end: number): Task => ({
  recipe,
  version: '1.0',
  task: name,
  start,
  end,
  failed: false,
  cpuMs: null,
  rssKib: null,
  written: null,
});

/** Two calls: the first compiles a kernel, packages a library and restores a tool, the second bundles them. */
const two = build(
  call({
    started_ms: 1000,
    tasks: [task('kernel', 'compile', 5000, 45_000), task('lib', 'package', 6000, 16_000)],
    restored: { tool: 3, lib: 1 },
    recipe_layers: { kernel: 'upper', lib: 'other' },
    layers: { upper: 'main:abcdef0123', other: 'main:999' },
    sstate: { wanted: 10, local: 6, mirrors: 1, missed: 3, current: 0 },
    load: { bucket_s: 5, tasks: [], processor: [1, 0.5, null] },
  }),
  call({
    started_ms: 71_000,
    duration_ms: 10_000,
    tasks: [task('bundle', 'bundle', 2000, 5000)],
    layers: { upper: 'main:abcdef0123' },
    sstate: { wanted: 2, local: 1, mirrors: 0, missed: 1, current: 0 },
  }),
);

describe('a build of two calls', () => {
  it('lies on one axis, with the gap between the calls as it was', () => {
    expect(timeline(two)).toEqual({ origin: 1000, length: 80_000, offsets: [0, 70_000] });
    expect(tasks(two).map((t) => [t.recipe, t.start, t.end])).toEqual([
      ['kernel', 5000, 45_000],
      ['lib', 6000, 16_000],
      ['bundle', 72_000, 75_000],
    ]);
    expect(timeline(build())).toEqual({ origin: 0, length: 0, offsets: [] });
  });

  it('gives its recipes the slowest first, with those only restored', () => {
    expect(recipes(two).map((r) => [r.recipe, r.layer, r.taskMs, r.ran, r.restored])).toEqual([
      ['kernel', 'upper', 40_000, 1, 0],
      ['lib', 'other', 10_000, 1, 1],
      ['bundle', '', 3000, 1, 0],
      ['tool', '', 0, 0, 3],
    ]);
    expect(compiledCount(two)).toBe(1);
  });

  it('adds up what it wanted from the cache and how long the processor was full', () => {
    expect(cache(two)).toEqual({ wanted: 12, builder: 7, bakery: 1, missing: 4 });
    expect(fullShare(two)).toBe(0.5);
    expect(fullShare(build(call()))).toBeNull();
  });
});

describe('the sentences', () => {
  it('say what took the time', () => {
    expect(timeSay(two)).toBe(
      'kernel took the most: 1 task, 40 s added up; then lib, 10 s. The processor was full for 50% of the build.',
    );
    expect(timeSay(build(call({ tasks: [task('a', 'compile', 0, 1000)] })))).toBe(
      'a took the most: 1 task, 1 s added up.',
    );
    expect(timeSay(build(call({ tasks: [task('image', 'rootfs', 4000, 9000)] })))).toBe(
      'Nothing was compiled. BitBake took 4 s to start its first task; image took most of the rest.',
    );
    expect(timeSay(build(call()))).toContain('found nothing to do');
  });
});

describe('the image', () => {
  const pkg = (name: string, recipe: string, kib: number) => ({ name, recipe, version: '1', kib });

  it('is given by recipe, the largest first, with what needs each package', () => {
    const image = {
      rootfs_kib: 100,
      packages: [pkg('app', 'app', 10), pkg('libc', 'libc', 30), pkg('libc-extra', 'libc', 40)],
      needs: [
        { package: 0, needs: 1 },
        { package: 2, needs: 1 },
      ],
      licences: { libc: 'LGPL' },
    };
    const got = imageByRecipe(build(call({ image })))!;

    expect(got.packages).toBe(3);
    expect(got.recipes.map((r) => [r.recipe, r.sizeKib, r.licence])).toEqual([
      ['libc', 70, 'LGPL'],
      ['app', 10, ''],
    ]);
    expect(got.recipes.at(0)!.packages).toEqual([
      { name: 'libc-extra', sizeKib: 40, neededBy: [] },
      { name: 'libc', sizeKib: 30, neededBy: ['app', 'libc-extra'] },
    ]);
    expect(imageByRecipe(two)).toBeNull();
  });

  it('fills the map exactly, the smallest recipes together as one tile', () => {
    const list = [40, 30, 20, 5, 5].map((sizeKib, i): ImageRecipe => ({
      recipe: String(i),
      version: '',
      licence: '',
      sizeKib,
      packages: [],
    }));
    const tiles = treemap(list, 3);

    expect(tiles.map((t) => t.recipe)).toEqual(['0', '1', '2', 'other']);
    for (const t of tiles) expect(t.w * t.h).toBeCloseTo(t.sizeKib * 100);
    expect(treemap([])).toEqual([]);
  });
});
