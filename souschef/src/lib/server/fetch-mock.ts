/** A `fetch` mock for tests: each request is answered by `answer`, which may throw to model an unreachable upstream. */
export function fetchMock(answer: (url: string) => Response): typeof fetch {
  return (input: Parameters<typeof fetch>[0]): Promise<Response> =>
    new Promise((resolve) => {
      resolve(answer(input instanceof Request ? input.url : input.toString()));
    });
}
