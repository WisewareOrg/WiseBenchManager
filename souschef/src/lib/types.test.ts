import { describe, expect, it } from 'vitest';
import { itemKey } from './types';

describe('the key of a build or test run', () => {
  it('is the job, the number and the board type, with unknown for a board that cannot be told', () => {
    expect(itemKey('ci', 7, 'widget')).toBe('ci#7:widget');
    expect(itemKey('ci', 7, null)).toBe('ci#7:unknown');
  });
});
