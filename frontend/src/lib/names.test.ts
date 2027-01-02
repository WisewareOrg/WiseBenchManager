import { expect, it } from 'vitest';
import { runName } from './names';

const COMMIT = '03846c1def2874c68e48a320d89d69f3b72709f7';

it.each([
  ['group/orchard', '7', 'orchard #7'],
  ['orchard', '7~1893456000', 'orchard #7'],
  ['orchard/main%2Ffix-login', '2', 'fix-login #2'],
  [`queue/main%2Fpr-604-${COMMIT}`, '1', 'pr-604 #1'],
  [COMMIT, '1', '03846c1 #1'],
  [`pr-604-${COMMIT}${'0'.repeat(24)}`, '12', 'pr-604 #12'],
  [`pr-604-${COMMIT.slice(1)}`, '1', `pr-604-${COMMIT.slice(1)} #1`],
  [`pr-604-${COMMIT}0`, '1', `pr-604-${COMMIT}0 #1`],
  [`pr-604-${COMMIT}-retry`, '1', `pr-604-${COMMIT}-retry #1`],
  ['100%', '1', '100% #1'],
])('names a run of %s, number %s', (job, run, name) => {
  expect(runName(job, run)).toBe(name);
});
