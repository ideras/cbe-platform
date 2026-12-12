import { test } from 'node:test';
import assert from 'node:assert/strict';
import { WorkspaceModel, AUTOSAVE_MS, REFRESH_MS, MAX_TERMINALS, INSTRUCTIONS } from '../src/workspace/model.js';
import { ZOOMS, DEFAULT_ZOOM, DEFAULT_SHARE, MIN_SHARE, MAX_SHARE, MIN_SIDE, MAX_SIDE, MIN_TODO, MAX_TODO, DEFAULT_TODO } from '../src/workspace/sizes.js';
import { FakeWorkspaceServer, versionOf } from './fake-workspace-server.js';

// A clock the test moves, so a second of idle is no real second.
function clock() {
  let now = 0; let next = 1; const timers = new Map();
  return {
    set(fn, ms) { const id = next++; timers.set(id, { at: now + ms, fn }); return id; },
    clear(id) { timers.delete(id); },
    async advance(ms) {
      await settle(); // what was just done may have scheduled a timer
      const until = now + ms;
      for (;;) {
        const due = [...timers].filter(([, t]) => t.at <= until).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]); now = due[1].at; due[1].fn();
        await settle();
      }
      now = until;
      await settle();
    },
    now: () => 1000 + now,
  };
}
const settle = async () => { for (let i = 0; i < 5; i += 1) { await new Promise(resolve => setImmediate(resolve)); await new Promise(resolve => setTimeout(resolve, 1)); } };

function setup(options = {}) {
  const server = new FakeWorkspaceServer(options.server ?? { files: { 'Makefile': 'all:\n', 'src/list.cpp': 'int a;\n', 'src/main.cpp': 'int main(){}\n', 'notes.txt': 'hi\n' } });
  const time = clock();
  const notes = [];
  const model = new WorkspaceModel({
    transport: { request: (type, fields) => server.request(type, fields), input: async (term, data) => server.input(term, data), reconnect: async () => {} },
    notify: note => notes.push(note), scheduler: time, now: time.now,
  });
  server.onMessage = message => model.handleMessage(message);
  server.onOutput = (term, data) => model.output(term, data);
  const view = { connection: 'connected', generation: 1, terminal: options.terminal ?? true, can_run: true, can_check: true };
  return { server, model, time, notes, view,
    async connect() { model.setView(this.view); await model.syncing; await settle(); },
    async drop() { this.view = { ...this.view, connection: 'reconnecting' }; server.online = false; model.setView(this.view); },
    async back() { server.online = true; this.view = { ...this.view, connection: 'connected', generation: this.view.generation + 1 }; model.setView(this.view); await model.syncing; await settle(); } };
}
// An editor for a file: the text is the editor's, the model is told when it changes.
function editor(model, path, text) {
  const e = { value: text, text() { return this.value; }, replace(next) { this.value = next; }, type(next) { this.value = next; model.edited(path); } };
  model.registerBuffer(path, e);
  return e;
}
async function open(h, path) {
  await h.model.openFile(path);
  return editor(h.model, path, h.model.tab(path).savedText);
}

test('connecting lists the root and opens nothing', async () => {
  const h = setup();
  await h.connect();
  assert.deepEqual(h.model.folders.get('').entries.map(e => `${e.kind}:${e.name}`), ['dir:src', 'file:Makefile', 'file:notes.txt']);
  assert.deepEqual(h.model.tabs, []);
  assert.equal(h.model.readOnly, false);
});

test('opening a file reads it, and opening it again only selects it', async () => {
  const h = setup();
  await h.connect();
  await h.model.openFile('notes.txt');
  assert.equal(h.model.tab('notes.txt').state, 'ready');
  assert.equal(h.model.tab('notes.txt').savedText, 'hi\n');
  await h.model.openFile('Makefile');
  await h.model.openFile('notes.txt');
  assert.equal(h.model.tabs.length, 2);
  assert.equal(h.model.activePath, 'notes.txt');
  assert.equal(h.server.requests.filter(r => r.type === 'fs.read' && r.path === 'notes.txt').length, 1);
});

test('files that are not text or too big are said so, not shown', async () => {
  const h = setup({ server: { files: { 'a.bin': 'x\0y', 'big.txt': 'x'.repeat((1 << 20) + 1) } } });
  await h.connect();
  await h.model.openFile('a.bin');
  await h.model.openFile('big.txt');
  assert.equal(h.model.tab('a.bin').state, 'binary');
  assert.equal(h.model.tab('big.txt').state, 'toolarge');
  assert.match(h.model.tab('big.txt').message, /1 MiB/);
});

test('a picture that is not text opens as a picture unread, and each change of its file is counted for its view to read it again', async () => {
  const png = Uint8Array.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1]);
  const h = setup({ server: { files: { 'out/salida.png': png, 'notes.txt': 'hi\n' } } });
  await h.connect();
  await h.model.openFile('out/salida.png');
  const tab = h.model.tab('out/salida.png');
  assert.equal(tab.state, 'picture');
  assert.equal(h.model.snapshot().tabs[0].state, 'picture');
  const first = tab.change;
  h.server.externalWrite('out/salida.png', Uint8Array.from([...png, 2]));
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(tab.change, first + 1, 'a program saved it again');
  h.server.externalDelete('out/salida.png');
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(tab.change, first + 2, 'deleted: its view says so');
  await h.drop();
  await h.back();
  assert.equal(tab.change, first + 3, 'the connection is back: what changed meanwhile is read again');
  assert.equal(await h.model.save('out/salida.png'), true, 'nothing to save');
  assert.equal(await h.model.closeTab('out/salida.png'), true);
  assert.deepEqual(h.server.requests.filter(request => request.path === 'out/salida.png').map(request => request.type), [], 'the model never reads it');
});

