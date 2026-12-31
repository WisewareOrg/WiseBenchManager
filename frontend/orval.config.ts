import { defineConfig } from 'orval';

/** The pages' types and the calls that ask the server, from the one contract. */
export default defineConfig({
  boundary: {
    input: '../boundary/openapi.yaml',
    output: { target: 'src/lib/boundary.ts', client: 'fetch', urlEncodeParameters: true },
  },
});
