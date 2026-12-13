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

// Removing unused containers (decision SLOT-6). `room.unused` lists the failed and left over containers that hold memory; those whose
// student can still try again are listed so that the dialog can say they stay.
export const removableOf = room => (room.known ? room.unused ?? [] : []).filter(item => item.kind !== 'retryable');
export const megabytesOf = list => list.reduce((sum, item) => sum + item.memory_mb, 0);

// Which containers a tick was given for: when the list changes, the tick no longer stands.
export const removalKey = list => list.map(item => `${item.session}:${item.kind}`).join(' ');

// How many more workspaces can start once those are gone.
export const roomAfter = (room, list) => Math.floor(Math.max(0, room.budget_mb - (room.committed_mb - megabytesOf(list))) / room.memory_mb);

const examNames = list => [...new Set(list.map(item => item.exam_title))].join(', ');
const whose = item => `${item.account_number} ${item.student}`.trim();

// The rows of the confirmation: what goes, what is saved first, and what is not touched.
export function removalGroups(room) {
  const list = removableOf(room), of = kind => list.filter(item => item.kind === kind);
  const group = (key, tone, title, text, items) => ({ key, tone, title, text, count: items.length, who: items.map(whose).filter(Boolean) });
  const leftover = of('leftover'), unstarted = of('unstarted'), worked = of('worked');
  return [
    leftover.length && group('leftover', 'gone', 'Left over from deleted exams', 'The containers and their files are deleted.', leftover),
    unstarted.length && group('unstarted', 'gone', 'Failed before the student got in', `${examNames(unstarted)}. There is no work of theirs in it.`, unstarted),
    worked.length && group('worked', 'saved', 'Failed after the student had worked', `${examNames(worked)}. The server first saves their files as the final submission. If it cannot, the container stays.`, worked),
  ].filter(Boolean);
}

export function keptRow(room) {
  const retryable = (room.unused ?? []).filter(item => item.kind === 'retryable');
  const stays = [
    room.working.containers && `${room.working.containers} working`,
    room.finished.containers && `${room.finished.containers} finished`,
    retryable.length && `${retryable.length} failed in ${examNames(retryable)} whose ${retryable.length === 1 ? 'student' : 'students'} can still try again`,
  ].filter(Boolean);
  return { count: inUse(room) - removableOf(room).length, text: stays.length ? `${stays.join(', and ')}.` : '' };
}

// Removes the containers one after another, telling of each. The server keeps one it should not remove; a server that stops answering
// ends the round, and what was not tried is told of.
export async function removeContainers(list, remove, onStep = () => {}) {
  const done = { removed: 0, saved: 0, kept: [], untried: 0, problem: '' };
  for (const [index, item] of list.entries()) {
    try {
      const answer = await remove(item.session);
      if (answer.outcome === 'kept') done.kept.push({ session: item.session, who: whose(item), exam: item.exam_title, reason: answer.reason });
      else {
        done.removed++;
        if (answer.outcome === 'saved') done.saved++;
      }
    } catch (error) {
      done.problem = String(error?.message ?? error);
      done.untried = list.length - index;
      break;
    }
    onStep(index + 1);
  }
  return done;
}