test('a PPM written as text opens as text; in bytes it is a picture, and a program that writes it as text again shows that text', async () => {
  const p6 = (...pixel) => Uint8Array.from([...Buffer.from('P6 1 1 255\n'), ...pixel]);
  const h = setup({ server: { files: { 'p3.ppm': 'P3 1 1 255\n255 0 0\n', 'p6.ppm': p6(255, 0, 0) } } });
  await h.connect();
  const e = await open(h, 'p3.ppm');
  const tab = h.model.tab('p3.ppm');
  assert.equal(tab.state, 'ready');
  await h.model.openFile('p6.ppm');
  assert.equal(h.model.tab('p6.ppm').state, 'picture');
  h.server.externalWrite('p3.ppm', p6(0, 0, 255));
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(tab.state, 'picture');
  const change = tab.change;
  h.server.externalWrite('p3.ppm', p6(0, 255, 0));
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(tab.change, change + 1);
  h.server.externalWrite('p3.ppm', 'P3 1 1 255\n0 0 255\n');
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(tab.state, 'ready');
  assert.equal(e.value, 'P3 1 1 255\n0 0 255\n', 'the editor shows the text the file has now');
  assert.equal(tab.dirty, false);
});

test('an edit is saved after one second of idle, and typing keeps postponing it', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('hi there\n');
  assert.equal(h.model.tab('notes.txt').dirty, true);
  await h.time.advance(AUTOSAVE_MS - 100);
  e.type('hi there!\n');
  await h.time.advance(AUTOSAVE_MS - 100);
  assert.equal(h.server.files.get('notes.txt'), 'hi\n', 'still waiting: the student is typing');
  await h.time.advance(200);
  assert.equal(h.server.files.get('notes.txt'), 'hi there!\n');
  assert.equal(h.model.tab('notes.txt').dirty, false);
  assert.ok(h.model.lastSave);
});

test('switching tabs saves the file left behind at once', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  await h.model.openFile('Makefile');
  h.model.activate('notes.txt');
  e.type('changed\n');
  h.model.activate('Makefile');
  await settle();
  assert.equal(h.server.files.get('notes.txt'), 'changed\n');
});

test('typing while a write is on its way is not lost, and is written next', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  h.server.delay = 5;
  e.type('one\n');
  const first = h.model.save('notes.txt');
  e.type('one two\n');
  await first;
  h.server.delay = 0;
  await h.time.advance(AUTOSAVE_MS + 50);
  assert.equal(h.server.files.get('notes.txt'), 'one two\n');
  assert.equal(h.model.tab('notes.txt').dirty, false);
});

test('a file changed in the terminal while it is open and untouched is reloaded in place', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  h.server.externalWrite('notes.txt', 'from the terminal\n');
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(e.value, 'from the terminal\n');
  assert.equal(h.model.tab('notes.txt').dirty, false);
  assert.equal(h.model.tab('notes.txt').conflict, null);
});

test('a file changed in the terminal while it has unsaved edits asks, and Reload takes theirs', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('mine\n');
  h.server.externalWrite('notes.txt', 'theirs\n');
  await h.time.advance(REFRESH_MS + 10);
  const tab = h.model.tab('notes.txt');
  assert.deepEqual(tab.conflict, { version: versionOf('theirs\n'), content: 'theirs\n' });
  assert.equal(e.value, 'mine\n', 'the edits are not touched while the question is open');
  await h.time.advance(AUTOSAVE_MS * 3);
  assert.equal(h.server.files.get('notes.txt'), 'theirs\n', 'nothing is written over the file while it waits');
  await h.model.resolveConflict('notes.txt', 'reload');
  assert.equal(e.value, 'theirs\n');
  assert.equal(tab.dirty, false);
  assert.equal(tab.conflict, null);
});

test('Keep yours writes the student\'s text over the file', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('mine\n');
  h.server.externalWrite('notes.txt', 'theirs\n');
  await h.time.advance(REFRESH_MS + 10);
  await h.model.resolveConflict('notes.txt', 'keep');
  assert.equal(h.server.files.get('notes.txt'), 'mine\n');
  assert.equal(h.model.tab('notes.txt').dirty, false);
  assert.equal(h.model.tab('notes.txt').conflict, null);
});

test('a write refused as a conflict is read back, and the same text is no conflict', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('same\n');
  h.server.files.set('notes.txt', 'same\n'); // the terminal wrote the very same text, without an event the model has seen
  await h.model.save('notes.txt');
  assert.equal(h.model.tab('notes.txt').dirty, false);
  assert.equal(h.model.tab('notes.txt').conflict, null);
  assert.equal(h.model.tab('notes.txt').version, versionOf('same\n'));
});

test('an answer lost on the way is not a conflict when the write was made', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('lost reply\n');
  h.server.loseNextReply = true;
  assert.equal(await h.model.save('notes.txt'), false);
  assert.equal(h.server.files.get('notes.txt'), 'lost reply\n');
  assert.equal(h.model.tab('notes.txt').dirty, true, 'the model cannot know, so it keeps the edit');
  assert.equal(await h.model.save('notes.txt'), true);
  assert.equal(h.model.tab('notes.txt').dirty, false);
  assert.equal(h.model.tab('notes.txt').conflict, null);
});

test('edits made while the connection is down are written after it comes back, through the conflict check', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('before the drop\n');
  await h.drop();
  assert.equal(h.model.readOnly, true);
  await h.time.advance(AUTOSAVE_MS * 5);
  assert.equal(h.server.files.get('notes.txt'), 'hi\n');
  assert.equal(h.model.tab('notes.txt').dirty, true, 'the edit waits in memory');
  await h.back();
  assert.equal(h.server.files.get('notes.txt'), 'before the drop\n');
  assert.equal(h.model.tab('notes.txt').dirty, false);
});

test('edits made before a drop that changed in the terminal meanwhile are not written over it', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('mine\n');
  await h.drop();
  h.server.files.set('notes.txt', 'theirs\n');
  await h.back();
  assert.equal(h.server.files.get('notes.txt'), 'theirs\n');
  assert.equal(h.model.tab('notes.txt').conflict?.content, 'theirs\n');
  assert.equal(e.value, 'mine\n');
});

