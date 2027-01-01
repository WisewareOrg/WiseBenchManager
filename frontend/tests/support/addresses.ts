/** Where the pages are. */

const kindOf = (group: string, project: string, machine: string): string =>
  ['', group, encodeURIComponent(project), encodeURIComponent(machine)].join('/');

/** The past builds of a project for one kind of machine. */
export const buildsPage = (project: string, machine: string): string => kindOf('builds', project, machine);

/** The past test runs of a project on one kind of machine, and the latest result of each set of tests. */
export const testsPage = (project: string, machine: string): string => kindOf('tests', project, machine);

/** What the tests of a project tell on one kind of machine. */
export const insightsPage = (project: string, machine: string): string => kindOf('insights', project, machine);

/** What a project makes again, and what its past builds for one kind of machine found in the build caches. */
export const cachesPage = (project: string, machine: string): string => kindOf('caches', project, machine);

/** The images that past builds of a project made for one kind of machine. */
export const imagesPage = (project: string, machine: string): string => kindOf('images', project, machine);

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
