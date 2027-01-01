/** Where the pages are. */

/** The past builds of a project for one kind of machine. */
export const buildsPage = (project: string, machine: string): string =>
  `/builds/${encodeURIComponent(project)}/${encodeURIComponent(machine)}`;

const partOf = (group: string, job: string, run: string, part?: string): string =>
  ['', group, ...[job, run, ...(part === undefined ? [] : [part])].map((one) => encodeURIComponent(one))].join('/');

/** An unfinished run, with a part of it chosen. */
export const livePage = (job: string, run: string, part?: string): string => partOf('live', job, run, part);

/** A past run, with a part of it chosen. */
export const runPage = (job: string, run: string, part?: string): string => partOf('runs', job, run, part);

/** A file that a run kept. */
export const fileOf = (job: string, run: string, path: string): string =>
  partOf('download', job, run) +
  path
    .split('/')
    .map((one) => `/${encodeURIComponent(one)}`)
    .join('');