test('a disk that is full keeps the edit and says so once', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  h.server.diskFull = true;
  e.type('too much\n');
  await h.time.advance(AUTOSAVE_MS + 10);
  assert.equal(h.model.tab('notes.txt').dirty, true);
  assert.equal(e.value, 'too much\n');
  assert.ok(h.notes.some(n => n.key === 'disk-full' && n.kind === 'error'));
  h.server.diskFull = false;
  assert.equal(await h.model.save('notes.txt'), true);
});

test('a file deleted in the terminal keeps its edits and can be put back by saving', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('precious\n');
  h.server.externalDelete('notes.txt');
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(h.model.tab('notes.txt').missing, true);
  assert.equal(await h.model.save('notes.txt'), true);
  assert.equal(h.server.files.get('notes.txt'), 'precious\n');
  assert.equal(h.model.tab('notes.txt').missing, false);
});

test('files created and deleted in the terminal appear in the tree within the refresh delay', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  h.server.externalWrite('src/new.cpp', 'x');
  h.server.externalWrite('fresh.txt', 'x');
  await h.time.advance(REFRESH_MS + 10);
  assert.ok(h.model.folders.get('').entries.some(e => e.name === 'fresh.txt'));
  assert.ok(h.model.folders.get('src').entries.some(e => e.name === 'new.cpp'));
  h.server.externalDelete('src/new.cpp');
  await h.time.advance(REFRESH_MS + 10);
  assert.ok(!h.model.folders.get('src').entries.some(e => e.name === 'new.cpp'));
});

test('a build that writes many files is one listing', async () => {
  const h = setup();
  await h.connect();
  const before = h.server.requests.filter(r => r.type === 'fs.list').length;
  for (let i = 0; i < 40; i += 1) h.server.externalWrite(`o${i}.o`, 'x');
  await h.time.advance(REFRESH_MS + 10);
  assert.equal(h.server.requests.filter(r => r.type === 'fs.list').length - before, 1);
});

test('an overflow refreshes loaded folders and every open file, not unopened folders or files', async () => {
  const h = setup({ server: { files: { 'notes.txt': 'old\n', 'src/plot.png': Uint8Array.of(0x89), 'unopened/notes.txt': 'untouched\n' } } });
  await h.connect();
  await h.model.toggleFolder('src');
  await h.model.toggleFolder('src'); // Collapsing does not discard the loaded listing.
  const notes = await open(h, 'notes.txt');
  await h.model.openFile('src/plot.png');
  const picture = h.model.tab('src/plot.png');
  const change = picture.change;
  const before = h.server.requests.length;
  // The watcher lost the individual events, so only an overflow reaches the model.
  h.server.put('src/new.cpp', 'new\n');
  h.server.put('notes.txt', 'updated\n');
  h.server.emit('overflow');
  await h.time.advance(REFRESH_MS);
  assert.deepEqual(h.server.requests.slice(before), [
    { type: 'fs.list', path: '' }, { type: 'fs.list', path: 'src' }, { type: 'fs.read', path: 'notes.txt' },
  ]);
  assert.ok(h.model.folders.get('src').entries.some(entry => entry.name === 'new.cpp'));
  assert.equal(notes.value, 'updated\n');
  assert.equal(picture.change, change + 1);
});

for (const kind of ['rename', 'delete']) {
  test(`an external directory ${kind} refreshes the affected descendants without dropping an edit`, async () => {
    const h = setup({ server: { files: {
      'left/code/sub/main.cpp': 'saved\n', 'left/code/sub/lib.cpp': 'library\n', 'left/code-old/main.cpp': 'neighbor\n', 'right/readme.txt': 'right\n',
    } } });
    await h.connect();
    await h.model.toggleFolder('left');
    await h.model.toggleFolder('right');
    const neighbor = await open(h, 'left/code-old/main.cpp');
    await open(h, 'left/code/sub/lib.cpp');
    const path = 'left/code/sub/main.cpp';
    const edited = await open(h, path);
    edited.type('unsaved\n');
    // Ask the fixture to make the change directly, bypassing the model's rename/delete actions.
    const reply = kind === 'rename'
      ? await h.server.request('fs.rename', { path: 'left/code', to: 'right/moved' })
      : await h.server.request('fs.delete', { path: 'left/code' });
    assert.equal(reply.ok, true);
    const before = h.server.requests.length;
    await h.time.advance(REFRESH_MS);
    assert.deepEqual(h.server.requests.slice(before), [
      ...(kind === 'rename' ? [{ type: 'fs.list', path: 'right' }] : []), { type: 'fs.list', path: 'left' },
      { type: 'fs.read', path: 'left/code/sub/lib.cpp' }, { type: 'fs.read', path },
    ]);
    assert.ok(!h.model.folders.get('left').entries.some(entry => entry.name === 'code'));
    assert.equal(h.model.tab('left/code/sub/lib.cpp').missing, true);
    assert.equal(h.model.activePath, path);
    assert.equal(h.model.tab(path).missing, true);
    assert.equal(h.model.tab(path).dirty, true);
    assert.equal(edited.value, 'unsaved\n');
    assert.equal(neighbor.value, 'neighbor\n');
    if (kind === 'rename') assert.equal(h.server.files.get('right/moved/sub/main.cpp'), 'saved\n');
  });
}

