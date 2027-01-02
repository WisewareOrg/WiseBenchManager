/** A page of a list of the past, with what asks for the one after it; null when there is none. */
export interface Rows<R> {
  rows: R[];
  next: string | null;
}

/** The first pages of a list of the past as one; what was last shown when one of them cannot be read, if only null. */
export async function askPages<R>(
  page: (before: string) => Promise<{ status: 200; data: Rows<R> } | { status: 404 | 503; data: unknown }>,
  count: number,
  last: Rows<R> | null | undefined,
): Promise<Rows<R> | null> {
  const all: Rows<R> = { rows: [], next: '0' };
  for (let i = 0; i < count && all.next !== null; i++) {
    const answer = await ask(page(all.next));
    if (!answer) return last ?? null;
    all.rows.push(...answer.rows);
    all.next = answer.next;
  }
  return all;
}

/** The server's answer to one of the generated calls, or null when it refuses or there is none. */
export async function ask<T extends { status: number; data: unknown }>(
  call: Promise<T>,
): Promise<Extract<T, { status: 200 }>['data'] | null> {
  try {
    const answer = await call;
    return answer.status === 200 ? answer.data : null;
  } catch {
    return null;
  }
}
