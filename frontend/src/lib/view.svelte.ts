/** What a person has opened and folded of a panel. It lasts as long as the page is open. */
export class View {
  /** Shows all there is, at the full width. */
  all: boolean = $state(false);
  /** Shows the header alone. */
  folded: boolean = $state(false);

  constructor(folded = false) {
    this.folded = folded;
  }
}

/** A panel that starts folded where the screen is as narrow as a phone's, and the styles set all in one column. */
export const foldedOnPhone = (): View => new View(globalThis.matchMedia('(max-width: 699px)').matches);