test('a mixed event burst notifies listeners immediately but refreshes once from the first event', async () => {
  const h = setup({ server: { files: { 'notes.txt': 'old\n', 'late/old.cpp': 'old\n', 'unopened/old.cpp': 'old\n' } } });
  await h.connect();
  const notes = await open(h, 'notes.txt');
  const seen = [];
  h.model.onFileEvent(({ kind, path }) => { seen.push(['first', kind, path]); throw new Error('a view failed'); });
  h.model.onFileEvent(({ kind, path }) => seen.push(['second', kind, path]));
  const start = h.server.requests.length;
  h.server.externalWrite('notes.txt', 'first\n');
  await h.time.advance(REFRESH_MS - 1);
  h.server.externalWrite('late/new.cpp', 'new\n');
  h.server.externalDelete('unopened/old.cpp');
  h.server.externalWrite('notes.txt', 'latest\n');
  await h.time.advance(0);
  const events = [['modify', 'notes.txt'], ['create', 'late/new.cpp'], ['delete', 'unopened/old.cpp'], ['modify', 'notes.txt']];
  assert.deepEqual(seen, events.flatMap(event => [['first', ...event], ['second', ...event]]));
  assert.deepEqual(h.server.requests.slice(start), []);
  assert.equal(notes.value, 'old\n');

  // This folder was not loaded at the event, but is loaded by the time the queued refresh runs.
  await h.model.toggleFolder('late');
  const before = h.server.requests.length;
  await h.time.advance(1);
  assert.deepEqual(h.server.requests.slice(before), [
    { type: 'fs.list', path: '' }, { type: 'fs.list', path: 'late' }, { type: 'fs.read', path: 'notes.txt' },
  ]);
  assert.equal(notes.value, 'latest\n');
  await h.time.advance(REFRESH_MS);
  assert.equal(h.server.requests.length, before + 3);
});

test('creating a file or a folder opens it or shows it, and a name that is taken is refused in words', async () => {
  const h = setup();
  await h.connect();
  assert.equal(await h.model.createFile('src', 'util.cpp'), '');
  assert.equal(h.model.activePath, 'src/util.cpp');
  assert.ok(h.model.folders.get('src').entries.some(e => e.name === 'util.cpp'));
  assert.equal(await h.model.createFolder('', 'tests'), '');
  assert.ok(h.model.folders.get('').entries.some(e => e.name === 'tests' && e.kind === 'dir'));
  assert.match(await h.model.createFile('src', 'util.cpp'), /already exists/);
  assert.match(await h.model.createFile('nowhere', 'a.c'), /not there/);
});

test('renaming a file or a folder moves the tabs under it, and their unsaved text goes with them', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  const e = await open(h, 'src/list.cpp');
  e.type('edited\n');
  assert.equal(await h.model.rename('src', 'source'), '');
  assert.equal(h.model.tab('source/list.cpp')?.state, 'ready');
  assert.equal(h.model.activePath, 'source/list.cpp');
  assert.equal(h.server.files.get('source/list.cpp'), 'edited\n', 'the edit was saved before the move');
  assert.ok(h.model.folders.get('').entries.some(x => x.name === 'source'));
  assert.ok(!h.model.folders.get('').entries.some(x => x.name === 'src'));
  e.value = 'edited again\n'; h.model.edited('source/list.cpp');
  await h.model.save('source/list.cpp');
  assert.equal(h.server.files.get('source/list.cpp'), 'edited again\n');
  assert.match(await h.model.rename('source/list.cpp', 'main.cpp'), /already exists/);
});

test('deleting closes the tabs under it and leaves the rest', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  await open(h, 'src/list.cpp');
  await open(h, 'notes.txt');
  assert.equal(await h.model.remove('src'), '');
  assert.deepEqual(h.model.tabs.map(t => t.path), ['notes.txt']);
  assert.equal(h.model.activePath, 'notes.txt');
  assert.ok(!h.model.folders.get('').entries.some(e => e.name === 'src'));
  assert.ok(!h.server.files.has('src/list.cpp'));
});

test('closing a tab saves it first, and a tab that cannot be saved stays', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('kept\n');
  assert.equal(await h.model.closeTab('notes.txt'), true);
  assert.equal(h.server.files.get('notes.txt'), 'kept\n');
  const f = await open(h, 'Makefile');
  f.type('all:\n\techo\n');
  h.server.diskFull = true;
  assert.equal(await h.model.closeTab('Makefile'), false);
  assert.ok(h.model.tab('Makefile'));
});

test('closing several tabs saves each first, keeps the ones that cannot be saved, and says so once', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  const notes = await open(h, 'notes.txt');
  await open(h, 'src/list.cpp');
  const make = await open(h, 'Makefile');
  notes.type('saved on the way out\n');
  assert.equal(await h.model.closeTabs(['notes.txt', 'src/list.cpp']), 2);
  assert.equal(h.server.files.get('notes.txt'), 'saved on the way out\n');
  assert.deepEqual(h.model.tabs.map(t => t.path), ['Makefile']);
  assert.equal(h.model.activePath, 'Makefile');
  assert.equal(h.notes.length, 0);
  // Two that cannot be saved stay open with their edits, and one notice tells of both.
  const main = await open(h, 'src/main.cpp');
  make.type('all:\n\techo\n');
  main.type('int main() { return 1; }\n');
  h.server.diskFull = true;
  assert.equal(await h.model.closeTabs(['Makefile', 'src/main.cpp']), 0);
  assert.deepEqual(h.model.tabs.map(t => [t.path, t.dirty]), [['Makefile', true], ['src/main.cpp', true]]);
  // (The saves tell why they failed, as any save does; the closing adds one notice, not one a file.)
  assert.deepEqual(h.notes.filter(n => n.key === 'close-unsaved').map(n => n.text), ['2 files have changes that could not be saved yet, so they stay open.']);
  // Closing all: the active tab goes too, and nothing is in front.
  h.server.diskFull = false;
  assert.equal(await h.model.closeTabs(h.model.tabs.map(t => t.path)), 2);
  assert.deepEqual(h.model.tabs, []);
  assert.equal(h.model.activePath, null);
});

const panes = h => h.model.panes.map(pane => ({ items: pane.items, active: pane.active }));

