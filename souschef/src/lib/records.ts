/** What `build-records` hands over for a build (schema 1), and the states a page can find it in. */

/** The task table of a build call: column names and one row per task. */
interface TaskRows {
  columns: string[];
  rows: Array<[string, string, string, number, number, number, number | null, number | null, number | null]>;
}

/** What a build's image holds: size, packages, their needs and licences. */
interface ImageRecord {
  rootfs_kib: number | null;
  packages: Array<[string, string, string, number]>;
  needs: Array<[number, number]>;
  licences: Record<string, string>;
}

/** One call of the build tool within a build. */
export interface CallRecord {
  id: string;
  targets: string[];
  outcome: 'succeeded' | 'failed' | 'unfinished';
  settings: Record<string, string>;
  started_ms: number | null;
  duration_ms: number;
  sstate: { wanted: number; local: number; mirrors: number; missed: number; current: number } | null;
  recipe_layers: Record<string, string>;
  task_columns: string[];
  tasks: TaskRows['rows'];
  restored: Record<string, number>;
  chain: Array<[string, string, number, number]>;
  load: { bucket_s: number; tasks: number[]; processor: Array<number | null> } | null;
  issues: Array<{ level: string; message: string; count: number; recipe: string | null; task: string | null }>;
  image: ImageRecord | null;
  layers: Record<string, string> | null;
  history: string;
}

/** The record a build hands over once it has run. */
export interface BuildRecord {
  schema: 1;
  machine: string;
  job: string | null;
  number: number | null;
  commit: string | null;
  finished: boolean;
  result: 'passed' | 'failed' | null;
  image: { name: string; size: number; sha256: string } | null;
  calls: CallRecord[];
  collector: { version: number; baseline: string[]; errors: string[]; updated: number };
}

/** `pending`: the run is still going and the record is archived when it ends. `none`: the run ended without one. */
export type RecordState =
  | { status: 'pending' }
  | { status: 'none' }
  | { status: 'error'; message: string }
  | { status: 'ready'; record: BuildRecord; previous: PreviousBuild | null; earlierCompiled: number[] };

/** The nearest earlier build of the same board type that handed over a record: what a page compares with. */
export interface PreviousBuild {
  job: string;
  number: number;
  layers: Record<string, string> | null;
  packages: Array<[string, string, string, number]> | null;
  rootfs_kib: number | null;
}
