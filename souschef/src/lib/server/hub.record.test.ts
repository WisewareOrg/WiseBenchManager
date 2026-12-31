import { mkdir, writeFile } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it, vi } from 'vitest';
import type { BuildRecord } from '../records';
import { build, cleanUpHubs, hubOn } from '../../../tests/support/hub';
import { freshState, type MockBuild, type MockState } from '../../../tests/support/jenkins';

cleanUpHubs();

const base = JSON.parse(
  readFileSync(new URL('../../../tests/fixtures/build-record.json', import.meta.url), 'utf8'),
) as BuildRecord;

/** The fixture record, changed so that `n` recipes ran a compile task, as text. */
const recordText = (n: number, over: Partial<BuildRecord> = {}, bare = false): string => {
  const call = { ...base.calls.at(0)!, ...(bare ? { image: null, layers: null } : {}) };
  const tasks = Array.from({ length: n }, (_, i): BuildRecord['calls'][number]['tasks'][number] => [
    `recipe${String(i)}`,
    '1',
    'compile',
    i * 10,
    i * 10 + 5,
    0,
    1,
    1,
    0,
  ]);
  return JSON.stringify({ ...base, ...over, calls: [{ ...call, tasks }] });
};

const RECORD = 'records/build-a.json';
const withRecord = (number: number, text: string | null, over: Partial<MockBuild> = {}): [MockBuild, string | null] => [
  build(number, { artifacts: text === null ? [] : [{ name: 'build-a.json', path: RECORD }], ...over }),
  text,
];

/** A hub that has read the builds, each with its record archived (or none). */
async function settledWith(
  builds: Array<[MockBuild, string | null]>,
  files: Record<string, string> = {},
  unreachable: string[] = [],
) {
  const state: MockState = freshState();
  state.jobs.ci = builds.map(([b]) => b);
  state.files[RECORD] = builds.find(([, text]) => text !== null)?.[1] ?? '';
  Object.assign(state.files, files);
  state.unreachable = unreachable;
  const made = await hubOn(state);
  await made.hub.refresh();
  if (!unreachable.length) {
    // The records are kept in the background when a build settles.
    await vi.waitFor(async () => {
      for (const [b] of builds) {
        const archived = !b.building && (b.artifacts?.some((a) => a.path.endsWith(RECORD)) ?? false);
        if (archived) expect(await made.store.loadRecord('ci', b.number, 'a')).not.toBeNull();
      }
    });
  }
  return { ...made, state };
}

