// Tweet-style media grid layout.
//
// 1 item: one full-width cell; 2: side by side; 3: one tall cell on the left
// and two stacked on the right; 4: 2x2. More than 4: the first four in 2x2
// and the fourth shows "+N" for the rest (all open in the viewer).

export interface Cell {
  index: number;
  colSpan: 1 | 2;
  rowSpan: 1 | 2;
  /** Number of hidden items shown as an overlay on this cell. */
  more: number;
}

export interface GridLayout {
  rows: 1 | 2;
  cells: Cell[];
}

export function gridLayout(n: number): GridLayout {
  const c = (index: number, colSpan: 1 | 2 = 1, rowSpan: 1 | 2 = 1, more = 0): Cell => ({ index, colSpan, rowSpan, more });
  switch (n) {
    case 0:
      return { rows: 1, cells: [] };
    case 1:
      return { rows: 1, cells: [c(0, 2, 2)] };
    case 2:
      return { rows: 1, cells: [c(0, 1, 2), c(1, 1, 2)] };
    case 3:
      return { rows: 2, cells: [c(0, 1, 2), c(1), c(2)] };
    default:
      return { rows: 2, cells: [c(0), c(1), c(2), c(3, 1, 1, n - 4)] };
  }
}

/** Moves item at index `from` by `delta` positions, returning a new array. */
export function move<T>(arr: readonly T[], from: number, delta: number): T[] {
  const to = from + delta;
  if (from < 0 || from >= arr.length || to < 0 || to >= arr.length) return [...arr];
  const out = [...arr];
  const [x] = out.splice(from, 1);
  out.splice(to, 0, x);
  return out;
}
