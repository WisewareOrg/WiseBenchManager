/** Builders for what Souschef's server answers, so a test states only what it is about. */
import type { BuildRow, ProjectEntry, Status } from '../../src/lib/boundary';

/** What every open page takes from the stream: all is well. */
export const status = (over: Partial<Status> = {}): Status => ({
  jenkins: { ok: true, error: null, at: null },
  keeping: { ok: true, error: null },
  history: 1,
  ...over,
});

/** A project with one kind of machine and nothing it makes. */
export const project = (over: Partial<ProjectEntry> = {}): ProjectEntry => ({
  project: 'https://git.example/group/orchard.git',
  name: 'orchard',
  machines: [{ machine: 'apple', products: [] }],
  ...over,
});

/** A line of the past builds: one that passed. */
export const buildRow = (over: Partial<BuildRow> = {}): BuildRow => ({
  job: 'orchard',
  run: '1',
  number: 1,
  state: 'passed',
  startedAt: Date.parse('2030-01-14T09:00:00Z'),
  durationMs: 3_600_000,
  commit: null,
  part: 'apple.compile',
  inside: null,
  label: 'Compile',
  products: [],
  lookups: null,
  rebuilt: null,
  failures: [],
  ...over,
});
