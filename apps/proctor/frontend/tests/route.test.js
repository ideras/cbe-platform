import { test } from 'node:test';
import assert from 'node:assert/strict';
import { route } from '../src/route.js';

const sessionId = '12345678-1234-4abc-8def-123456789abc';
const main = { page: 'main', props: {} };

function expectMain(hashes) {
  for (const hash of hashes) assert.deepEqual(route(hash), main, String(hash));
}

test('recognizes the monitoring, review, and image routes produced by Go', () => {
  assert.deepEqual(route('#/monitoring'), { page: 'monitoring', props: {} });
  assert.deepEqual(route(`#/review/${sessionId}`), { page: 'review', props: { sessionId } });
  assert.deepEqual(route('#/image?set=7%2C8&times=12%3A30%2C12%3A31&at=1'), {
    page: 'image', props: { ids: [7, 8], times: ['12:30', '12:31'], start: 1 },
  });
  assert.deepEqual(route('#/image?set=7'), { page: 'image', props: { ids: [7], times: [], start: 0 } });
});

test('missing and unrecognized routes open the main window', () => {
  expectMain([undefined, '', '#/', '#/unknown', '#/monitoring/extra']);
});

test('review routes need a valid session ID', () => {
  expectMain([
    '#/review/', '#/review/not-a-session', `#/review/${sessionId}/extra`,
    '#/review/12345678-1234-1abc-8def-123456789abc',
    '#/review/12345678-1234-4abc-7def-123456789abc',
  ]);
});

test('image routes need a nonempty set of positive safe integer IDs', () => {
  expectMain(['#/image', '#/image?set=', ...['0', '-1', '1.5', 'abc', '9007199254740992'].map(id => `#/image?set=7,${id}`)]);
});

test('the image starting index must be an integer within the set', () => {
  expectMain(['-1', '2', '0.5', 'abc'].map(start => `#/image?set=7,8&at=${start}`));
});
