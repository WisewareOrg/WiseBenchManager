/** Where the pages are. */

/** The past builds of a project for one kind of machine. */
export const buildsPage = (project: string, machine: string): string =>
  `/builds/${encodeURIComponent(project)}/${encodeURIComponent(machine)}`;
