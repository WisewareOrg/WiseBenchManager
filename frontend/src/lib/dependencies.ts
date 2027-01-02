/** What made a build make software again, and what its pieces of software need of each other. Pure. */
import type { Graph, Rebuilt } from './boundary';
import { stepName } from './names';

/** The second needs the first, or was set off by it. */
export type Link = [from: string, to: string];

/** What set off the making again of some software: a change, or that the build caches lacked it. */
export interface Origin {
  /** Tells it from the other origins and from every piece of software. */
  key: string;
  name: string;
  /** What the name is of; empty where the name says all. */
  says: string;
  /** The pieces that changed; null when it began in each piece that it set off. */
  at: string[] | null;
  /** What it set off, the longest first. */
  made: Rebuilt[];
  /** How long the steps of all that took together; null when no time of it is known. */
  ms: number | null;
}

/** How long the steps of some software took together, as far as it is known; null when none of it is. */
function together(made: Rebuilt[]): number | null {
  const known = made.flatMap(({ ms }) => (ms === null ? [] : [ms]));
  return known.length > 0 ? known.reduce((sum, ms) => sum + ms, 0) : null;
}

/** What set off all that a build made again, what cost the most first. */
export function originsOf(rebuilt: Rebuilt[]): Origin[] {
  const changes = new Map<string, { step: string; inputs: string[]; at: Set<string>; made: Set<Rebuilt> }>();
  for (const piece of rebuilt) {
    for (const { software, step, inputs } of piece.causes ?? []) {
      const key = `${step}: ${inputs.join(', ')}`;
      const change = changes.get(key) ?? { step, inputs, at: new Set(), made: new Set() };
      change.at.add(software);
      change.made.add(piece);
      changes.set(key, change);
    }
  }
  const origins = [...changes].map(([key, { step, inputs, at, made }]) => {
    const where = at.size === 1 ? `in ${[...at].join('')}` : `in ${String(at.size)} pieces`;
    const says = `changed, ${inputs.length === 1 ? 'an input' : 'inputs'} of ${stepName(step)} ${where}`;
    return { key, name: inputs.join(', '), says, at: [...at], made: [...made] };
  });
  const uncaused = rebuilt.filter(({ causes }) => !causes?.length);
  const others = [
    { name: 'Gone from the caches', made: uncaused.filter(({ notHeld }) => notHeld) },
    { name: 'Not known', made: uncaused.filter(({ notHeld }) => !notHeld) },
  ].flatMap(({ name, made }) => (made.length > 0 ? [{ key: `: ${name}`, name, says: '', at: null, made }] : []));
  return [...origins, ...others]
    .map((origin) => ({ ...origin, ms: together(origin.made) }))
    .sort((a, b) => (b.ms ?? -1) - (a.ms ?? -1));
}

/** What the software of a build needs, as links from what is needed; null when it was not recorded. */
export function needsOf({ software, needs }: Graph): Link[] | null {
  if (!software || !needs) return null;
  // The contract has pairs, each of two places that are in `software`.
  return (needs as Array<[number, number]>).map(([needing, needed]) => [software[needed], software[needing]] as Link);
}

/** For each name, those that its links lead to. */
function leadingTo(links: Link[]): Map<string, string[]> {
  const found = new Map<string, string[]>();
  for (const [from, to] of links) {
    const known = found.get(from);
    if (known) known.push(to);
    else found.set(from, [to]);
  }
  return found;
}

const turned = (links: Link[]): Link[] => links.map(([from, to]) => [to, from]);

/** The shortest path to a name from the nearest of some others, with both ends; empty when there is none. */
export function chain(links: Link[], from: string[], to: string): string[] {
  const starts = new Set(from);
  const before = leadingTo(turned(links));
  /** What each name that was come by leads to, on the shortest way. */
  const next = new Map<string, string | undefined>([[to, undefined]]);
  for (const name of next.keys()) {
    if (starts.has(name)) {
      const path: string[] = [];
      for (let at: string | undefined = name; at !== undefined; at = next.get(at)) path.push(at);
      return path;
    }
    for (const one of before.get(name) ?? []) if (!next.has(one)) next.set(one, name);
  }
  return [];
}

/** What an origin set off, and where it began. */
const touched = (at: string[], made: Rebuilt[]): Set<string> =>
  new Set([...at, ...made.map(({ software }) => software)]);

/**
 * The shortest way from an origin to a piece of software, without the origin itself. It goes through what the build
 * made again where it can, and else through what it took from the caches, which an earlier build had made again.
 */
