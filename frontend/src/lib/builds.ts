/** What the page of a build works out from its steps. Pure. */
import type { BuildStep, Output, ProductLayers } from './boundary';
import { stepName } from './names';

/** A piece of software with the steps that a build took for it. */
export interface Piece {
  software: string;
  /** By their start. */
  steps: BuildStep[];
  /** When the first of them started. */
  start: number;
  /** How long they took together, which can be longer than the build where several ran at once. */
  ms: number;
}

/** The pieces of software by the time of their steps, the longest first. */
export function pieces(steps: BuildStep[]): Piece[] {
  const found = new Map<string, Piece>();
  for (const step of [...steps].sort((a, b) => a.start - b.start)) {
    const piece = found.get(step.software) ?? { software: step.software, steps: [], start: step.start, ms: 0 };
    piece.steps.push(step);
    piece.ms += step.ms;
    found.set(step.software, piece);
  }
  return [...found.values()].sort((a, b) => b.ms - a.ms || a.software.localeCompare(b.software));
}

/** What an axis counts in, in milliseconds: seconds, minutes and hours that are easy to read. */
const UNITS = [1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200, 18_000].map((seconds) => seconds * 1000);

/** The times to write under an axis of this length, at most eight, from its start on. */
export function ticks(length: number): number[] {
  // The first that is large enough: all those before which there is one too small, the last of them where none is.
  const unit = Math.max(1000, ...UNITS.filter((_, i) => length / (UNITS[i - 1] ?? length) > 8));
  return Array.from({ length: Math.ceil(length / unit) }, (_, i) => i * unit);
}

/** The area under shares of a whole, each one wide and 100 high, with a gap where one is not known. */
export const area = (shares: Array<number | null>): string =>
  shares.map((share, i) => (share === null ? '' : `M${String(i)} 100V${String(100 - share * 100)}h1V100z`)).join('');

/** The row that is open once one is pressed: that one, or none when it was open before. */
export const pressed = (open: string, row: string): string => (open === row ? '' : row);

/** What the colours of steps mean. */
export const COLOURS: Array<{ word: string; colour: string }> = [
  { word: 'made again', colour: 'amount' },
  { word: 'reused', colour: 'unmade' },
  { word: 'failed', colour: 'fail' },
  { word: 'stopped', colour: 'off' },
];

/** The colour of a step: how it ended when it did not pass, else whether its software was made again. */
export function colourOf({ state }: BuildStep, made: boolean): string {
  if (state === 'failed') return 'fail';
  if (state === 'stopped') return 'off';
  return made ? 'amount' : 'unmade';
}

/** Outputs by the software they are of, that with the most first. */
export function outputsOf(outputs: Output[]): Array<{ software: string; steps: string[] }> {
  const found = new Map<string, string[]>();
  for (const { software, step } of outputs) found.set(software, [...(found.get(software) ?? []), stepName(step)]);
  return [...found].map(([software, steps]) => ({ software, steps })).sort((a, b) => b.steps.length - a.steps.length);
}

/** What is known of the layers of a build, with the names of the products that it holds for. */
export type SharedLayers = Omit<ProductLayers, 'product'> & { products: string[] };

/** The layers of a build, once for all products of which the same is known. */
export function layersOf(layers: ProductLayers[]): SharedLayers[] {
  const found = new Map<string, SharedLayers>();
  for (const { product, ...known } of layers) {
    const key = JSON.stringify(known);
    const shared = found.get(key) ?? { ...known, products: [] };
    shared.products.push(product);
    found.set(key, shared);
  }
  return [...found.values()];
}
