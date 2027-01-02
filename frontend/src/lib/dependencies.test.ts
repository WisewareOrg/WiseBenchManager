import { expect, it } from 'vitest';
import { chain, layout, type Link } from './dependencies';

/** Links as words: "soil water" says that soil leads to water. */
const links = (...pairs: string[]): Link[] => pairs.map((pair) => pair.split(' ') as unknown as Link);

/** Columns and links in an order of their own, where a test asks for none within a column. */
const sorted = (of: ReturnType<typeof layout>): { columns: string[][]; links: string[] } => ({
  columns: of.columns.map((column) => column.toSorted()),
  links: of.links.map((link) => link.join(' ')).toSorted(),
});

it.each([
  ['nothing', [], [], []],
  ['one after another', ['water fruit', 'soil water'], [['soil'], ['water'], ['fruit']], ['soil water', 'water fruit']],
  [
    'one that leads to two, which lead to the same',
    ['soil water', 'soil seed', 'water fruit', 'seed fruit'],
    [['soil'], ['seed', 'water'], ['fruit']],
    ['seed fruit', 'soil seed', 'soil water', 'water fruit'],
  ],
  [
    'one that is needed early and late',
    ['soil fruit', 'soil water', 'water fruit', 'sun fruit'],
    [['soil', 'sun'], ['water'], ['fruit']],
    ['soil water', 'sun fruit', 'water fruit'],
  ],
  [
    'shortcuts over several steps',
    ['soil jam', 'soil water', 'water fruit', 'water jam', 'fruit jam'],
    [['soil'], ['water'], ['fruit'], ['jam']],
    ['fruit jam', 'soil water', 'water fruit'],
  ],
])('puts each piece one column after the last of what leads to it: %s', (_name, given, columns, kept) => {
  expect(sorted(layout(links(...given)))).toEqual({ columns, links: kept });
});

it('puts what the same piece leads to side by side', () => {
  const { columns } = layout(links('soil seed', 'sun fruit', 'soil water'));

  expect(columns).toEqual([
    ['soil', 'sun'],
    ['seed', 'water', 'fruit'],
  ]);
});

const CIRCLE = links('sun water', 'water fruit', 'fruit water', 'fruit jam');

it('shows each piece of a circle once', () => {
  const { columns } = sorted(layout(CIRCLE));

  expect(columns.flat().toSorted()).toEqual(['fruit', 'jam', 'sun', 'water']);
});

it('lays out a graph with more paths than can be counted', () => {
  const squares = Array.from({ length: 40 }, (_, i) => {
    const [from, to] = [String(i), String(i + 1)];
    return [`${from} left-${from}`, `${from} right-${from}`, `left-${from} ${to}`, `right-${from} ${to}`];
  });

  expect(layout(links(...squares.flat())).columns).toHaveLength(81);
});

const WAYS = links('soil water', 'water fruit', 'fruit jam', 'water jam', 'sun fruit');

it.each([
  ['the shortest of several', WAYS, ['soil'], ['soil', 'water', 'jam']],
  ['from the nearest of several', WAYS, ['soil', 'sun', 'water'], ['water', 'jam']],
  ['for a piece that is itself one of them', WAYS, ['soil', 'jam'], ['jam']],
  ['none against the links', links('jam soil'), ['soil'], []],
  ['through a circle', CIRCLE, ['sun'], ['sun', 'water', 'fruit', 'jam']],
  ['none out of a circle', links('soil water', 'water soil', 'sun jam'), ['soil'], []],
])('finds the chain that leads to jam: %s', (_name, given, from, found) => {
  expect(chain(given, from, 'jam')).toEqual(found);
});
