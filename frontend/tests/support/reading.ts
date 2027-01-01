/** What a person reads on a page, as text that a test can compare. */
import type { Locator } from '@playwright/test';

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