test('a file opened on the other side makes a second pane, and a file opened from the tree goes to the pane last used', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  await open(h, 'notes.txt');
  await h.model.openFile('Makefile', { side: true });
  assert.deepEqual(panes(h), [{ items: ['notes.txt'], active: 'notes.txt' }, { items: ['Makefile'], active: 'Makefile' }]);
  assert.equal(h.model.activePane, 1);
  assert.equal(h.model.activePath, 'Makefile');
  // The right pane was used last: the next file goes there, after the tab in front.
  await h.model.openFile('src/list.cpp');
  assert.deepEqual(panes(h)[1], { items: ['Makefile', 'src/list.cpp'], active: 'src/list.cpp' });
  // Working in the left pane again sends the next file there.
  h.model.usePane(0);
  await h.model.openFile('src/main.cpp');
  assert.deepEqual(panes(h)[0], { items: ['notes.txt', 'src/main.cpp'], active: 'src/main.cpp' });
  // A file open already comes to the front where it is, and opened on the other side it moves there.
  await h.model.openFile('Makefile');
  assert.equal(h.model.activePane, 1);
  await h.model.openFile('Makefile', { side: true });
  assert.deepEqual(panes(h), [{ items: ['notes.txt', 'src/main.cpp', 'Makefile'], active: 'Makefile' }, { items: ['src/list.cpp'], active: 'src/list.cpp' }]);
  assert.equal(h.model.activePane, 0);
  const snap = h.model.snapshot();
  assert.deepEqual(snap.panes.map(pane => pane.items.length), [3, 1]);
  assert.equal(snap.activePath, 'Makefile');
});

test('a tab moved to the other pane keeps its edits, and a pane left with nothing goes', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  await open(h, 'Makefile');
  // One pane with one tab has nowhere to send it.
  assert.equal(h.model.canMove('Makefile'), true);
  e.type('edited before the move\n');
  h.model.moveTab('notes.txt');
  assert.deepEqual(panes(h), [{ items: ['Makefile'], active: 'Makefile' }, { items: ['notes.txt'], active: 'notes.txt' }]);
  assert.equal(h.model.tab('notes.txt').dirty, true);
  await h.time.advance(1000);
  assert.equal(h.server.files.get('notes.txt'), 'edited before the move\n');
  // The last tab of the left pane goes right: the left pane goes, and the right one is the only one.
  h.model.moveTab('Makefile');
  assert.deepEqual(panes(h), [{ items: ['notes.txt', 'Makefile'], active: 'Makefile' }]);
  assert.equal(h.model.activePane, 0);
  assert.equal(h.model.panes[0].id, 2);
  h.model.moveTab('Makefile');
  assert.equal(h.model.panes.length, 2);
  await h.model.closeTab('notes.txt');
  assert.deepEqual(panes(h), [{ items: ['Makefile'], active: 'Makefile' }]);
  assert.equal(h.model.canMove('Makefile'), false);
  h.model.moveTab('Makefile');
  assert.deepEqual(panes(h), [{ items: ['Makefile'], active: 'Makefile' }]);
});

test('closing a tab brings the next one of its pane to the front, and a rename follows the files in both panes', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  await open(h, 'src/list.cpp');
  await open(h, 'src/main.cpp');
  await open(h, 'notes.txt');
  h.model.activate('src/list.cpp');
  await h.model.closeTab('src/list.cpp');
  assert.deepEqual(panes(h), [{ items: ['src/main.cpp', 'notes.txt'], active: 'src/main.cpp' }]);
  h.model.moveTab('notes.txt');
  assert.equal(await h.model.rename('src', 'source'), '');
  assert.deepEqual(panes(h), [{ items: ['source/main.cpp'], active: 'source/main.cpp' }, { items: ['notes.txt'], active: 'notes.txt' }]);
  // Deleting the folder closes its tab, and the pane it leaves empty.
  assert.equal(await h.model.remove('source'), '');
  assert.deepEqual(panes(h), [{ items: ['notes.txt'], active: 'notes.txt' }]);
  assert.equal(h.model.activePath, 'notes.txt');
});

test('the next and the previous tab of the pane last used, and the share of the width between the panes', async () => {
  const h = setup();
  await h.connect();
  await open(h, 'notes.txt');
  await open(h, 'Makefile');
  h.model.cycleTab(1);
  assert.equal(h.model.activePath, 'notes.txt');
  h.model.cycleTab(-1);
  assert.equal(h.model.activePath, 'Makefile');
  h.model.setPaneShare(0.95);
  assert.equal(h.model.paneShare, 0.8);
  h.model.setPaneShare(0.1);
  assert.equal(h.model.paneShare, 0.2);
  h.model.setPaneShare(Number.NaN);
  assert.equal(h.model.paneShare, 0.5);
});

test('Run saves every file first, so the program is the one on the screen', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'src/list.cpp');
  e.type('int a; // DONE\n');
  await h.model.run('check');
  assert.equal(h.server.files.get('src/list.cpp'), 'int a; // DONE\n');
  const check = h.model.terminals.at(-1);
  assert.equal(check.kind, 'check');
  assert.equal(h.model.activeTerm, check.term);
  const order = h.server.requests.map(r => r.type);
  assert.ok(order.indexOf('fs.write') < order.indexOf('run.start'));
  await settle();
  assert.equal(h.model.terminal(check.term).exitCode, 0);
});

test('Run does not start while a file has an unresolved conflict', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('mine\n');
  h.server.externalWrite('notes.txt', 'theirs\n');
  await h.time.advance(REFRESH_MS + 10);
  await h.model.run('run');
  assert.equal(h.server.requests.filter(r => r.type === 'run.start').length, 0);
  assert.ok(h.notes.some(n => n.key === 'run-unsaved'));
});

test('a new Run takes the place of the last one, so the tabs do not pile up', async () => {
  const h = setup();
  await h.connect();
  await h.model.run('run'); await settle();
  await h.model.run('run'); await settle();
  await h.model.run('run'); await settle();
  assert.equal(h.model.terminals.filter(t => t.kind === 'run').length, 1);
});

