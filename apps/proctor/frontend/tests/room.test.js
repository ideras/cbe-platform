import { test } from 'node:test';
import assert from 'node:assert/strict';
import { barParts, capacity, gigabytes, keptRow, removableOf, removalGroups, removalKey, removeContainers, roomAfter, roomLevel, roomShown, roomWarning, useLine, usedShare } from '../src/room.js';

const share = (containers, memory_mb = containers * 1024) => ({ containers, memory_mb });
const room = (extra = {}) => ({ supported: true, known: true, budget_mb: 45056, committed_mb: 34816, memory_mb: 1024, free: 10, exam: null,
  working: share(28), failed: share(2), finished: share(0), leftover: share(4), uses: [], ...extra });
const needing = needed => ({ exam_id: 'e', title: 'Lab', class_name: 'C', needed });

test('a server that tells of no room, or keeps no budget, shows nothing', () => {
  assert.equal(roomShown(null), false);
  assert.equal(roomShown({ supported: false }), false);
  assert.equal(roomShown(room({ budget_mb: 0 })), false);
  assert.equal(roomShown(room()), true);
  assert.equal(roomShown({ supported: true, known: false }), true);
});

test('the level compares the room with what the class still needs', () => {
  assert.equal(roomLevel(room()), 'ok');
  assert.equal(roomLevel(room({ exam: needing(10) })), 'ok');
  assert.equal(roomLevel(room({ exam: needing(14) })), 'low');
  assert.equal(roomLevel(room({ free: 0, exam: needing(0) })), 'full');
  assert.equal(roomLevel({ supported: true, known: false }), 'unknown');
});

test('the warning counts the students who have no workspace', () => {
  assert.equal(roomWarning(room()), '');
  assert.equal(roomWarning(room({ exam: needing(14) })), '14 students still have none');
  assert.equal(roomWarning(room({ free: 0, exam: needing(1) })), '1 student has no workspace');
  assert.equal(roomWarning(room({ free: 0 })), 'No more can start');
});

test('the figures of the card and the bar', () => {
  assert.equal(capacity(room()), 44);
  assert.equal(Math.round(usedShare(room())), 77);
  assert.equal(usedShare(room({ committed_mb: 99999 })), 100);
  assert.equal(gigabytes(45875), '44.8 GB');
  assert.equal(gigabytes(512), '0.5 GB');
  assert.deepEqual(barParts(room()).map(p => [p.key, p.containers]), [['working', 28], ['failed', 2], ['leftover', 4]]);
  // More held than the budget allows still fills the bar and no more.
  const over = barParts(room({ budget_mb: 1024 }));
  assert.ok(Math.abs(over.reduce((sum, part) => sum + part.percent, 0) - 100) < 0.01);
});

test('what an exam’s containers are doing', () => {
  assert.equal(useLine({ class_name: 'Compiladores', working: 28, failed: 2, finished: 0 }), 'Compiladores · 28 working · 2 failed');
  assert.equal(useLine({ class_name: '', working: 0, failed: 0, finished: 1 }), '1 finished');
});

const unused = (session, kind, extra = {}) => ({ session, kind, exam_title: 'Parser lab', account_number: '12021001', student: 'Student One', memory_mb: 1024, ...extra });
const nobody = { exam_title: '', account_number: '', student: '' };
const withUnused = () => room({ failed: share(5), leftover: share(6), committed_mb: 39936, free: 5, unused: [
  unused('a', 'leftover', nobody), unused('b', 'unstarted'), unused('c', 'worked'), unused('d', 'retryable', { exam_title: 'Lexer lab' }),
] });

test('what may be removed leaves out the students who can still try again', () => {
  assert.deepEqual(removableOf(withUnused()).map(item => item.session), ['a', 'b', 'c']);
  assert.deepEqual(removableOf(room()), []);
  assert.deepEqual(removableOf({ supported: true, known: false }), []);
  assert.equal(roomAfter(withUnused(), removableOf(withUnused())), 8);
  assert.notEqual(removalKey([unused('a', 'worked')]), removalKey([unused('a', 'unstarted')]));
});

test('the confirmation says what goes, what is saved and what stays', () => {
  assert.deepEqual(removalGroups(withUnused()).map(g => [g.key, g.tone, g.count, g.who]), [
    ['leftover', 'gone', 1, []], ['unstarted', 'gone', 1, ['12021001 Student One']], ['worked', 'saved', 1, ['12021001 Student One']],
  ]);
  assert.match(removalGroups(withUnused())[2].text, /^Parser lab\. .*final submission/);
  const kept = keptRow(withUnused());
  assert.equal(kept.count, 36); // 39 hold memory and 3 go
  assert.equal(kept.text, '28 working, and 1 failed in Lexer lab whose student can still try again.');
});

test('containers are removed one by one, and a server that stops answering ends the round', async () => {
  const list = [unused('a', 'leftover', nobody), unused('b', 'worked'), unused('c', 'worked'), unused('d', 'unstarted'), unused('e', 'unstarted')];
  const answers = { a: { outcome: 'removed' }, b: { outcome: 'saved' }, c: { outcome: 'kept', reason: 'No copy.' } };
  const steps = [];
  const result = await removeContainers(list, async session => {
    if (!answers[session]) throw new Error('The server is away.');
    return answers[session];
  }, at => steps.push(at));
  assert.deepEqual(steps, [1, 2, 3]);
  assert.deepEqual(result, { removed: 2, saved: 1, untried: 2, problem: 'The server is away.',
    kept: [{ session: 'c', who: '12021001 Student One', exam: 'Parser lab', reason: 'No copy.' }] });
});
