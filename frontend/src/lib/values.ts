/** How a measured value and its limits are written. Pure. */
import type { Limit, Margin, Standing, Value } from './boundary';

/** The colour in a graph for where a value stands to its limits. */
export const STANDING_COLOURS: Record<Standing, string> = { beyond: 'fail', close: 'warn-fill', within: 'amount' };

/** How a value stands out for where it stands to its limits; null when it does not. */
export function lookOf(standing: Standing | null): 'red' | 'yellow' | null {
  if (standing === 'beyond') return 'red';
  return standing === 'close' ? 'yellow' : null;
}

/** What the colours of the bars of some values mean; only those in view. */
export const limitMeanings = (values: Value[]): Array<{ word: string; colour: string }> =>
  [
    { word: 'limit', colour: 'ink', shown: values.some(({ left: share }) => share !== null) },
    {
      word: 'less than 10 % left',
      colour: STANDING_COLOURS.close,
      shown: values.some(({ standing }) => standing === 'close'),
    },
    {
      word: 'beyond the limit',
      colour: STANDING_COLOURS.beyond,
      shown: values.some(({ standing }) => standing === 'beyond'),
    },
  ].filter(({ shown }) => shown);

/** What tells a measured value of the past from the others of its kind of machine. */
export const marginKey = ({ test, value }: Margin): string => `${test} ${value.name}`;

/** A figure with at most three decimals, and its unit. */
export const amount = (n: number, unit: string | null): string =>
  [n.toLocaleString('en', { maximumFractionDigits: 3 }), unit].filter((word) => word !== null).join(' ');

/** What a limit allows: "at most 60 s". */
export const bound = ({ kind, bound: most }: Limit, unit: string | null): string =>
  `at ${kind === 'max' ? 'most' : 'least'} ${amount(most, unit)}`;

/** How far a value is from a limit: "15 s left" or "15 s beyond". */
export const distance = ({ distance: far }: Limit, unit: string | null): string =>
  `${amount(Math.abs(far), unit)} ${far < 0 ? 'beyond' : 'left'}`;

/** The share of a limit that is left in per cent, rounded down; the rest of a tenth of a per cent is no rest. */
export const left = (share: number): string => `${String(Math.floor(share * 100 + 1e-9))} %`;

/** Values with the least left first. One beyond a limit of zero, of which no share can be told, comes before all. */
export function thinnestFirst<V extends Value>(values: V[]): V[] {
  const rank = ({ left: share, standing }: Value): number => share ?? (standing === 'beyond' ? -Infinity : Infinity);
  return [...values].sort((a, b) => Math.sign(rank(a) - rank(b)) || 0);
}