test('terminal output that comes before its view is kept for it, in order', async () => {
  const h = setup();
  await h.connect();
  await h.model.run('run');
  await settle();
  const term = h.model.activeTerm;
  const seen = [];
  h.model.registerSink(term, { write: bytes => seen.push(new TextDecoder().decode(bytes)), reset() {} });
  assert.match(seen.join(''), /list: 3 2 1/);
  h.model.output(term, new TextEncoder().encode('more'));
  assert.equal(seen.at(-1), 'more');
});

test('a shell takes keystrokes and shows what the terminal changed in the tree', async () => {
  const h = setup();
  await h.connect();
  await h.model.openTerminal();
  const term = h.model.activeTerm;
  const seen = [];
  h.model.registerSink(term, { write: bytes => seen.push(new TextDecoder().decode(bytes)), reset() {} });
  await settle();
  h.model.type(term, 'touch made.txt\r');
  await h.time.advance(REFRESH_MS + 10);
  assert.ok(h.model.folders.get('').entries.some(e => e.name === 'made.txt'));
  assert.match(seen.join(''), /touch made\.txt/);
});

test('at most four terminals, and a terminal that is not allowed is not opened', async () => {
  const h = setup();
  await h.connect();
  for (let i = 0; i < MAX_TERMINALS + 2; i += 1) await h.model.openTerminal();
  assert.equal(h.model.terminals.length, MAX_TERMINALS);
  assert.deepEqual(h.model.terminals.map(t => t.title), ['Terminal 1', 'Terminal 2', 'Terminal 3', 'Terminal 4']);
  assert.ok(h.notes.some(n => n.key === 'terminal-limit'));
  await h.model.closeTerminal(h.model.terminals[1].term);
  await h.model.openTerminal();
  assert.deepEqual(h.model.terminals.map(t => t.title).sort(), ['Terminal 1', 'Terminal 2', 'Terminal 3', 'Terminal 4']);
  const g = setup({ terminal: false, server: { files: {}, terminal: false } });
  await g.connect();
  await g.model.openTerminal();
  assert.equal(g.model.terminals.length, 0);
  g.model.terminals.push({ term: 9, exited: false });
  g.model.type(9, 'ls\r');
  assert.equal(g.server.requests.filter(r => r.type === 'pty.open').length, 0);
});

test('after a reconnect the terminals are found again and attached, and the ones that are gone are dropped', async () => {
  const h = setup();
  await h.connect();
  await h.model.openTerminal();
  await h.model.openTerminal();
  const [a, b] = h.model.terminals.map(t => t.term);
  await h.drop();
  h.server.terminals.delete(b); // closed while we were away
  const resets = [];
  h.model.registerSink(a, { write() {}, reset: () => resets.push(a) });
  await h.back();
  assert.deepEqual(h.model.terminals.map(t => t.term), [a]);
  assert.deepEqual(resets, [a]);
  assert.ok(h.server.requests.some(r => r.type === 'pty.attach' && r.term === a));
});

test('a restarted workspace closes the terminals and says the files are safe', async () => {
  const h = setup();
  await h.connect();
  await h.model.openTerminal();
  h.model.handleMessage({ type: 'ws.agent_restarted' });
  assert.deepEqual(h.model.terminals, []);
  assert.equal(h.model.activeTerm, null);
  assert.ok(h.notes.some(n => n.key === 'agent-restarted' && /files are safe/.test(n.text)));
});

test('a TODO tick is shown at once and put back if the server does not take it', async () => {
  const h = setup();
  await h.connect();
  h.model.setTodoState({ t1: false });
  await h.model.setTodo('t1', true);
  assert.equal(h.model.todo.t1, true);
  assert.equal(h.server.todo.t1, true);
  h.server.failNext = { type: 'todo.set', code: 'INTERNAL' };
  await h.model.setTodo('t2', true);
  assert.equal(h.model.todo.t2, false);
  assert.ok(h.notes.some(n => n.key === 'todo'));
});

test('Submit saves first and records the time and the snapshot', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('final\n');
  assert.equal(await h.model.submit(), true);
  assert.equal(h.server.submits.at(-1).get('notes.txt'), 'final\n');
  assert.equal(h.model.lastSubmit.snapshot, 1);
  const g = setup();
  await g.connect();
  await g.drop();
  assert.equal(await g.model.submit(), false);
});

test('a student can keep working through a drop that lasts: edits stay, and nothing is lost over several reconnects', async () => {
  const h = setup();
  await h.connect();
  const e = await open(h, 'notes.txt');
  e.type('1\n');
  await h.drop(); await h.back();
  e.type('2\n');
  await h.drop(); await h.drop();
  assert.equal(h.model.tab('notes.txt').dirty, true);
  await h.back();
  assert.equal(h.server.files.get('notes.txt'), '2\n');
});

test('a workspace that is still starting is asked again, and the tree fills in when it is ready', async () => {
  const h = setup();
  let starting = 2;
  const request = h.server.request.bind(h.server);
  h.server.request = async (type, fields) => (starting > 0 && type === 'fs.list' && starting-- ? { type, ok: false, code: 'UNAVAILABLE', message: 'the workspace is not ready' } : request(type, fields));
  await h.connect();
  assert.equal(h.model.folders.get('').loaded, false);
  assert.match(h.model.folders.get('').error, /starting/);
  await h.time.advance(1000);
  assert.equal(h.model.folders.get('').loaded, false, 'still starting once more');
  await h.time.advance(1000);
  assert.equal(h.model.folders.get('').loaded, true);
  assert.equal(h.model.folders.get('').error, '');
  assert.ok(h.model.folders.get('').entries.length > 0);
});

