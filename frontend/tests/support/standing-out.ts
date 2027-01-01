/** What stands out on a page, found by its colour as the browser computes it. */
import type { Page } from '@playwright/test';

/** The two fills, and the same two meanings in a graph: failed or beyond a limit, and close to one or out of date. */
const LOOKS = ['rgb(165, 29, 45)', 'rgb(245, 194, 17)', 'rgb(246, 97, 81)'];

/**
 * The text, or the label where there is no text, of each element drawn in one of these looks, from the top of the page
 * down. What is inside such an element belongs to it. A key only explains the colours, so it is left out.
 */
export const standingOut = (page: Page): Promise<string[]> =>
  page.evaluate((looks) => {
    const drawn = (element: Element): boolean => {
      const { width, height } = element.getBoundingClientRect();
      if (!element.checkVisibility({ visibilityProperty: true, opacityProperty: true }) || width + height === 0) {
        return false;
      }
      const style = getComputedStyle(element);
      const colours = [style.backgroundColor];
      if ([...element.childNodes].some((node) => node.nodeType === Node.TEXT_NODE && node.textContent?.trim())) {
        colours.push(style.color);
      }
      if (element instanceof SVGGeometryElement) colours.push(style.fill, style.stroke);
      for (const side of ['top', 'right', 'bottom', 'left']) {
        if (style.getPropertyValue(`border-${side}-width`) !== '0px') {
          colours.push(style.getPropertyValue(`border-${side}-color`));
        }
      }
      return colours.some((colour) => looks.includes(colour));
    };
    const found = [...document.querySelectorAll('body *')].filter(
      (element) => !element.closest('[aria-label="Key"]') && drawn(element),
    );
    const outermost = found.filter((element) => !found.some((other) => other !== element && other.contains(element)));
    return outermost.map((element) => {
      const text = element instanceof HTMLElement ? element.innerText.replaceAll(/\s+/g, ' ').trim() : '';
      return text || (element.closest('[aria-label]')?.getAttribute('aria-label') ?? '');
    });
  }, LOOKS);
