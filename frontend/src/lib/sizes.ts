/** What the page of images works out from sizes. Pure. */
import type { ImageHistory, SoftwareHistory } from './boundary';
import { shortRunName } from './names';

/** The size of an image, or of a piece of software in it. */
export interface Sized {
  job: string;
  run: string;
  /** When the build of the image started. */
  at: number;
  /** Null when it was not recorded; 0 for a piece that the image does not hold. */
  bytes: number | null;
  /** Whether the image holds it. */
  held: boolean;
}

/** The size of each image. */
export const imageSizes = ({ images }: ImageHistory): Sized[] =>
  images.map(({ job, run, at, bytes }) => ({ job, run, at, bytes, held: true }));

/** The size of a piece of software in each image. */
export const pieceSizes = ({ images }: ImageHistory, { bytes }: SoftwareHistory): Sized[] =>
  images.map(({ job, run, at, sized }, i) => {
    const own = bytes[i] ?? null;
    return { job, run, at, bytes: sized ? (own ?? 0) : null, held: own !== null || !sized };
  });

/** How much larger each is than the one before; null where one of the two is not known. */
export const steps = (sizes: Sized[]): Array<number | null> =>
  sizes.map(({ bytes }, i) => {
    const before = sizes[i - 1]?.bytes ?? null;
    return bytes === null || before === null ? null : bytes - before;
  });

/** The sizes that are known, and how much larger the last of them is than the first. */
export function span(sizes: Sized[]): { known: number; grew: number } {
  const known = sizes.flatMap(({ bytes }) => bytes ?? []);
  return { known: known.length, grew: (known.at(-1) ?? 0) - (known[0] ?? 0) };
}

/** The place of the latest image whose software has sizes; below zero when none has. */
export const latestSized = ({ images }: ImageHistory): number => images.findLastIndex(({ sized }) => sized);

/** Which image that is, when it is not the newest; empty when it is, or when there is none. */
export function asOf(history: ImageHistory): string {
  const image = history.images.at(latestSized(history));
  return image && image !== history.images.at(-1) ? `as of ${shortRunName(image.job, image.run)}` : '';
}

/** Where a tile of a map lies, in shares of the map's width and height. */
export interface Tile {
  left: number;
  top: number;
  width: number;
  height: number;
}

/** How far the longest tile of a row is from a square, when the row lies along a side of this length. */
function stretch(areas: number[], side: number): number {
  const depth = areas.reduce((sum, area) => sum + area, 0) / side;
  return Math.max(...areas.map((area) => Math.max(depth ** 2 / area, area / depth ** 2)));
}

/**
 * Lays out areas as tiles that fill a map, in their order, each as near to a square as the rows allow: the squarified
 * treemap of Bruls, Huizing and van Wijk. `ratio` is the width of the map for a height of 1.
 */
export function tiles(amounts: number[], ratio: number): Tile[] {
  const whole = amounts.reduce((sum, amount) => sum + amount, 0);
  const areas = amounts.map((amount) => (amount / whole) * ratio);
  const laid: Tile[] = [];
  let left = 0;
  let top = 0;
  while (laid.length < areas.length) {
    const width = ratio - left;
    const height = 1 - top;
    const side = Math.min(width, height);
    const rest = areas.slice(laid.length);
    let count = 1;
    while (count < rest.length && stretch(rest.slice(0, count + 1), side) <= stretch(rest.slice(0, count), side)) {
      count++;
    }
    const row = rest.slice(0, count);
    const depth = row.reduce((sum, area) => sum + area, 0) / side;
    let along = 0;
    for (const area of row) {
      const length = area / depth;
      laid.push(
        width < height
          ? { left: (left + along) / ratio, top, width: length / ratio, height: depth }
          : { left: left / ratio, top: top + along, width: depth / ratio, height: length },
      );
      along += length;
    }
    if (width < height) top += depth;
    else left += depth;
  }
  return laid;
}

/** What a person has made of the list of software. */
export interface ListView {
  folded: boolean;
  /** Whether all of it is shown. */
  deep: boolean;
  /** What is looked for. */
  sought: string;
  /** The piece whose row is open; empty for none. */
  open: string;
}
