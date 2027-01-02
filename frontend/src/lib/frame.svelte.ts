/** What the menu and the title of a page know together: where one is, and what of the menu is open. */
import { getContext, setContext } from 'svelte';
import { MediaQuery } from 'svelte/reactivity';
import type { ProjectEntry } from './boundary';

const KEY = Symbol('frame');
/** Where the browser remembers whether the menu is folded. */
const KEPT = 'souschef-menu';

/** What a part of the menu is called, in the menu and in the title of its pages. */
export type Section = 'Live' | 'Insights' | 'Builds' | 'Tests' | 'Images' | 'Caches';

/** A kind of machine of a project, as both go by in addresses. */
export interface Kind {
  project: string;
  machine: string;
}

/** Where the open page stands in the menu. */
export interface Place {
  section: Section;
  /** Null where the page is of no kind of machine, or nobody has said yet of which. */
  kind: Kind | null;
  /** The run that the page is of, if it is of one. */
  run: { job: string; run: string } | null;
}

/** The state of the frame round every page. */
export class Frame {
  /** What was last known of the projects; undefined until there is an answer, if only that they cannot be read. */
  known: ProjectEntry[] | undefined = $state.raw();
  place: Place | null = $state.raw(null);
  /** The section whose content is shown; empty for none. */
  open: string = $state('');
  /** Whether it is shown only for as long as the pointer is there. */
  peek: boolean = $state(false);
  /** Whether the menu covers the page, on a phone. */
  shown: boolean = $state(false);

  /** What the person chose; null until then. */
  private kept: string | null = $state(localStorage.getItem(KEPT));
  private readonly narrow = new MediaQuery('max-width: 1109px');
  private readonly phone = new MediaQuery('max-width: 699px');

  /** The projects that have a past; those last known while they cannot be read. */
  get projects(): ProjectEntry[] {
    return this.known ?? [];
  }

  /** A project by its name; undefined until the projects are known, and null when it is not among them. */
  projectOf(name: string): ProjectEntry | null | undefined {
    return this.known && (this.known.find(({ project }) => project === name) ?? null);
  }

  /** Whether the menu is a narrow column of icons. */
  get folded(): boolean {
    return !this.phone.current && (this.kept ?? (this.narrow.current ? 'folded' : 'open')) === 'folded';
  }

  /** Folds or unfolds the menu, and has the browser remember it. */
  fold(): void {
    this.kept = this.folded ? 'open' : 'folded';
    localStorage.setItem(KEPT, this.kept);
  }
}

/** Makes the frame's state for the whole page. */
export const provideFrame = (): Frame => setContext(KEY, new Frame());

/** The frame's state, for the components within it. */
export const getFrame = (): Frame => getContext<Frame>(KEY);
