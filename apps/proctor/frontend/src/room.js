// The room for workspaces (decision SLOT-5): the numbers and words the sidebar card and the dialogs show, kept apart from the markup so
// that they can be tested alone. `room` is what the dashboard's WorkspaceRoom returns.

export const gigabyteFigure = mb => String(Number((mb / 1024).toFixed(1)));
export const gigabytes = mb => `${gigabyteFigure(mb)} GB`;
export const plural = (n, noun) => `${n} ${noun}${n === 1 ? '' : 's'}`;

// There is something to show when the server answers about room and keeps a budget, or says it cannot ask its runner.
export const roomShown = room => !!room?.supported && (!room.known || room.budget_mb > 0);

// 'unknown', 'full' (no workspace can start), 'low' (fewer can start than the exam's class still needs) or 'ok'.
export function roomLevel(room) {
  if (!room.known) return 'unknown';
  if (room.free === 0) return 'full';
  return room.exam && room.free < room.exam.needed ? 'low' : 'ok';
}

// The containers that hold memory, and how many there would be with the budget full of ones like the next.
export const inUse = room => room.working.containers + room.failed.containers + room.finished.containers + room.leftover.containers;
export const capacity = room => inUse(room) + room.free;
export const usedShare = room => Math.min(100, room.budget_mb ? room.committed_mb / room.budget_mb * 100 : 0);

// What the sidebar card warns of; '' when there is nothing to warn of.
export function roomWarning(room) {
  const level = roomLevel(room), needed = room.exam?.needed ?? 0;
  if (level === 'low') return `${plural(needed, 'student')} still ${needed === 1 ? 'has' : 'have'} none`;
  if (level !== 'full') return '';
  return needed ? `${plural(needed, 'student')} ${needed === 1 ? 'has' : 'have'} no workspace` : 'No more can start';
}

// The parts of the budget's bar: each kind of container that holds memory, as a percentage of the budget.
export function barParts(room) {
  const whole = Math.max(room.budget_mb, room.committed_mb, 1);
  return [['working', 'Working'], ['failed', 'Failed'], ['finished', 'Finished'], ['leftover', 'Left over']]
    .map(([key, label]) => ({ key, label, containers: room[key].containers, percent: room[key].memory_mb / whole * 100 }))
    .filter(part => part.containers > 0);
}

// What an exam's containers are doing: "Compiladores · 28 working · 2 failed".
export function useLine(use) {
  return [use.class_name, use.working && `${use.working} working`, use.failed && `${use.failed} failed`, use.finished && `${use.finished} finished`]
    .filter(Boolean).join(' · ');
}
