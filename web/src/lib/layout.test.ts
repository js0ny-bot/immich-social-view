import { describe, expect, it } from 'vitest';
import { gridLayout, move } from './layout';

describe('gridLayout', () => {
  it('handles the tweet layouts', () => {
    expect(gridLayout(0).cells).toEqual([]);
    expect(gridLayout(1).cells).toEqual([{ index: 0, colSpan: 2, rowSpan: 2, more: 0 }]);
    expect(gridLayout(2).cells.map((c) => c.rowSpan)).toEqual([2, 2]);
    expect(gridLayout(3)).toMatchObject({ rows: 2, cells: [{ rowSpan: 2 }, { rowSpan: 1 }, { rowSpan: 1 }] });
    expect(gridLayout(4).cells.map((c) => c.more)).toEqual([0, 0, 0, 0]);
  });
  it('collapses extra items into a +N overlay', () => {
    const l = gridLayout(9);
    expect(l.cells).toHaveLength(4);
    expect(l.cells[3].more).toBe(5);
  });
});

describe('move', () => {
  it('reorders without mutating', () => {
    const a = ['a', 'b', 'c'];
    expect(move(a, 0, 1)).toEqual(['b', 'a', 'c']);
    expect(move(a, 2, -2)).toEqual(['c', 'a', 'b']);
    expect(a).toEqual(['a', 'b', 'c']);
  });
  it('ignores moves past the ends', () => {
    expect(move(['a', 'b'], 0, -1)).toEqual(['a', 'b']);
    expect(move(['a', 'b'], 1, 1)).toEqual(['a', 'b']);
  });
});
