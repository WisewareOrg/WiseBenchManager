/** The names that the pages give to what the server only marks. Pure. */

/** A kind of machine; the server says `-` for one that is not known. */
export const machineName = (machine: string): string => (machine === '-' ? 'Unknown machine' : machine);
