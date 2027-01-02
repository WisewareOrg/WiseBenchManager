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

const pathOf = (...pieces: Array<string | undefined>): string =>
  pieces
    .filter((piece) => piece !== undefined)
    .map((piece) => `/${encodeURIComponent(piece)}`)
    .join('');

/** An unfinished run, with a part of it chosen, and a tab of that. */
export const livePage = (job: string, run: string, part?: string, tab?: string): string =>
  pathOf('live', job, run, part, tab);

/** A past run, with a part of it chosen, and a tab of that. */
export const runPage = (job: string, run: string, part?: string, tab?: string): string =>
  pathOf('runs', job, run, part, tab);

/** A past run, with a test of one of its parts opened, by the whole id of the test. */
export const testPage = (job: string, run: string, part: string, test: string): string =>
  `${runPage(job, run, part)}?test=${encodeURIComponent(test)}`;

/** A file that a run kept. */
export const fileOf = (job: string, run: string, path: string): string =>
  pathOf('download', job, run, ...path.split('/'));
