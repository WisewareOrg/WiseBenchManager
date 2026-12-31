import { mkdir, mkdtemp, readdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import type { JunitReport } from '../analyse';
import type { Saved } from '../parse/console';
import { view } from '../../../tests/support/views';
import { MODEL_VERSION, PARSER_VERSION, Store, type StoredBuild } from './store';

const model: Saved = {
  nodes: [],
  outside: [[null, 'line']],
  agents: [],
  skipped: [],
  commit: null,
  ref: null,
  commitMessage: null,
  verdict: null,
};
const junit: JunitReport = { suites: [] };
const stored: StoredBuild = {
  parser: PARSER_VERSION,
  model: MODEL_VERSION,
  meta: {
    build: { number: 1, result: 'SUCCESS', building: false, timestamp: 1, duration: 1, actions: [] },
    stages: null,
    artifacts: [],
  },
  view: view([]),
  hasJunit: true,
};

describe('the folder of finished builds', () => {
  let dir = '';
  let store: Store;

  beforeEach(async () => {
    dir = await mkdtemp(join(tmpdir(), 'souschef-store-'));
    store = new Store(dir);
  });
  afterEach(async () => {
    await rm(dir, { recursive: true, force: true });
  });

  it('gives back what it was given, for a job whose name needs encoding', async () => {
    await store.save('folder/job', 5, stored, model, junit);

    expect(await store.load('folder/job', 5)).toEqual(stored);
    expect(await store.loadModel('folder/job', 5)).toEqual(model);
    expect(await store.loadJunit('folder/job', 5)).toEqual(junit);
  });

  it('keeps no test report for a build that had none', async () => {
    await store.save('j', 1, stored, model, null);

    expect(await store.load('j', 1)).toEqual(stored);
    expect(await store.loadJunit('j', 1)).toBeNull();
  });

  it('answers null for a build it does not hold', async () => {
    expect(await store.load('j', 1)).toBeNull();
    expect(await store.loadModel('j', 1)).toBeNull();
    expect(await store.loadJunit('j', 1)).toBeNull();
    expect(await store.loadRecord('j', 1, 'm')).toBeNull();
  });

  it('answers null for a half-written folder', async () => {
    await mkdir(join(dir, 'j', '1'), { recursive: true });
    await writeFile(join(dir, 'j', '1', 'build.json'), '{"parser":');
    await writeFile(join(dir, 'j', '1', 'model.json.gz'), 'not gzip');
    await writeFile(join(dir, 'j', '1', 'junit.json.gz'), 'not gzip');

    expect(await store.load('j', 1)).toBeNull();
    expect(await store.loadModel('j', 1)).toBeNull();
    expect(await store.loadJunit('j', 1)).toBeNull();
  });

  it('keeps one build record per machine', async () => {
    await store.saveRecord('j', 1, 'board/a', '{"a":1}');
    await store.saveRecord('j', 1, 'board-b', '{"b":2}');

    expect(await store.loadRecord('j', 1, 'board/a')).toBe('{"a":1}');
    expect(await store.loadRecord('j', 1, 'board-b')).toBe('{"b":2}');
  });

  it('lets two writes of the same file at once both succeed and leaves no temporary file behind', async () => {
    const writes = [store.saveRecord('j', 1, 'a', 'first'), store.saveRecord('j', 1, 'a', 'second')];

    await expect(Promise.all(writes)).resolves.toHaveLength(2);

    expect(['first', 'second']).toContain(await store.loadRecord('j', 1, 'a'));
    expect(await readdir(join(dir, 'j', '1'))).toEqual(['record-a.json']);
  });

  it('lists the numbered folders of each job and skips what is not one', async () => {
    await store.save('folder/job', 5, stored, model, null);
    await store.save('j', 2, stored, model, null);
    await mkdir(join(dir, 'j', 'notes'));
    await writeFile(join(dir, 'stray-file'), 'x');

    const listed = await store.list();

    expect(listed.sort()).toEqual([
      ['folder/job', 5],
      ['j', 2],
    ]);
  });

  it('lists nothing when the folder does not exist', async () => {
    expect(await new Store(join(dir, 'absent')).list()).toEqual([]);
  });

  it('forgets a build, and a build it never held', async () => {
    await store.save('j', 1, stored, model, null);

    await store.remove('j', 1);
    await store.remove('j', 99);

    expect(await store.load('j', 1)).toBeNull();
    expect(await store.list()).toEqual([]);
  });
});