export function shortestWay(origin: Origin, piece: string, needs: Link[]): string[] {
  if (!origin.at) return [piece];
  const own = touched(origin.at, origin.made);
  const within = chain(
    needs.filter(([from, to]) => own.has(from) && own.has(to)),
    origin.at,
    piece,
  );
  if (within.length > 0) return within;
  const through = chain(needs, origin.at, piece);
  return through.length > 0 ? through : [piece];
}

/** The links from each name of a path to the next. */
const asLinks = (path: string[]): Link[] => path.slice(1).map((to, i) => [path[i], to] as Link);

/** Every way from an origin to a piece of software through what the build made again. */
function everyWay(origin: Origin, piece: string, needs: Link[]): Link[] {
  const { key, at, made } = origin;
  if (!at) return [[key, piece]];
  const own = touched(at, made);
  const before = leadingTo(turned(needs.filter(([from, to]) => own.has(from) && own.has(to))));
  const reached = new Set([piece]);
  const links: Link[] = [];
  for (const name of reached) {
    const needed = before.get(name) ?? [];
    for (const one of needed) {
      reached.add(one);
      links.push([one, name]);
    }
    if (at.includes(name)) links.push([key, name]);
    else if (needed.length === 0) links.push(...asLinks([key, ...shortestWay(origin, name, needs)]));
  }
  return links;
}

/** What leads from some origins to a piece of software: every way, or the shortest from each. */
export function waysTo(piece: string, origins: Origin[], needs: Link[], every: boolean): Link[] {
  return origins.flatMap((origin) =>
    every ? everyWay(origin, piece, needs) : asLinks([origin.key, ...shortestWay(origin, piece, needs)]),
  );
}

/** What needs a piece of software directly and was made again through a change that had reached that piece. */
export function setOffBy(piece: string, origins: Origin[], needs: Link[]): string[] {
  const own = new Set(origins.flatMap(({ at, made }) => (at ? made.map(({ software }) => software) : [])));
  return [...new Set(needs.flatMap(([from, to]) => (from === piece && own.has(to) ? [to] : [])))];
}

/** Something in the graph that can be pressed. */
export interface Node {
  name: string;
  look: 'origin' | 'made' | 'reused' | 'more';
  /** What is said of it beside its name. */
  says: string;
  /** How long its steps took; empty when that is not to be told. */
  took: string;
  failed: boolean;
  /** Whether it is the one that is chosen; left out where it is none to choose. */
  pressed?: boolean;
  onpress: () => void;
}

/** Names in columns, each after all that leads to it, and the links to draw between them. */
export interface Layout {
  columns: string[][];
  links: Link[];
}

/** The place of a name in its column, counted from the middle of the column. */
export const place = (index: number, column: string[]): number => index - (column.length - 1) / 2;

/**
 * Puts linked names in columns. A link that a longer path tells is left out, and so is one that closes a circle, as two
 * pieces of software can need each other. In its column a name stands near those that lead to it.
 */
export function layout(links: Link[]): Layout {
  const after = leadingTo(links);
  /** Each name with all that it leads to, over any number of links; those it leads to come before it. */
  const reach = new Map<string, Set<string>>();
  const open = new Set<string>();
  const direct = new Map<string, string[]>();
  function visit(name: string): Set<string> {
    open.add(name);
    const next = [...new Set(after.get(name))].filter((to) => !open.has(to));
    const all = new Set(next.flatMap((to) => [to, ...(reach.get(to) ?? visit(to))]));
    open.delete(name);
    direct.set(name, next);
    reach.set(name, all);
    return all;
  }
  for (const name of after.keys()) if (!reach.has(name)) visit(name);

  const kept = [...direct]
    .reverse()
    .flatMap(([from, next]) =>
      next.filter((to) => !next.some((other) => reach.get(other)?.has(to))).map((to): Link => [from, to]),
    );
  const ahead = new Map<string, number>();
  /** The column of a name, as far as the links that were followed say. */
  const columnOf = (name: string): number => ahead.get(name) ?? 0;
  for (const [from, to] of kept) ahead.set(to, Math.max(columnOf(to), columnOf(from) + 1));

  const columns: string[][] = [];
  for (const name of new Set(links.flat())) (columns[columnOf(name)] ??= []).push(name);
  const onward = leadingTo(kept);
  /** For each name, the places of those that lead to it. */
  const places = new Map<string, number[]>();
  const sorted = columns.map((column) => {
    const names = column
      .map((name) => {
        const from = places.get(name) ?? [];
        return { name, mean: from.reduce((sum, one) => sum + one, 0) / Math.max(from.length, 1) };
      })
      .sort((a, b) => a.mean - b.mean)
      .map(({ name }) => name);
    for (const [i, name] of names.entries()) {
      for (const to of onward.get(name) ?? []) places.set(to, [...(places.get(to) ?? []), place(i, names)]);
    }
    return names;
  });
  return { columns: sorted, links: kept };
}