test('a file that cannot be opened yet is opened when the workspace is ready', async () => {
  const h = setup();
  await h.connect();
  let starting = 1;
  const request = h.server.request.bind(h.server);
  h.server.request = async (type, fields) => (starting > 0 && type === 'fs.read' && starting-- ? { type, ok: false, code: 'UNAVAILABLE', message: 'x' } : request(type, fields));
  await h.model.openFile('notes.txt');
  assert.equal(h.model.tab('notes.txt').state, 'loading');
  await h.time.advance(1000);
  assert.equal(h.model.tab('notes.txt').state, 'ready');
  assert.equal(h.model.tab('notes.txt').savedText, 'hi\n');
});

test('the size the student gives the terminals is kept by the model, between its steps, whatever terminals are opened and closed', async () => {
  const h = setup();
  await h.connect();
  const start = h.model.snapshot();
  assert.equal(start.terminalZoom, DEFAULT_ZOOM);
  assert.equal(start.terminalShare, DEFAULT_SHARE);

  // Steps of the text size stop at the ends of the scale, and 0 is back to the start.
  h.model.zoomTerminal(1); h.model.zoomTerminal(1);
  assert.equal(h.model.snapshot().terminalZoom, DEFAULT_ZOOM + 2);
  for (let i = 0; i < 20; i += 1) h.model.zoomTerminal(1);
  assert.equal(h.model.snapshot().terminalZoom, ZOOMS.length - 1);
  for (let i = 0; i < 20; i += 1) h.model.zoomTerminal(-1);
  assert.equal(h.model.snapshot().terminalZoom, 0);
  h.model.zoomTerminal(0);
  assert.equal(h.model.snapshot().terminalZoom, DEFAULT_ZOOM);

  // A terminal opened, closed and opened again does not change it (the views come and go; the model stays).
  h.model.zoomTerminal(2);
  await h.model.openTerminal();
  await settle();
  const term = h.model.snapshot().activeTerm;
  assert.notEqual(term, null);
  h.model.closeTerminal(term);
  await settle();
  await h.model.openTerminal();
  await settle();
  assert.equal(h.model.snapshot().terminalZoom, DEFAULT_ZOOM + 2);

  // The share of the room is kept between its limits, and a share that is not a number is the usual one.
  h.model.setTerminalShare(0.5);
  assert.equal(h.model.snapshot().terminalShare, 0.5);
  h.model.setTerminalShare(5);
  assert.equal(h.model.snapshot().terminalShare, MAX_SHARE);
  h.model.setTerminalShare(-1);
  assert.equal(h.model.snapshot().terminalShare, MIN_SHARE);
  h.model.setTerminalShare(NaN);
  assert.equal(h.model.snapshot().terminalShare, DEFAULT_SHARE);

  // A change that is no change does not say the snapshot changed (a drag sends the same share many times).
  let changes = 0;
  const before = h.model.revision;
  h.model.setTerminalShare(DEFAULT_SHARE);
  h.model.zoomTerminal(0); h.model.zoomTerminal(0);
  changes = h.model.revision - before;
  assert.equal(changes, 1, 'the zoom back to the start was the only change');
});

test('the left column keeps the width the student gives it, and the TODO list the most of its height', async () => {
  const h = setup();
  await h.connect();
  const start = h.model.snapshot();
  assert.equal(start.sideShare, null, 'the usual width until the student changes it');
  assert.equal(start.todoShare, DEFAULT_TODO);

  // A share of the width is kept between its limits, and a share that is not a number is the usual width again.
  h.model.setSideShare(0.3);
  assert.equal(h.model.snapshot().sideShare, 0.3);
  h.model.setSideShare(2);
  assert.equal(h.model.snapshot().sideShare, MAX_SIDE);
  h.model.setSideShare(0);
  assert.equal(h.model.snapshot().sideShare, MIN_SIDE);
  h.model.setSideShare(null);
  assert.equal(h.model.snapshot().sideShare, null);

  // The TODO list's share of the column's height.
  h.model.setTodoShare(0.7);
  assert.equal(h.model.snapshot().todoShare, 0.7);
  h.model.setTodoShare(1);
  assert.equal(h.model.snapshot().todoShare, MAX_TODO);
  h.model.setTodoShare(-1);
  assert.equal(h.model.snapshot().todoShare, MIN_TODO);
  h.model.setTodoShare(NaN);
  assert.equal(h.model.snapshot().todoShare, DEFAULT_TODO);

  // A drag sends the same share many times: only a change says the snapshot changed.
  const before = h.model.revision;
  h.model.setTodoShare(DEFAULT_TODO);
  h.model.setSideShare(0.3);
  assert.equal(h.model.revision - before, 1);
  h.model.setSideShare(0.3);
  assert.equal(h.model.revision - before, 1, 'the same shares again are no change');
});

test('the instructions are a tab: a file opened from the tree never covers them, and they close and open again', async () => {
  const h = setup();
  await h.connect();
  await h.model.toggleFolder('src');
  h.model.openInstructions();
  assert.deepEqual(panes(h), [{ items: [INSTRUCTIONS], active: INSTRUCTIONS }]);
  // The first file goes beside them, and so does the next while they are in front of the pane last used.
  await h.model.openFile('src/main.cpp');
  assert.deepEqual(panes(h), [{ items: [INSTRUCTIONS], active: INSTRUCTIONS }, { items: ['src/main.cpp'], active: 'src/main.cpp' }]);
  h.model.activate(INSTRUCTIONS);
  await h.model.openFile('notes.txt');
  assert.deepEqual(panes(h)[1], { items: ['src/main.cpp', 'notes.txt'], active: 'notes.txt' });
  // With a file in front of the left pane, a file goes there.
  h.model.moveTab('notes.txt');
  assert.deepEqual(panes(h)[0], { items: [INSTRUCTIONS, 'notes.txt'], active: 'notes.txt' });
  await h.model.openFile('Makefile');
  assert.deepEqual(panes(h)[0], { items: [INSTRUCTIONS, 'notes.txt', 'Makefile'], active: 'Makefile' });
  // Closing them is only their tab; a file closes as before; they open again first in the pane last used, and in front.
  assert.equal(await h.model.closeTab(INSTRUCTIONS), true);
  assert.deepEqual(panes(h)[0], { items: ['notes.txt', 'Makefile'], active: 'Makefile' });
  h.model.usePane(1);
  h.model.openInstructions();
  assert.deepEqual(panes(h)[1], { items: [INSTRUCTIONS, 'src/main.cpp'], active: INSTRUCTIONS });
  assert.equal(h.model.activePath, INSTRUCTIONS);
  // A rename, a save of everything and a re-read of the open files pass them by.
  assert.equal(await h.model.rename('src', 'source'), '');
  assert.deepEqual(panes(h)[1].items, [INSTRUCTIONS, 'source/main.cpp']);
  assert.equal(await h.model.saveAll(), true);
  assert.ok(!h.server.requests.some(r => (r.path ?? '').includes('instructions')));
  // Opened again where they are, they come to the front there.
  h.model.usePane(0);
  h.model.openInstructions();
  assert.equal(h.model.activePane, 1);
});

