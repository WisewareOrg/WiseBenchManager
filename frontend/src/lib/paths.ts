/** Where the pages and what the server hands out are. Pure. */
import { getGetLogUrl } from './boundary';

const path = (...pieces: string[]): string => pieces.map((piece) => `/${encodeURIComponent(piece)}`).join('');

/** What is running and waiting. */
export const nowPage = (): string => '/';

/** The past builds of a project for one kind of machine. */
export const buildsPage = (project: string, machine: string): string => path('builds', project, machine);

/** What the past tests of a project tell on one kind of machine. */
export const insightsPage = (project: string, machine: string): string => path('insights', project, machine);

/** The past test runs of a project on one kind of machine, and the latest result of each set of tests. */
export const testsPage = (project: string, machine: string): string => path('tests', project, machine);

/** The images that past builds of a project made for one kind of machine. */
export const imagesPage = (project: string, machine: string): string => path('images', project, machine);

/** What the past builds of a project for one kind of machine made again, and what they found in the build caches. */
export const cachesPage = (project: string, machine: string): string => path('caches', project, machine);

/** The page of an unfinished run, with a part of it chosen. */
export const livePage = (job: string, run: string, ...part: string[]): string => path('live', job, run, ...part);

/** The page of a past run, with a part of it chosen. */
export const runPage = (job: string, run: string, ...part: string[]): string => path('runs', job, run, ...part);

/** The page of a past run with a test of one of its parts open. */
export const testPage = (job: string, run: string, part: string, test: string): string =>
  `${runPage(job, run, part)}?test=${encodeURIComponent(test)}`;

/** A file that a run kept, as a download. */
export const fileOf = (job: string, run: string, file: string): string =>
  path('download', job, run, ...file.split('/'));

/** The whole log of a run. */
export const logOf = (job: string, run: string): string => getGetLogUrl(job, run);

/**
 * The same log at the line with which a test began. Jenkins writes the time before each line, which tells it from the same
 * test on another machine. A browser that cannot go to a text shows the log from its top.
 */
export function logAt(job: string, run: string, test: string, startedAt: number): string {
  const line = encodeURIComponent(`[${new Date(startedAt).toISOString()}] ${test}`).replaceAll('-', '%2D');
  return `${logOf(job, run)}#:~:text=${line}`;
}
