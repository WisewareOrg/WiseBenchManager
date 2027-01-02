/** What a person reads on a page, as text that a test can compare. */
import type { Locator, Page } from '@playwright/test';

/** Each element as one line: the labels of its pictures, then its text. */
export const lines = (elements: Locator): Promise<string[]> =>
  elements.evaluateAll((all) =>
    all.map((element) => {
      const pictures = [...element.querySelectorAll('[role="img"]')].map((picture) =>
        picture.getAttribute('aria-label'),
      );
      return [...pictures, (element as HTMLElement).innerText].join(' ').replaceAll(/\s+/g, ' ').trim();
    }),
  );

/** A panel of a page, by its title. */
export const panel = (page: Page, name: string): Locator => page.getByRole('region', { name, exact: true });

/** The rows of a list, by its name. */
export const rows = (within: Locator, name: string): Locator =>
  within.getByRole('list', { name, exact: true }).getByRole('listitem');

/** What each of some pictures says. */
export const labels = (pictures: Locator): Promise<Array<string | null>> =>
  pictures.evaluateAll((all) => all.map((picture) => picture.getAttribute('aria-label')));

/** What each picture of a graph says. */
export const told = (within: Locator, graph: string): Promise<Array<string | null>> =>
  labels(within.getByRole('group', { name: graph, exact: true }).getByRole('img'));
