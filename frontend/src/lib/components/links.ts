/** Addresses of the pages and files the components link to, as paths a page passes to `resolve()`. */

/** The address that downloads one archived file of a run; every segment of the file's path is encoded. */
export const downloadHref = (job: string, number: number, path: string): string =>
  `/download/${encodeURIComponent(job)}/${String(number)}/${path
    .split('/')
    .map((segment) => encodeURIComponent(segment))
    .join('/')}`;

/** The address of the raw console log of a run, or of one step of it when `node` is given. */
export const logHref = (job: string, number: number, node: number): string =>
  `/runs/${encodeURIComponent(job)}/${String(number)}/log?node=${String(node)}`;
