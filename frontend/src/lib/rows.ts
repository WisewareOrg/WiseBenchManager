/** Rows that open, one at a time. Pure. */

/** The row that is open once one is pressed: that one, or none when it was open before. */
export const pressed = (open: string, row: string): string => (open === row ? '' : row);