test('a shell that ends by itself closes its tab, whatever its status; a program the exam started, or a shell that was stopped, stays and says how it ended', async () => {
  const h = setup();
  await h.connect();

  // The student types exit: the tab goes, and the agent is told to forget it.
  await h.model.openTerminal();
  await settle();
  const first = h.model.snapshot().activeTerm;
  h.model.type(first, 'exit\r');
  await settle();
  assert.equal(h.model.terminal(first), undefined);
  assert.equal(h.model.snapshot().activeTerm, null);
  assert.ok(h.server.requests.some(r => r.type === 'pty.close' && r.term === first));

  // Exit with no number ends with the status of the last command: a failure before it does not keep the terminal open.
  await h.model.openTerminal();
  await settle();
  const second = h.model.snapshot().activeTerm;
  h.model.handleMessage({ type: 'pty.exit', term: second, exit_code: 2, signal: '', oom_killed: false });
  await settle();
  assert.equal(h.model.terminal(second), undefined);

  // With two open, the other is in front afterwards.
  await h.model.openTerminal();
  await h.model.openTerminal();
  await settle();
  const [a, b] = h.model.terminals.map(item => item.term);
  h.model.selectTerminal(b);
  h.model.handleMessage({ type: 'pty.exit', term: b, exit_code: 0, signal: '', oom_killed: false });
  await settle();
  assert.deepEqual(h.model.terminals.map(item => item.term), [a]);
  assert.equal(h.model.snapshot().activeTerm, a);

  // A shell that was killed, or ran out of memory, says so and stays.
  h.model.handleMessage({ type: 'pty.exit', term: a, exit_code: null, signal: 'SIGKILL', oom_killed: false });
  await settle();
  assert.equal(h.model.terminal(a).exited, true);
  assert.equal(h.model.terminal(a).signal, 'SIGKILL');
  await h.model.openTerminal();
  await settle();
  const c = h.model.snapshot().activeTerm;
  h.model.handleMessage({ type: 'pty.exit', term: c, exit_code: 137, signal: '', oom_killed: true });
  await settle();
  assert.equal(h.model.terminal(c).oom, true);

  // Run and Check stay: their result is what is read.
  await h.model.run('check');
  await settle();
  const check = h.model.terminals.at(-1);
  assert.equal(check.kind, 'check');
  assert.equal(h.model.terminal(check.term).exited, true);
});

test('a tab dragged takes its new place in its pane or the other, in front there, and a pane left with nothing goes', async () => {
  const h = setup();
  await h.connect();
  await open(h, 'notes.txt');
  await open(h, 'Makefile');
  await open(h, 'src/list.cpp');
  const items = () => h.model.panes.map(pane => pane.items);
  h.model.dragTab('src/list.cpp', 0, 'notes.txt');
  assert.deepEqual(items(), [['src/list.cpp', 'notes.txt', 'Makefile']]);
  h.model.dragTab('src/list.cpp', 0, null);
  assert.deepEqual(items(), [['notes.txt', 'Makefile', 'src/list.cpp']]);
  // Onto itself: nothing moves.
  h.model.dragTab('Makefile', 0, 'Makefile');
  assert.deepEqual(items(), [['notes.txt', 'Makefile', 'src/list.cpp']]);
  // To the other side, made then; and back, between the two that are there.
  h.model.dragTab('Makefile', 1);
  assert.deepEqual(items(), [['notes.txt', 'src/list.cpp'], ['Makefile']]);
  assert.deepEqual([h.model.activePane, h.model.activePath], [1, 'Makefile']);
  h.model.dragTab('notes.txt', 1, 'Makefile');
  assert.deepEqual(items(), [['src/list.cpp'], ['notes.txt', 'Makefile']]);
  // The last tab of the left pane leaves it: the other is the only one, and the tab goes where it was dropped in it.
  h.model.dragTab('src/list.cpp', 1, 'Makefile');
  assert.deepEqual(items(), [['notes.txt', 'src/list.cpp', 'Makefile']]);
  assert.deepEqual([h.model.activePane, h.model.activePath], [0, 'src/list.cpp']);
  // One pane with one tab has no other side to go to.
  await h.model.closeTab('notes.txt');
  await h.model.closeTab('Makefile');
  h.model.dragTab('src/list.cpp', 1);
  assert.deepEqual(items(), [['src/list.cpp']]);
});

test('a tab dragged saves the file that was in front, as any change of tab does', async () => {
  const h = setup();
  await h.connect();
  await open(h, 'notes.txt');
  const e = await open(h, 'Makefile');
  e.type('all: typed\n');
  h.model.dragTab('notes.txt', 0, null);
  await settle();
  assert.equal(h.server.files.get('Makefile'), 'all: typed\n');
});
