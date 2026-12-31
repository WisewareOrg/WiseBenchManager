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
