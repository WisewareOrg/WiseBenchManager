/** What a person reads on a page, as text that a test can compare. */
import { expect, type Locator, type Page } from '@playwright/test';

/** The window of a phone. */
export const PHONE = { width: 390, height: 844 };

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

/** Opens a panel that is folded at first, by its title. */
export async function unfold(page: Page, name: string): Promise<Locator> {
  const fold = panel(page, name).getByRole('button', { name, exact: true });
  await expect(fold).toHaveAttribute('aria-expanded', 'false');
  await fold.click();
  return panel(page, name);
}

/** The rows of a list, by its name. */
export const rows = (within: Locator, name: string): Locator =>
  within.getByRole('list', { name, exact: true }).getByRole('listitem');

/** The colour that the key of a graph gives to a word. */
export const keyed = (within: Locator, word: string): Promise<string> =>
  rows(within, 'Key')
    .filter({ hasText: new RegExp(`^${word}$`) })
    .locator('i')
    .evaluate((swatch) => getComputedStyle(swatch).backgroundColor);

/** What each of some pictures says. */
export const labels = (pictures: Locator): Promise<Array<string | null>> =>
  pictures.evaluateAll((all) => all.map((picture) => picture.getAttribute('aria-label')));

/** What each picture of a graph says. */
export const told = (within: Locator, graph: string): Promise<Array<string | null>> =>
  labels(within.getByRole('group', { name: graph, exact: true }).getByRole('img'));
