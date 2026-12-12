import { test } from 'node:test';
import assert from 'node:assert/strict';
import { dropTarget } from '../src/workspace/tab-drag.js';

const rect = (left, top, right, bottom) => ({ left, top, right, bottom });
// A pane from x = left, 400 wide: its bar on top, the row of tabs in the first 250 of it, each tab 100 wide.
const pane = (left, tabs) => ({
  box: rect(left, 0, left + 400, 300), bar: rect(left, 0, left + 400, 30), row: rect(left, 0, left + 250, 30),
  tabs: Array.from({ length: tabs }, (_, i) => rect(left + 100 * i, 0, left + 100 * (i + 1), 30)),
});

test('among the tabs, a tab goes in front of the first whose middle is past the pointer, or last', () => {
  const panes = [pane(0, 2)];
  const at = x => dropTarget({ x, y: 10 }, panes, 0).at;
  assert.deepEqual([at(10), at(49), at(51), at(149), at(151), at(399)], [0, 0, 1, 1, 2, 2]);
  const { mark } = dropTarget({ x: 60, y: 10 }, panes, 0);
  assert.deepEqual(mark, { kind: 'line', left: 99, top: 0, width: 3, height: 30 });
});

test('the line stays in the row of tabs, whose tabs may be scrolled out of it, and an empty row takes a tab at its start', () => {
  assert.equal(dropTarget({ x: 399, y: 10 }, [pane(0, 4)], 0).mark.left, 249);
  assert.deepEqual(dropTarget({ x: 500, y: 10 }, [pane(0, 1), pane(400, 0)], 0), { pane: 1, at: 0, mark: { kind: 'line', left: 399, top: 0, width: 3, height: 30 } });
});

test('over the other pane the tab goes last there; over its own editor, or outside the editors, nowhere', () => {
  const panes = [pane(0, 2), pane(400, 3)];
  assert.deepEqual(dropTarget({ x: 500, y: 200 }, panes, 0), { pane: 1, at: 3, mark: { kind: 'area', left: 400, top: 0, width: 400, height: 300 } });
  assert.equal(dropTarget({ x: 100, y: 200 }, panes, 0), null);
  assert.equal(dropTarget({ x: 100, y: 500 }, panes, 0), null);
});

test('with one pane its right half is the other side, for a pane that keeps a tab', () => {
  assert.deepEqual(dropTarget({ x: 300, y: 200 }, [pane(0, 2)], 0), { pane: 1, at: 0, mark: { kind: 'area', left: 200, top: 0, width: 200, height: 300 } });
  assert.equal(dropTarget({ x: 100, y: 200 }, [pane(0, 2)], 0), null);
  assert.equal(dropTarget({ x: 300, y: 200 }, [pane(0, 1)], 0), null);
});