describe('the record of a finished build', () => {
  it('is read from Jenkins when the run settles, kept on disk, and then shown from there', async () => {
    const text = recordText(2);
    const { hub, store, state } = await settledWith([withRecord(1, text)]);
    await vi.waitFor(async () => {
      expect(await store.loadRecord('ci', 1, 'a')).toBe(text);
    });

    const state1 = await hub.record('ci', 1, 'a');
    const reads = state.asked.filter((p) => p.includes('/artifact/records')).length;
    await hub.record('ci', 1, 'a');

    expect(state1).toMatchObject({ status: 'ready', previous: null, earlierCompiled: [] });
    expect(state.asked.filter((p) => p.includes('/artifact/records')).length).toBe(reads);
  });

  it('says what the nearest earlier build with a record held, and how many recipes the others compiled', async () => {
    const hubs = await settledWith([
      withRecord(1, recordText(3)),
      withRecord(2, recordText(1)),
      withRecord(3, recordText(5)),
    ]);
    // the mock serves one file per path; give each build its own copy on disk
    await hubs.store.saveRecord('ci', 1, 'a', recordText(3));
    await hubs.store.saveRecord('ci', 2, 'a', recordText(1));
    await hubs.store.saveRecord('ci', 3, 'a', recordText(5));

    const state = await hubs.hub.record('ci', 3, 'a');

    expect(state).toMatchObject({
      status: 'ready',
      earlierCompiled: [1, 3],
      previous: { job: 'ci', number: 2, rootfs_kib: 1234 },
    });
  });

  it('skips an earlier build whose record is missing or unreadable', async () => {
    const hubs = await settledWith([withRecord(1, recordText(3)), withRecord(2, null), withRecord(3, recordText(5))]);
    await hubs.store.saveRecord('ci', 1, 'a', recordText(3));
    await hubs.store.saveRecord('ci', 2, 'a', 'not json');
    await hubs.store.saveRecord('ci', 3, 'a', recordText(5));

    const state = await hubs.hub.record('ci', 3, 'a');

    expect(state).toMatchObject({ earlierCompiled: [3], previous: { number: 1 } });
  });

  it('leaves out of the previous build what its record did not hold', async () => {
    const hubs = await settledWith([withRecord(1, recordText(1, {}, true)), withRecord(2, recordText(2))]);
    await hubs.store.saveRecord('ci', 1, 'a', recordText(1, {}, true));

    const got = await hubs.hub.record('ci', 2, 'a');

    expect(got).toMatchObject({ previous: { number: 1, layers: null, packages: null, rootfs_kib: null } });
  });

  it('has no previous build when no earlier build kept a record', async () => {
    const hubs = await settledWith([withRecord(1, null), withRecord(2, recordText(1))]);
    await hubs.store.saveRecord('ci', 2, 'a', recordText(1));

    expect(await hubs.hub.record('ci', 2, 'a')).toMatchObject({ previous: null, earlierCompiled: [] });
  });

  it('reads a record from the records folder before anything else, and earlier ones from it too', async () => {
    const state = freshState();
    state.jobs.ci = [build(1, { artifacts: [] }), build(2, { artifacts: [] }), build(3, { artifacts: [] })];
    const { hub, dir } = await hubOn(state, {});
    await hub.refresh();
    const folder = join(dir, 'records');
    await mkdir(join(folder, 'ci', '3'), { recursive: true });
    await mkdir(join(folder, 'ci', '1'), { recursive: true });
    await writeFile(join(folder, 'ci', '3', 'build-a.json'), recordText(2));
    await writeFile(join(folder, 'ci', '1', 'build-a.json'), recordText(4));
    const withFolder = await hubOn(state, { recordsDir: folder });
    await withFolder.hub.refresh();

    const got = await withFolder.hub.record('ci', 3, 'a');

    expect(got).toMatchObject({ status: 'ready', earlierCompiled: [4], previous: { number: 1 } });
  });

  it('is none for a build without a record, a board that cannot be told, and a run it does not know', async () => {
    const hubs = await settledWith([withRecord(1, null)]);

    expect(await hubs.hub.record('ci', 1, 'a')).toEqual({ status: 'none' });
    expect(await hubs.hub.record('ci', 1, 'unknown')).toEqual({ status: 'none' });
    expect(await hubs.hub.record('ci', 99, 'a')).toEqual({ status: 'none' });
  });

  it('is pending while the run goes on', async () => {
    const hubs = await settledWith([withRecord(1, recordText(1), { building: true, result: null })]);

    expect(await hubs.hub.record('ci', 1, 'a')).toEqual({ status: 'pending' });
  });

  it('says it cannot read a record that is not JSON, or is of another kind', async () => {
    const notJson = await settledWith([withRecord(1, 'not json')]);
    const other = await settledWith([withRecord(1, JSON.stringify({ schema: 2 }))]);
    const nothing = await settledWith([withRecord(1, 'null')]);

    expect(await notJson.hub.record('ci', 1, 'a')).toEqual({
      status: 'error',
      message: 'The record could not be read',
    });
    expect(await other.hub.record('ci', 1, 'a')).toEqual({
      status: 'error',
      message: 'The record is of a kind this page does not read',
    });
    expect((await nothing.hub.record('ci', 1, 'a')).status).toBe('error');
  });

  it('says Jenkins is unreachable when the file cannot be fetched, naming no address', async () => {
    const hubs = await settledWith([withRecord(1, recordText(1))], {}, ['/artifact/']);

    const got = await hubs.hub.record('ci', 1, 'a');

    expect(got).toEqual({ status: 'error', message: 'Jenkins is unreachable' });
  });

  it('finds the record of an archive nested in a folder', async () => {
    const text = recordText(1);
    const nested = build(1, { artifacts: [{ name: 'build-a.json', path: 'out/records/build-a.json' }] });
    const hubs = await settledWith([[nested, null]], { 'out/records/build-a.json': text });

    expect(await hubs.hub.record('ci', 1, 'a')).toMatchObject({ status: 'ready' });
  });
});
