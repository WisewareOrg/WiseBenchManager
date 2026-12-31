/** What the server read of a build's own records, and how the build stands among the others. */

/** One installed package. */
export interface Package {
  name: string;
  recipe: string;
  version: string;
  kib: number;
}

/** What a build's image holds: size, packages, their needs and licences. */
interface ImageRecord {
  rootfs_kib: number;
  packages: Package[];
  /** Pairs of package positions: the first needs the second. */
  needs: Array<[number, number]>;
  licences: Record<string, string>;
}

/** A task that ran: recipe, version, task, start, end, outcome, then processor ms, peak KiB and bytes written. */
type TaskTuple = [string, string, string, number, number, number, number | null, number | null, number | null];

/** One call of the build tool within a build. */
export interface CallRecord {
  id: string;
  outcome: 'succeeded' | 'failed' | 'unfinished';
  settings: Record<string, string>;
  started_ms: number;
  duration_ms: number;
  sstate: { wanted: number; local: number; mirrors: number; missed: number; current: number } | null;
  recipe_layers: Record<string, string>;
  tasks: TaskTuple[];
  restored: Record<string, number>;
  load: { bucket_s: number; tasks: number[]; processor: Array<number | null> } | null;
  issues: Array<{ level: string; message: string; count: number; recipe: string | null; task: string | null }>;
  image: ImageRecord | null;
  layers: Record<string, string>;
}

/** What a build did. */
export interface BuildRecord {
  machine: string;
  commit: string | null;
  calls: CallRecord[];
}

/** Something that differs between two builds; `was` or `now` is empty when it is only in the other. */
export interface Change {
  name: string;
  recipe?: string;
  was: string;
  now: string;
  was_kib: number;
  now_kib: number;
}

/** An earlier build of the same target and what differs from it. */
export interface Since {
  number: number;
  duration_ms: number;
  commit: string | null;
  rootfs_kib: number;
  changes: Change[];
}

/** A recipe the cache did not hold: in how many of the builds, and the task time that cost. */
export interface Missing {
  recipe: string;
  layer: string;
  built: number;
  of: number;
  spent_ms: number;
  last: { job: string; number: number; board: string };
  /** How it was built in the build asked about; absent over many builds. */
  how?: 'compiled' | 'built' | 'packaged';
}

/** What the shared state cache holds, by recipe. */
export interface Space {
  at: number;
  bytes: number;
  objects: number;
  recipes: Array<{ recipe: string; bytes: number; objects: number; versions: number }>;
}

/** A build's record with its comparisons. */
export interface ReadyRecord {
  status: 'ready';
  record: BuildRecord;
  /** The recipes this build had to build, the longest first. */
  built: Missing[];
  /** Compared with the build before. */
  layers: Since | null;
  /** Compared with the last earlier build whose image contents were kept. */
  image: Since | null;
  earlierCompiled: number[];
}

/** `pending`: the server is still reading. `none`: the build never got to BitBake, or is not over. */
export type RecordState =
  { status: 'pending' } | { status: 'none' } | { status: 'error'; message: string } | ReadyRecord;

/** The server's answer, or null when there is none. */
export async function ask<T>(url: string): Promise<T | null> {
  try {
    const res = await globalThis.fetch(url);
    return res.ok ? ((await res.json()) as T) : null;
  } catch {
    return null;
  }
}

/** Where a build's record is asked for. */
export const recordUrl = (job: string, number: number, board: string | null): string =>
  `/api/builds/${encodeURIComponent(job)}/${String(number)}/${encodeURIComponent(board ?? 'unknown')}/record`;
