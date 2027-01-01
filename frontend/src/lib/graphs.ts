/** The paths of the graphs in which each run has a column of width 1. Pure. */

/** A dot in the middle of a column: a line without length, which its round ends make a dot however the graph is stretched. */
export const dot = (column: number, height: number | null): string =>
  height === null ? '' : `M${String(column + 0.5)} ${String(height)}h0`;

/** A line through the middle of the columns, which breaks where a height is not known. */
export const trace = (heights: Array<number | null>): string =>
  heights
    .map((height, i) => {
      if (height === null) return '';
      return (heights[i - 1] ?? null) === null ? dot(i, height) : `L${String(i + 0.5)} ${String(height)}`;
    })
    .join('');
