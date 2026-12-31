import { expect, it } from 'vitest';
import { ask } from './ask';

it('gives what the server answers, and null for a refusal or no answer', async () => {
  const answer = (status: number): Promise<{ status: number; data: string }> => Promise.resolve({ status, data: 'x' });

  expect([await ask(answer(200)), await ask(answer(502)), await ask(Promise.reject(new Error('down')))]).toEqual([
    'x',
    null,
    null,
  ]);
});
