import { test } from 'node:test';
import assert from 'node:assert/strict';
import { FakeWorkspaceServer, versionOf } from './fake-workspace-server.js';

test('a stale write reports the current version without changing the file or emitting an event', async () => {
  const server = new FakeWorkspaceServer({ files: { 'notes.txt': 'on disk' } });
  const events = [];
  server.onMessage = event => events.push(event);

  const reply = await server.request('fs.write', { path: 'notes.txt', base_version: versionOf('old text'), content: 'replacement' });
  assert.deepEqual(reply, { type: 'fs.write', ok: false, code: 'CONFLICT', message: 'the file changed', version: versionOf('on disk') });
  const read = await server.request('fs.read', { path: 'notes.txt' });
  assert.equal(read.content, 'on disk');
  assert.deepEqual(events, []);
});

test('a directory rename moves its descendants and emits one deferred rename event', async () => {
  const server = new FakeWorkspaceServer({ files: { 'src/lib/a.txt': 'kept' } });
  const events = [];
  server.onMessage = event => events.push(event);

  const pending = server.request('fs.rename', { path: 'src', to: 'moved' });
  assert.deepEqual(events, [], 'the event is not sent synchronously');
  assert.deepEqual(await pending, { type: 'fs.rename', ok: true });
  assert.deepEqual(events, [{ type: 'fs.event', kind: 'rename', path: 'moved', is_dir: true, from: 'src' }]);
  assert.deepEqual(await server.request('fs.list', { path: 'moved/lib' }), {
    type: 'fs.list', ok: true, entries: [{ name: 'a.txt', kind: 'file', size: 4, mtime: 0 }],
  });
  assert.equal((await server.request('fs.read', { path: 'moved/lib/a.txt' })).content, 'kept');
  assert.equal((await server.request('fs.list', { path: 'src/lib' })).code, 'NOT_FOUND');
});

test('a committed write whose reply is lost still changes the file and emits once', async () => {
  const server = new FakeWorkspaceServer({ files: { 'notes.txt': 'before' } });
  const events = [];
  server.onMessage = event => events.push(event);
  server.loseNextReply = true;
  const write = { path: 'notes.txt', base_version: versionOf('before'), content: 'after' };

  await assert.rejects(server.request('fs.write', write), /the request may or may not have been done/);
  assert.deepEqual(server.requests, [{ type: 'fs.write', ...write }]);
  assert.deepEqual(await server.request('fs.read', { path: 'notes.txt' }), {
    type: 'fs.read', ok: true, content: 'after', version: versionOf('after'), size: 5,
  });
  assert.deepEqual(events, [{ type: 'fs.event', kind: 'modify', path: 'notes.txt', is_dir: false }]);
});
