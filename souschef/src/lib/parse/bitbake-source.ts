/**
 * Where BitBake's progress comes from. Today it is read out of the console text; BitBake also writes a structured
 * event log on the builder, and a source that reads that can replace this one without the pages or `analyse` changing.
 */
import type { Line } from './console';
import { isBitbake, parseBitbake, parseCachePush, type BitbakeProgress } from './bitbake';

/** A reader of BitBake's progress, whatever it reads it from. */
export interface BitbakeSource {
  /** Whether these step lines are a BitBake run. */
  recognises(lines: Line[]): boolean;
  /** Phase, task counts, running tasks, cache found and missed, warnings and errors. */
  progress(lines: Line[]): BitbakeProgress;
  /** What a cache-push step reported. */
  cachePush(lines: Line[]): BitbakeProgress['cachePush'];
}

/** The source that reads BitBake's console text. */
export const consoleSource: BitbakeSource = {
  recognises: isBitbake,
  progress: parseBitbake,
  cachePush: parseCachePush,
};
