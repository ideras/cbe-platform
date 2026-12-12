// Editor tabs are dragged with the pointer: to another place among the tabs of their pane, or to the other side. Not with the browser's
// drag and drop, which the paste guard takes for something dropped from outside the exam.

// How far the pointer goes with the button down before a press on a tab is a drag, and not a click.
const START = 5;
// Over this much of either end of a row of tabs that does not fit, the row scrolls while the tab is held there.
const EDGE = 24;
const STEP = 12;
const EVERY = 30;

const inside = (rect, x, y) => x >= rect.left && x <= rect.right && y >= rect.top && y <= rect.bottom;
const area = (left, rect) => ({ kind: 'area', left, top: rect.top, width: rect.right - left, height: rect.bottom - rect.top });

// Among the tabs: the tab goes in front of the first one whose middle is to the right of the pointer, or last. The line that says so stays
// inside the row, whose tabs may be scrolled out of it.
function amongTabs(x, pane, index) {
  const next = pane.tabs.findIndex(tab => x < (tab.left + tab.right) / 2);
  const at = next < 0 ? pane.tabs.length : next;
  const edge = at < pane.tabs.length ? pane.tabs[at].left : (pane.tabs.at(-1)?.right ?? pane.row.left);
  const left = Math.min(Math.max(edge, pane.row.left), pane.row.right);
  return { pane: index, at, mark: { kind: 'line', left: left - 1, top: pane.row.top, width: 3, height: pane.row.bottom - pane.row.top } };
}

// Where a tab held at {x, y} would go, or null. `panes` are the editor's panes as they are drawn ({ box, bar, row, tabs }: the rectangles
// of the pane, of its tab bar, of the row of tabs in it and of each tab), `from` the one the tab is in. The answer is the pane, the place
// among its tabs (`at`, counted with the dragged tab still there) and what to mark.
export function dropTarget({ x, y }, panes, from) {
  const index = panes.findIndex(pane => inside(pane.box, x, y));
  if (index < 0) return null;
  const pane = panes[index];
  if (y <= pane.bar.bottom) return amongTabs(x, pane, index);
  if (index !== from) return { pane: index, at: pane.tabs.length, mark: area(pane.box.left, pane.box) };
  // With one pane, its right half is the other side, which is made then. A pane with one tab has nothing to leave behind.
  const half = (pane.box.left + pane.box.right) / 2;
  if (panes.length === 1 && pane.tabs.length > 1 && x > half) return { pane: 1, at: 0, mark: area(half, pane.box) };
  return null;
}

const rectOf = node => node.getBoundingClientRect();
const measure = root => [...root.querySelectorAll('[data-pane^="editor-"]')].map(node => ({
  box: rectOf(node), bar: rectOf(node.querySelector('.tabbar')), row: rectOf(node.querySelector('.tabs')),
  tabs: [...node.querySelectorAll('[role="tab"]')].map(rectOf), scroller: node.querySelector('.tabs'),
}));

// Follows a press on a tab of the pane `from` until the button comes up. Nothing happens until the pointer has moved: a press that stays
// where it is is a click. `onMove` hears where the pointer is and where the tab would go, `onDrop` where it was let go, and `onEnd` that
// the drag is over, dropped or not (Escape, the window left, the button let go where the page did not see it). The listeners are the
// window's, not the tab's, which may be taken off the page while it is held (closed with a key).
export function startTabDrag(event, { root, from, onMove, onDrop, onEnd }) {
  const origin = { x: event.clientX, y: event.clientY };
  let point = origin;
  let target = null;
  let timer = null;
  const dragging = () => timer !== null;
  function place() {
    const panes = measure(root);
    target = dropTarget(point, panes, from);
    onMove(point, target);
    return panes;
  }
  function scroll() {
    const panes = place();
    const pane = panes.find(item => inside(item.bar, point.x, point.y));
    if (!pane) return;
    const move = point.x < pane.row.left + EDGE ? -STEP : point.x > pane.row.right - EDGE ? STEP : 0;
    if (move) pane.scroller.scrollLeft += move;
  }
  function move(next) {
    if (next.buttons === 0) { end(); return; }
    point = { x: next.clientX, y: next.clientY };
    if (!dragging()) {
      if (Math.hypot(point.x - origin.x, point.y - origin.y) < START) return;
      timer = setInterval(scroll, EVERY);
    }
    next.preventDefault();
    place();
  }
  function up(next) {
    if (dragging()) { point = { x: next.clientX, y: next.clientY }; place(); if (target) onDrop(target); }
    end();
  }
  // Escape lets go of the tab where it was; the key does nothing else while a tab is held.
  function key(next) {
    if (next.key !== 'Escape' || !dragging()) return;
    next.preventDefault();
    next.stopPropagation();
    end();
  }
  const listeners = [['pointermove', move], ['pointerup', up], ['pointercancel', end], ['blur', end], ['keydown', key]];
  function end(next) {
    // A blur heard on the way down is some element losing the focus, not the window.
    if (next?.type === 'blur' && next.target !== window) return;
    if (dragging()) clearInterval(timer);
    timer = null;
    for (const [type, listener] of listeners) window.removeEventListener(type, listener, true);
    onEnd();
  }
  for (const [type, listener] of listeners) window.addEventListener(type, listener, true);
  return end;
}
