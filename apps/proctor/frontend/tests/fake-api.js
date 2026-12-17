const EXAM = '11111111-1111-4111-8111-111111111111';
const PRACTICE = '33333333-3333-4333-8333-333333333333';
const DRAFT = '77777777-7777-4777-8777-777777777777';
const SESSION = '22222222-2222-4222-8222-222222222222';
const MATH = '44444444-4444-4444-8444-444444444444';
const HISTORY = '55555555-5555-4555-8555-555555555555';
let AT = '2035-01-01T00:00:00Z';
const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aI0sAAAAASUVORK5CYII=';
let observation = 0;
let connected = false;
let selectedExam = '';
let publishedExam = EXAM;
let connecting = false;
let connectError = '';
let connectFails = '';
let heldConnect = null;
let releaseConnect;
let unreachable = false;
let knownServers = ['http://127.0.0.1:8080'];
let classes = [
  { class_id: MATH, name: 'Mathematics 10A', student_count: 28, created_at: '2035-01-01T00:00:00Z' },
  { class_id: HISTORY, name: 'History 11B', student_count: 24, created_at: '2035-01-02T00:00:00Z' },
];
let rosterOverride = {};
let rosterFails = '';
let deferRoster = false;
let releaseRoster;
let nextClassFile = null;
let createFails = '';
let renameFails = '';
let deferRename = false;
let releaseRename;
let deleteFails = '';
let replaceFails = '';
let nextRosterChange = null;
let pruned = 2;
let workingStudents = 1;
// Students who log in to the published exam after the last time the dashboard looked, so the next change finds them working.
let lateStudents = 0;
let nextImportFile = null;
let importDraft = null;
let selectionID = 0;
let holdValidation = false;
let releaseValidation;
let launchCredential = true;
let rejected = false;
let notice = '';
let credentialFile = '';
let nextTokenFile = null;
let tokenFileFails = '';
let importFails = false;
let publishFails = '';
// The PIN the server holds for every exam, and why reading it fails (empty when it works).
let examPin = '482719';
let pinFails = '';
let deleteExamFails = '';
// What deleting an exam students took reports: the screenshots that went and the files the server could not remove at once; and a
// hold that keeps the deletion in flight, for the dialog's working state.
let deleteScreenshots = 214;
let deleteFilesPending = 0;
let deferDelete = false;
let releaseDelete;
// Students working in an exam that is not published (admission closed, sessions still running), by exam.
const workingIn = {};
let catalogDown = false;
// The server's release, as the catalog reports it; '' is a server older than the field.
let serverVersion = 'v0.16.0-test';
// The proctor's Settings: the monitoring values stored on the server.
let settings = { heartbeat_interval_ms: 15000, overdue_threshold_ms: 30000, focus_threshold_ms: 5000, alert_interval_ms: 2000,
  capture_interval_ms: 5000, lock_away_after_ms: 300000, lock_no_contact_after_ms: 300000, incident_captures: 60, session_captures: 200,
  default_grace_ms: 30000, updated_at: '2035-01-01T00:00:00Z', average_screenshot_bytes: 524288 };
let settingsFails = false;
let settingsStale = false;
// Downloading submissions: the Go side counts the sessions and writes the files; these stand in for it.
let downloadPreviewOverride = {};
let downloadNeedsReplace = false;
// The format the replace question says the existing folder holds ('' when the folder has no readable index) and the warnings a
// finished download reports.
let downloadExistingFormat = '';
let downloadWarnings = [];
let downloadFails = '';
let downloadFailureFor = null;
let openFolderFails = '';
let downloadFolder = '/home/proctor/Downloads';
let chooseFolderFails = '';
let downloadHeld = false;
let releaseDownload = null;
let lastDownloadProgress = { running: false, done: 0, total: 0, current: '' };
// An exam is imported into a class and stays there: all three belong to Mathematics 10A, and History 11B has none.
let exams = [
  { exam_id: EXAM, class_id: MATH, title: 'Databases midterm', exercise_count: 12, navigation: 'free', duration_seconds: 5400, grace_seconds: 30, min_volume_percent: 80, created_at: '2035-01-01T00:00:00Z', opens_at: null, closes_at: null, total_sessions: 90 },
  { exam_id: PRACTICE, class_id: MATH, title: 'Practice exam', exercise_count: 3, navigation: 'forward_only', duration_seconds: 600, grace_seconds: 30, min_volume_percent: 0, created_at: '2034-12-01T00:00:00Z', opens_at: null, closes_at: '2034-12-02T00:00:00Z', total_sessions: 14 },
  { exam_id: DRAFT, class_id: MATH, title: 'Draft quiz', exercise_count: 2, navigation: 'free', duration_seconds: 900, grace_seconds: 30, min_volume_percent: 80, created_at: '2034-11-01T00:00:00Z', opens_at: null, closes_at: null, total_sessions: 0, tools: { version: 1, calculator: { enabled: true, modes: ['scientific', 'programmer'], angle_mode: 'rad', disabled_functions: ['ieee754'] } } },
];
let stale = false;
let imageMissing = window.__fakeImagesMissing === true; // set before the page loads, for thumbnails that load at once
let saveCancelled = false;
let failForce = false;
let deferForce = false;
let releaseForce;
let deferHistory = false;
let releaseHistory;
let forceStatus = 'force_submitted';
let partialPurge = false;
let purgeFails = false;
let purgeDeleted = 1;
let deferPurge = false;
let releasePurge;
let rows = Array.from({ length: 90 }, (_, i) => ({
  session_id: i === 0 ? SESSION : `${String(i).padStart(8, '0')}-0000-4000-8000-000000000000`, exam_id: EXAM,
  student_name: `Student ${String(i).padStart(3, '0')}`, account_number: String(i + 1).padStart(4, '0'), roster_active: true,
  started_at: AT, deadline_at: '2035-01-01T00:01:29Z', grace_until: '2035-01-01T00:01:59Z',
  status: 'active', persisted_status: 'active', seconds_remaining: 89, finalization_pending: false, final_version: null,
  network_warning: i === 0, focus_warning: i === 0,
  presence: { hostname: `desk-${i}`, remote_addr: `10.0.0.${i + 1}`, app_version: 'v0.16.0-test', connectivity: i === 0 ? 'overdue' : 'healthy', heartbeat_age_ms: i === 0 ? 35000 : 1000, missed_intervals: i === 0 ? 2 : 0, ever_overdue: i < 2, monitoring: true, volume_percent: i === 2 ? null : i === 0 ? 35 : 70, volume_muted: i === 2 ? null : i === 0, focus: { state: i === 0 ? 'unknown' : 'focused', unfocused_duration_ms: null } }, last_known_unfocused_duration_ms: i === 0 ? 29000 : null,
}));
let missing = Array.from({ length: 30 }, (_, i) => ({ student_name: `Missing ${String(i).padStart(3, '0')}`, account_number: `M${i}` }));
const final = { final_version_id: 12, version_seq: 3, reason: 'explicit_submit', submitted_at: AT };
// The new fakes (the preview dialog and its calculator) record their native method names, so a test can
// assert what an action called.
const nativeCalls = [];
const record = name => nativeCalls.push(name);
const calls = { release: [], force: [], purge: [], image: [], timeline: [], select: [], connect: [], windows: [], saved: [], chooseCredential: 0, chooseExam: 0, chosenFor: [], importExam: 0, imported: [], discardImport: 0, deleteExam: [], chooseClassFile: 0, createClass: [], discardClassFile: 0, renameClass: [], deleteClass: [], chooseRosterFile: [], replaceRoster: [], discardRosterFile: 0, disconnect: 0, classRoster: [], publish: [], publishTimed: [], endTimes: [], pin: [], unpublish: [], download: [], prepareDownload: [], chooseDownloadFolder: [], openDownloadFolder: 0, quit: 0, erasePreview: [], erase: [], grader: [] };
const FAMOUS = ['Ada Lovelace', 'Grace Hopper', 'Alan Turing', 'Edsger Dijkstra'];
function rosterOf(id) {
  if (rosterOverride[id]) return rosterOverride[id];
  const entry = classes.find(item => item.class_id === id);
  const shown = Math.min(entry.student_count, 300);
  return { class_id: id, name: entry.name, total: entry.student_count, students: Array.from({ length: shown }, (_, i) => ({ account_number: String(i + 1).padStart(4, '0'), student_name: i < FAMOUS.length ? FAMOUS[i] : `Student ${String(i + 1).padStart(3, '0')}` })) };
}
const className = id => classes.find(item => item.class_id === id)?.name ?? '';
const publishedEntry = () => exams.find(item => item.exam_id === publishedExam);
function classList() {
  return classes.map(entry => {
    const own = exams.filter(item => item.class_id === entry.class_id);
    const live = own.find(item => item.exam_id === publishedExam);
    return { ...entry, exam_count: own.length, published_exam: live ? { exam_id: live.exam_id, title: live.title } : null };
  });
}
function catalog() {
  const live = publishedEntry();
  return { server_time: AT, server_version: serverVersion || undefined, current_exam_id: publishedExam, current_class_id: live ? live.class_id : '', current_class_name: live ? className(live.class_id) : '',
    exams: exams.map(entry => ({ ...entry, class_name: className(entry.class_id), published: entry.exam_id === publishedExam, active_sessions: entry.exam_id === publishedExam ? workingStudents : workingIn[entry.exam_id] ?? 0, locked_sessions: entry.exam_id === publishedExam ? rows.filter(row => row.locked).length : 0 })) };
}
function snapshot() {
  // The server has not delivered this exam's first roster yet (the window is told so by `loading`).
  const waiting = rosterLoading && connected && !rejected && selectedExam !== '';
  const loaded = connected && !rejected && selectedExam !== '' && !waiting;
  const ok = connected && !rejected;
  return { observation: ++observation, server: 'http://127.0.0.1:8080', known_servers: knownServers, exam_id: selectedExam, credential_available: launchCredential || credentialFile !== '', credential_file: credentialFile, notice,
    connected, connecting, connect_error: connectError, unreachable: connected && unreachable, loaded, loading: waiting, busy: false, stale: stale || waiting || (connected && rejected) || (connected && unreachable),
    error: rejected ? 'Proctor authorization was rejected. Reconnect with the correct credential.' : catalogDown ? 'Invalid exam catalog; previous observations retained.' : stale ? 'Server unreachable. Previous observations retained.' : '', last_success: connected ? AT : null,
    catalog: ok && !catalogDown ? catalog() : { server_time: AT, current_exam_id: '', current_class_id: '', current_class_name: '', exams: [] }, catalog_loaded: ok && !catalogDown,
    classes: ok ? classList() : [], classes_loaded: ok,
    workspace: loaded && workspaceRoster ? structuredClone(workspaceRoster) : null,
    roster: { exam_id: selectedExam, server_time: AT, sessions: loaded ? structuredClone(rows) : [], students_without_session: loaded ? structuredClone(missing) : [],
      policy: { heartbeat_interval_ms: 15000, focus_threshold_ms: 5000, overdue_threshold_ms: 30000, alert_interval_ms: 2000, capture_interval_ms: 5000, lock_away_after_ms: 300000, lock_no_contact_after_ms: 300000 } } };
}
// A workspace exam (Phase 5): the roster of workspaces the dashboard reads with the sessions, and what the review window reads of one.
let workspaceRoster = window.__proctorFake?.workspace?.roster ?? null; // set before the page loads, for a window that reads them at once
let workspaceData = window.__proctorFake?.workspace?.data ?? null;
let workspaceSavePath = '/home/proctor/Downloads/file';
let workspaceReadFails = '';
let endTimePreviewFailure = '';
let endTimeClockWarning = false;
export async function PreviewEndTime(hhmm) {
  if (endTimePreviewFailure) throw new Error(endTimePreviewFailure);
  const now = new Date(); const [h, m] = hhmm.split(':').map(Number);
  const end = new Date(now); end.setHours(h, m, 0, 0); if (end <= now) end.setDate(end.getDate() + 1);
  return { ends_at: end.toISOString(), label: `Ends ${end.toDateString() === now.toDateString() ? 'today' : 'tomorrow'} at ${hhmm}`, clock_warning: endTimeClockWarning };
}
async function storeEndTime(id, hhmm) {
  const entry = exams.find(e => e.exam_id === id); entry.ends_at = hhmm ? (await PreviewEndTime(hhmm)).ends_at : null;
}
export async function SetEndTime(id, hhmm, confirmed) {
  if (!confirmed) throw new Error('Confirmation required');
  calls.endTimes.push({ examId: id, hhmm });
  await storeEndTime(id, hhmm);
}
export async function PublishTimed(id, expected, active, confirmed, hhmm) {
  calls.publishTimed.push({ examId: id, hhmm });
  await Publish(id, expected, active, confirmed);
  await storeEndTime(id, hhmm);
}
export async function ExamPIN(examId) {
  calls.pin.push(examId);
  if (pinFails) throw new Error(pinFails);
  return examPin;
}
export async function ExtendGrace(id, minutes, reason, confirmed) {
  if (!confirmed || !reason) throw new Error('Confirmation and reason required');
  const row = rows.find(r => r.session_id === id);
  if (!['active', 'grace'].includes(row.status)) return { changed: 0, skipped: 1 };
  row.grace_until = new Date(new Date(row.grace_until || AT).getTime() + minutes * 60000).toISOString();
  return { changed: 1, skipped: 0, capped: false };
}
export async function ExtendExamGrace(id, minutes, reason, confirmed) {
  const entry = exams.find(e => e.exam_id === id); entry.extra_grace_seconds = (entry.extra_grace_seconds || 0) + minutes * 60;
  let changed = 0, skipped = 0;
  for (const row of rows) { const result = await ExtendGrace(row.session_id, minutes, reason, confirmed); changed += result.changed; skipped += result.skipped; }
  return { changed, skipped, capped: false };
}
// A page asks for its first snapshot the moment it mounts, so a test that must see the window before the native side has answered
// (or while it cannot, or while the roster is still coming from the server) sets `window.__proctorFake = { holdSnapshot: true }`,
// `{ snapshotFails: true }` or `{ rosterLoading: true }` with page.addInitScript.
const early = window.__proctorFake ?? {};
let releaseSnapshotGate;
let snapshotGate = early.holdSnapshot ? new Promise(resolve => { releaseSnapshotGate = resolve; }) : null;
let snapshotFails = !!early.snapshotFails;
let rosterLoading = !!early.rosterLoading;
let firstAnswerAfter = early.snapshotDelay ?? 0; // ms: a short wait, as a real native call has, for the first answer only
export async function Snapshot() {
  if (firstAnswerAfter) { const wait = firstAnswerAfter; firstAnswerAfter = 0; await new Promise(resolve => setTimeout(resolve, wait)); }
  if (snapshotGate) await snapshotGate;
  if (snapshotFails) throw new Error('The native side did not answer.');
  return snapshot();
}
export async function Connect(server) {
  calls.connect.push({ server });
  if (!launchCredential && credentialFile === '') throw new Error('Choose the proctor token file first, or launch with an admin-token file.');
  connecting = true; connectError = '';
  if (heldConnect) await new Promise(resolve => releaseConnect = resolve);
  connecting = false;
  if (connectFails) { connectError = connectFails; throw new Error(connectFails); }
  selectedExam = publishedExam; connected = true; return snapshot();
}
export async function ChooseCredential() {
  calls.chooseCredential++;
  if (tokenFileFails) throw new Error(tokenFileFails);
  if (!nextTokenFile) return { cancelled: true, file: '' };
  credentialFile = nextTokenFile;
  return { cancelled: false, file: nextTokenFile };
}
export async function SelectExam(id) { calls.select.push(id); selectedExam = id; return snapshot(); }
// A compiled exam as the dashboard's Go side returns it; the markup it holds must stay inert in the preview.
const sampleContent = { instructions: '<p>Read <strong>everything</strong>.</p><img src=x onerror="window.__unsafe=true">', exercises: [
  { id: '1', title: 'Ejercicio 1 — Tabla', points: 10, items: [{ id: '1a', title: 'a. Conteo', points: 10, body: '<table><tbody><tr><td>ALU</td><td><span class="slot" data-slot="1a.alu"></span></td></tr></tbody></table>', slots: [{ id: '1a.alu', kind: 'blank' }] }] },
  { id: '2', title: 'Ejercicio 2 — Código', body: '<p>Translate.</p><div class="slot" data-slot="2.code"></div>', slots: [{ id: '2.code', kind: 'code', language: 'mips', starter: 'main:\n' }] },
] };
export async function ChooseExamSource(classId) {
  calls.chooseExam++; calls.chosenFor.push(classId);
  importDraft = null;
  const selection = nextImportFile; nextImportFile = null;
  if (!selection) return { cancelled: true };
  const file = selection.preview.file ?? 'workspace.md';
  importDraft = { ...selection, file, id: String(++selectionID), classId };
  return { cancelled: false, id: importDraft.id, file, kind: file === 'workspace.md' ? 'workspace' : 'question' };
}
export async function PrepareExamImport(classId, id, kind) {
  const draft = importDraft;
  if (draft?.classId !== classId || draft.id !== id || draft.confirmed) throw new Error('Choose an exam file for this class first.');
  draft.confirmed = kind;
  if (kind === 'workspace') calls.workspaceImport.chosen.push(classId);
  if (holdValidation) await new Promise(resolve => releaseValidation = resolve);
  if (importDraft !== draft) throw new Error('That exam selection is no longer current.');
  const problem = kind === 'workspace' && draft.file !== 'workspace.md' ? 'A Workspace Exam requires the package’s workspace.md.'
    : kind !== draft.format ? (kind === 'question' ? 'No exercises found in the traditional exam file.' : 'Workspace configuration is required.') : null;
  const preview = problem ? { problems: [problem], file: draft.file, folder: draft.preview.folder ?? 'exam', valid: false }
    : { problems: [], todos: [], image_warnings: [], ...structuredClone(draft.preview) };
  draft.validated = preview.valid;
  return kind === 'workspace' ? { workspace: preview } : { traditional: preview };
}
export async function DiscardExamImport(classId, id) {
  if (importDraft?.classId !== classId || importDraft.id !== id) return;
  if (importDraft.format === 'workspace') calls.workspaceImport.discarded++;
  else calls.discardImport++;
  importDraft = null;
}
function consumeExamImport(classId, id, kind) {
  const draft = importDraft;
  if (draft?.classId !== classId || draft.id !== id || draft.confirmed !== kind || !draft.validated) throw new Error('Choose an exam file for this class first.');
  importDraft = null;
  return draft.preview;
}
export async function ImportExam(classId, id, pin, forwardOnly) {
  const file = consumeExamImport(classId, id, 'question');
  calls.importExam++; calls.imported.push({ classId, pin, forwardOnly });
  if (importFails) throw new Error('The server rejected the document: title is required.');
  exams = [{ exam_id: '55555555-5555-4555-8555-555555555555', class_id: classId, title: file.title, exercise_count: file.exercise_count, navigation: forwardOnly ? 'forward_only' : 'free', duration_seconds: file.duration_seconds, grace_seconds: file.grace_seconds, min_volume_percent: file.min_volume_percent, created_at: AT, opens_at: file.opens_at ?? null, closes_at: file.closes_at ?? null, total_sessions: 0 }, ...exams];
  return { exam_id: '55555555-5555-4555-8555-555555555555' };
}
export async function ChooseClassFile() {
  calls.chooseClassFile++;
  if (!nextClassFile) return { cancelled: true, file: '', suggested_name: '', valid: false, problems: [], students: 0, warning_count: 0, warnings: [] };
  return { cancelled: false, problems: [], warning_count: 0, warnings: [], suggested_name: nextClassFile.file.replace(/\.csv$/i, ''), ...nextClassFile };
}
export async function DiscardClassFile() { calls.discardClassFile++; nextClassFile = null; }
export async function CreateClass(name) {
  calls.createClass.push(name);
  if (createFails) throw new Error(createFails);
  const file = nextClassFile; nextClassFile = null;
  const entry = { class_id: '66666666-6666-4666-8666-666666666666', name, student_count: file.students, created_at: AT };
  classes = [...classes, entry];
  return { ...entry, exam_count: 0, published_exam: null };
}
export async function ClassRoster(id) {
  calls.classRoster.push(id);
  if (deferRoster) await new Promise(resolve => releaseRoster = resolve);
  if (rosterFails) throw new Error(rosterFails);
  return rosterOf(id);
}
export async function RenameClass(id, name) {
  calls.renameClass.push({ id, name });
  if (deferRename) await new Promise(resolve => releaseRename = resolve);
  if (renameFails) throw new Error(renameFails);
  const entry = classes.find(item => item.class_id === id);
  entry.name = name;
  return classList().find(item => item.class_id === id);
}
export async function DeleteClass(id, confirmed) {
  calls.deleteClass.push({ id, confirmed });
  const entry = classes.find(item => item.class_id === id);
  if (deleteFails) throw new Error(deleteFails);
  if (exams.some(item => item.class_id === id)) throw new Error('The class still has exams. Delete its exams first.');
  classes = classes.filter(item => item.class_id !== id);
  return { class_id: id, name: entry.name, students: entry.student_count, pruned };
}
export async function ChooseRosterFile(id) {
  calls.chooseRosterFile.push(id);
  if (!nextRosterChange) return { cancelled: true, file: '', valid: false, problems: [], students: 0, added: 0, removed: 0, warning_count: 0, warnings: [], applied: false, admitting: false, pruned: 0 };
  return { cancelled: false, problems: [], warning_count: 0, warnings: [], applied: false, admitting: publishedEntry()?.class_id === id, pruned: 0, added: 0, removed: 0, ...nextRosterChange };
}
export async function DiscardRosterFile() { calls.discardRosterFile++; nextRosterChange = null; }
export async function ReplaceClassRoster(id, confirmed) {
  calls.replaceRoster.push({ id, confirmed });
  if (replaceFails) throw new Error(replaceFails);
  const file = nextRosterChange; nextRosterChange = null;
  const entry = classes.find(item => item.class_id === id);
  entry.student_count = file.students; delete rosterOverride[id];
  return { students: file.students, added: file.added ?? 0, removed: file.removed ?? 0, warning_count: 0, warnings: [], applied: true, admitting: false, pruned: file.pruned ?? 0 };
}
export async function Disconnect() {
  calls.disconnect++;
  importDraft = null;
  connected = false; connecting = false; selectedExam = '';
  return snapshot();
}
export async function Quit() { calls.quit++; }
// The students who logged in late are working by the time the server decides, whatever the dashboard last showed.
function arrive() { if (lateStudents > 0) { workingStudents = lateStudents; lateStudents = 0; } }
export async function Publish(examId, expectedExam, allowActive, confirmed) {
  calls.publish.push({ examId, expectedExam, allowActive, confirmed });
  if (publishFails) throw new Error(publishFails);
  arrive();
  if (workingStudents > 0 && expectedExam && !allowActive) throw new Error('The server refused the change: students are still working in the current exam.');
  const replaced = publishedEntry();
  const target = exams.find(item => item.exam_id === examId);
  publishedExam = examId; selectedExam = examId;
  return { exam_id: examId, class_id: target.class_id, replaced_exam_id: replaced?.exam_id ?? '', replaced_class_id: replaced?.class_id ?? '', active_sessions: allowActive ? workingStudents : 0 };
}
export async function Unpublish(expectedExam, allowActive, confirmed) {
  calls.unpublish.push({ expectedExam, allowActive, confirmed });
  arrive();
  if (workingStudents > 0 && !allowActive) throw new Error('The server refused the change: students are still working in the current exam.');
  const replaced = publishedEntry(); publishedExam = '';
  return { exam_id: '', class_id: '', replaced_exam_id: replaced?.exam_id ?? '', replaced_class_id: replaced?.class_id ?? '', active_sessions: allowActive ? workingStudents : 0 };
}
// As the Go side does: the confirmed number of submissions has to be the one the exam list shows, and the server refuses an exam that is
// published or that students are still working in.
export async function DeleteExam(examId, submissions, confirmed) {
  calls.deleteExam.push({ examId, submissions, confirmed });
  if (deferDelete) await new Promise(resolve => releaseDelete = resolve);
  if (deleteExamFails) throw new Error(deleteExamFails);
  const entry = exams.find(item => item.exam_id === examId);
  if (!entry) throw new Error('That exam is not on the server\'s list; nothing was sent. Look at the exam list again.');
  if (entry.total_sessions !== submissions) throw new Error('The exam\'s submissions changed since you were shown them; nothing was sent. Look at the exam list again.');
  if (examId === publishedExam || (workingIn[examId] ?? 0) > 0) throw new Error('The exam is published or students are still working in it, so it cannot be deleted. Close admission and let them finish first.');
  exams = exams.filter(item => item.exam_id !== examId);
  return { exam_id: examId, title: entry.title, sessions: entry.total_sessions, screenshots: entry.total_sessions > 0 ? deleteScreenshots : 0, files_pending: entry.total_sessions > 0 ? deleteFilesPending : 0 };
}
export async function Refresh() {
  calls.refresh = (calls.refresh ?? 0) + 1;
  if (early.refreshDelay) await new Promise(resolve => setTimeout(resolve, early.refreshDelay));
}
let closeListener = () => {};
// Erasing a workspace exam's student work: what the preview says is made from the exam's sessions, with `eraseState` over it.
let eraseState = {}, erasePending = 0, eraseRefused = '';
export async function WorkspaceErasePreview(examId) {
  calls.erasePreview.push(examId);
  const entry = exams.find(item => item.exam_id === examId);
  if (!entry) throw new Error('Requested record or image is unavailable, missing or purged.');
  const students = entry.erased_at ? 0 : entry.total_sessions;
  return { published: false, working: 0, grading: 0, unsaved: 0, students, files: students * 14, snapshots: students * 11, recordings: students * 6, ungraded: 0, unconfirmed: 0, bytes: students * 2600000, ...eraseState };
}
export async function EraseWorkspaceExam(examId, students, confirmed) {
  calls.erase.push({ examId, students, confirmed });
  if (eraseRefused) throw new Error(eraseRefused);
  const entry = exams.find(item => item.exam_id === examId);
  exams = exams.map(item => item === entry ? { ...item, erased_at: AT } : item);
  return { students, bytes: students * 2600000, pending: erasePending };
}
// Replacing an exam's grader: `graderChoice` is what the server says of the package the proctor chooses (null: they cancel the picker).
let graderChoice = null, graderRefused = '', graderDelay = 0;
export async function ChooseGrader(examId) {
  calls.grader.push({ call: 'choose', examId });
  if (!graderChoice) return { cancelled: true, id: '', problems: [] };
  if (graderChoice.fails) throw new Error(graderChoice.fails);
  const choice = { cancelled: false, folder: 'exam-2', title: 'Practice exam', files: 4, has_grader: true, same: false, running: 0, graded: 8, confirmed: 5, problems: [], ...structuredClone(graderChoice) };
  return { ...choice, id: choice.problems.length || choice.same ? '' : `grader-${calls.grader.length}` };
}
export async function ReplaceGrader(examId, selectionId, confirmed) {
  calls.grader.push({ call: 'replace', examId, selectionId, confirmed });
  if (graderDelay) await new Promise(resolve => setTimeout(resolve, graderDelay));
  if (graderRefused) throw new Error(graderRefused);
  return { running: 0, graded: graderChoice.graded ?? 8, confirmed: graderChoice.confirmed ?? 5 };
}
export async function DiscardGrader(selectionId) { calls.grader.push({ call: 'discard', selectionId }); }
export function OnCloseRequested(listener) { closeListener = listener; return () => { closeListener = () => {}; }; }
// Windows: the fake records what Go would open. Pages for the other windows are loaded directly by the tests.
export async function OpenMonitoring() { if (!selectedExam) throw new Error('Choose an exam to monitor first.'); calls.windows.push({ name: 'monitoring', url: '/#/monitoring' }); }
export async function OpenReview(id) { calls.windows.push({ name: `review-${id}`, url: `/#/review/${id}` }); }
export async function OpenImage(ids, times, index) { calls.windows.push({ name: `image-${ids[0]}`, url: `/#/image?set=${ids.join('%2C')}&at=${index}` }); }
export async function SaveImage(id) { calls.saved.push(id); if (imageMissing) throw new Error('Image missing or purged.'); return saveCancelled ? '' : `/home/proctor/screenshot-${id}.png`; }
// What the first focus loss of the history says it came from: untrusted text unless the page is opened with ?lost=<source>.
const lostSource = new URLSearchParams(location.search).get('lost') ?? '<script>untrusted</script>';
// What took the session off screen, as the loss (?reason=) or the return (?returned=) of that absence says.
const lostReason = new URLSearchParams(location.search).get('reason');
// With ?remote=found the history has a report of remote access, and with ?remote=gone one that nothing is found any more.
const remoteInHistory = new URLSearchParams(location.search).get('remote');
const returnedReason = new URLSearchParams(location.search).get('returned');
export async function Timeline(id, cursor) {
  calls.timeline.push({ id, cursor });
  const oldExam = selectedExam;
  if (deferHistory) await new Promise(resolve => releaseHistory = resolve);
  return { server_time: AT, session: { ...structuredClone(rows[0]), exam_id: oldExam, final_version: final }, items: cursor ? [{ id: 'answer_version:12', kind: 'answer_version', occurred_at: AT, answer_version: { version_id: 12, version_seq: 3, answers: { q1: 'Final answer 🧪' }, is_final: true } }] : [
    { id: 'answer_version:1', kind: 'answer_version', occurred_at: AT, answer_version: { version_id: 1, version_seq: 1, answers: { q1: '<img src=x onerror="window.injected=true">student text' }, is_final: false } },
    { id: 'event:31', kind: 'event', occurred_at: AT, event: { event_log_id: 31, event_type: 'focus_lost', detail: { client: { source: lostSource, ...(lostReason && { session_reason: lostReason }) } }, screenshots: [7, 8, 9].map(id => ({ screenshot_id: id, event_log_id: 31, captured_at: AT, width: 1, height: 1, byte_size: 68 })) } },
    { id: 'event:33', kind: 'event', occurred_at: '2035-01-01T00:02:30Z', event: { event_log_id: 33, event_type: 'focus_regained', detail: { focus_lost_event_log_id: 31, unfocused_duration_ms: 150000, threshold_exceeded: true, ...(returnedReason && { client: { session_reason: returnedReason } }) }, screenshots: [] } },
    ...(remoteInHistory ? [{ id: 'event:50', kind: 'event', occurred_at: AT, event: { event_log_id: 50, event_type: 'remote_changed', detail: { client: { source: 'remote_watch', active: remoteInHistory === 'found' ? [{ kind: 'remote_session', name: 'Remote Desktop', detail: 'LAPTOP-1' }, { kind: 'remote_tool', name: '<b>AnyDesk.exe</b>' }] : [] } }, screenshots: [] } }] : []),
    { id: 'event:32', kind: 'event', occurred_at: AT, event: { event_log_id: 32, event_type: 'network_gap', detail: { overdue_after: AT }, screenshots: [] } },
    { id: 'event:40', kind: 'event', occurred_at: AT, event: { event_log_id: 40, event_type: 'calc_opened', detail: { client: { client_time: AT, mode: 'scientific' } }, screenshots: [] } },
    { id: 'event:41', kind: 'event', occurred_at: AT, event: { event_log_id: 41, event_type: 'calc_evaluated', detail: { client: { client_time: AT, mode: 'scientific', expression: 'sin(30)', ok: true, display: '0.5', angle_mode: 'deg' } }, screenshots: [] } },
    { id: 'event:42', kind: 'event', occurred_at: AT, event: { event_log_id: 42, event_type: 'calc_evaluated', detail: { client: { client_time: AT, mode: 'scientific', expression: 'log(8)', ok: false, code: 'ARITY', angle_mode: 'deg' } }, screenshots: [] } },
    { id: 'event:43', kind: 'event', occurred_at: AT, event: { event_log_id: 43, event_type: 'calc_closed', detail: { client: { client_time: AT, mode: 'scientific', open_ms: 30000 } }, screenshots: [] } },
    { id: 'event:44', kind: 'event', occurred_at: AT, event: { event_log_id: 44, event_type: 'calc_tab_changed', detail: { client: { client_time: AT, from: 'keypad', to: 'ieee754' } }, screenshots: [] } },
    { id: 'event:45', kind: 'event', occurred_at: AT, event: { event_log_id: 45, event_type: 'calc_inspected', detail: { client: { client_time: AT, format: 'binary16', direction: 'decode', input: '0x3C00', ok: true, bits: '0x3C00', word_size: 32, signed: true } }, screenshots: [] } },
    { id: 'event:46', kind: 'event', occurred_at: AT, event: { event_log_id: 46, event_type: 'calc_evaluated', detail: { client: { client_time: AT, mode: 'programmer', expression: '0xFF / 2', ok: true, display: '127', word_size: 8, input_base: 'hex', signed: false } }, screenshots: [] } },
    { id: 'event:47', kind: 'event', occurred_at: AT, event: { event_log_id: 47, event_type: 'calc_tab_changed', detail: { client: { client_time: AT, from: 'ieee754', to: 'fraction' } }, screenshots: [] } },
    { id: 'event:48', kind: 'event', occurred_at: AT, event: { event_log_id: 48, event_type: 'calc_evaluated', detail: { client: { client_time: AT, mode: 'programmer', view: 'fraction', expression: '10.625', ok: true, display: '1010.101', word_size: 32, signed: true } }, screenshots: [] } },
    ...(!cursor && workspaceData?.events ? structuredClone(workspaceData.events) : []),
  ], next_cursor: cursor ? null : 'opaque cursor +/=' };
}
export async function Image(id, thumbnail) { calls.image.push({ id, thumbnail }); if (imageMissing) throw new Error('Image missing or purged.'); return { id, data: PNG }; }
let releaseFails = '';
let unlockFails = '';
export async function ForceSubmit(id, reason, confirmed) {
  calls.force.push({ id, reason, confirmed });
  if (deferForce) await new Promise(resolve => releaseForce = resolve);
  if (failForce) throw new Error('Proctor authorization was rejected.');
  rows[0] = { ...rows[0], status: forceStatus, final_version: { ...final, reason: forceStatus === 'submitted' ? 'explicit_submit' : 'force_submit' } };
  return { status: forceStatus, final_version_id: 12, version_seq: 3, submitted_at: AT };
}
export async function Settings() { if (settingsFails) throw new Error('Proctor authorization was rejected.'); return structuredClone(settings); }
export async function SaveSettings(values, expectedUpdatedAt) {
  calls.settings = { values, expectedUpdatedAt };
  if (settingsFails) throw new Error('Proctor authorization was rejected.');
  if (settingsStale) { settingsStale = false; throw new Error('Another proctor saved the settings first. The values were reloaded; check them and save again.'); }
  settings = { ...values, updated_at: '2035-01-01T00:05:00Z', average_screenshot_bytes: settings.average_screenshot_bytes };
  return structuredClone(settings);
}
export async function Unlock(sessionID, reason, giveBackTime, confirmed) {
  calls.unlock = { sessionID, reason, giveBackTime, confirmed };
  if (unlockFails) throw new Error(unlockFails);
  const row = rows.find(item => item.session_id === sessionID);
  if (!row || !row.locked) throw new Error('The session is not locked.');
  const locked = row.locked;
  row.locked = null;
  return { session_id: sessionID, deadline_at: '2035-01-01T01:00:00Z', grace_until: '2035-01-01T01:00:30Z', seconds_added: giveBackTime ? 420 : 0, locked_ms: locked.since ? 420000 : 0 };
}
// Allowing the next login of a student whose account someone else tried to open. The server records the release; the row then
// reports it until a login uses it (the harness's `loggedIn`).
export async function ReleaseLogin(sessionID, reason, confirmed) {
  calls.release.push({ sessionID, reason, confirmed });
  if (releaseFails) throw new Error(releaseFails);
  const index = rows.findIndex(item => item.session_id === sessionID);
  if (index < 0) throw new Error('Session is not in this exam\'s loaded roster.');
  rows[index] = { ...rows[index], login_gate: { ...(rows[index].login_gate ?? { refusals: 0, last_refused_at: null, last_refused_addr: '' }), released_at: AT } };
  return { session_id: sessionID, released_at: AT };
}
// The downloads of one exam. The Go side counts the sessions and writes the files; these stand in for it.
function downloadPreview(examId) {
  const entry = exams.find(item => item.exam_id === examId);
  const folderName = `${(className(entry?.class_id) || 'Class').replace(/\s+/g, '_')}-${(entry?.title || 'Exam').replace(/\s+/g, '_')}`;
  return { exam_id: examId, title: entry?.title ?? '', class_name: className(entry?.class_id), folder_name: folderName, answers_only_folder_name: `${folderName}-AnswersOnly`,
    finished: 28, working: 2, finishing: 0, never_logged_in: 3, source_available: true, ...downloadPreviewOverride };
}
export async function PrepareDownload(examId) {
  calls.prepareDownload.push(examId);
  return downloadPreview(examId);
}
export async function ChooseDownloadFolder() {
  calls.chooseDownloadFolder.push(downloadFolder);
  if (chooseFolderFails) throw new Error(chooseFolderFails);
  return downloadFolder;
}
export async function DownloadProgress() { return lastDownloadProgress; }
// The two download formats, as the Go side accepts them: anything else fails before the server is asked anything.
const DOWNLOAD_FORMATS = ['complete', 'answers-only'];
export async function DownloadSubmissions(examId, folderName, replace, confirmed) {
  return DownloadSubmissionsWithMode(examId, folderName, 'complete', replace, confirmed);
}
export async function DownloadSubmissionsWithMode(examId, folderName, mode, replace, confirmed) {
  calls.download.push({ examId, folderName, mode, replace, confirmed });
  if (!DOWNLOAD_FORMATS.includes(mode)) throw new Error('Unknown download format; nothing was sent.');
  if (downloadFails) throw new Error(downloadFails);
  const preview = downloadPreview(examId);
  const folder = `${downloadFolder}/${folderName}`;
  const skipped = [];
  if (downloadNeedsReplace && !replace) {
    return { needs_confirmation: true, folder, folder_name: folderName, format: mode, existing_format: downloadExistingFormat, replace_count: 28, files: [], skipped: [], failed: [], warnings: [] };
  }
  lastDownloadProgress = { running: true, done: 0, total: preview.finished, current: 'Student 001' };
  if (downloadHeld) await new Promise(resolve => { releaseDownload = resolve; });
  const failed = downloadFailureFor ? [{ student_name: downloadFailureFor, account_number: '0099', error: 'Requested record unavailable.' }] : [];
  const written = Math.max(preview.finished - failed.length, 0);
  const files = Array.from({ length: written }, (_, i) => `Student_${String(i + 1).padStart(3, '0')}.md`);
  for (let i = 0; i < preview.working; i++) skipped.push({ student_name: `Student ${String(29 + i).padStart(3, '0')}`, account_number: String(29 + i).padStart(4, '0'), status: 'working' });
  for (let i = 0; i < preview.finishing; i++) skipped.push({ student_name: `Student ${String(40 + i).padStart(3, '0')}`, account_number: String(40 + i).padStart(4, '0'), status: 'finishing' });
  lastDownloadProgress = { running: false, done: preview.finished, total: preview.finished, current: '' };
  return { needs_confirmation: false, folder, folder_name: folderName, format: mode, existing_format: '', replace_count: 0, files, skipped, failed, warnings: [...downloadWarnings] };
}
export async function OpenDownloadFolder() { calls.openDownloadFolder++; if (openFolderFails) throw new Error(openFolderFails); }
export async function PurgeScreenshots(exam, confirmed) {
  calls.purge.push({ exam, confirmed });
  if (deferPurge) await new Promise(resolve => releasePurge = resolve);
  if (purgeFails) throw new Error('The server could not purge the screenshots.');
  imageMissing = true;
  return { exam_id: exam, deleted: purgeDeleted, complete: !partialPurge, failed_screenshot_ids: partialPurge ? [7] : [] };
}
// The monitoring, review and image windows open only once the main window is connected; a page loaded as one of them
// starts connected and monitoring the published exam.
if (/^#\/(monitoring|review|image)/.test(location.hash)) { connected = true; selectedExam = publishedExam; }
window.ProctorHarness = {
  marker: 'PROCTOR_UI_FIXTURE', calls, nativeCalls,
  // The native side answers the snapshot it was held on, or starts (or stops) failing to answer.
  releaseSnapshot() { snapshotGate = null; releaseSnapshotGate?.(); }, snapshotFails(value) { snapshotFails = value; }, rosterLoading(value) { rosterLoading = value; },
  // The connection ends while a monitoring window is open.
  disconnected() { connected = false; selectedExam = ''; },
  timing(index, value, serverTime) { Object.assign(rows[index], value); AT = serverTime; },
  monitoringRoster(sessions, students, serverTime = AT) { rows = sessions; missing = students; AT = serverTime; },
  endTimePreviewFailure(value) { endTimePreviewFailure = value; },
  endTimeClockWarning(value) { endTimeClockWarning = value; },
  launchCredential(value) { launchCredential = value; }, rejected(value) { rejected = value; }, notice(value) { notice = value; }, tokenFile(value) { nextTokenFile = value; }, tokenFileFails(value) { tokenFileFails = value; },
  connectFails(value) { connectFails = value; }, holdConnect() { heldConnect = true; }, releaseConnect() { heldConnect = null; releaseConnect?.(); }, unreachable(value) { unreachable = value; }, knownServers(value) { knownServers = value; },
  // The application started with a server and a token known: it is connected (or still connecting, or failed) before anyone clicks.
  requestClose() { closeListener(); },
  startConnected() { connected = true; selectedExam = publishedExam; }, saveCancelled(value) { saveCancelled = value; }, startConnecting() { connecting = true; }, startFailed(message) { connectError = message; },
  nothingPublished() { publishedExam = ''; selectedExam = ''; }, noClasses() { classes = []; exams = []; publishedExam = ''; selectedExam = ''; },
  // An exam of History 11B, to publish across classes; nobody has taken it, so it can be deleted.
  historyExam() { exams = [...exams, { exam_id: '88888888-8888-4888-8888-888888888888', class_id: HISTORY, title: 'History final', exercise_count: 5, navigation: 'free', duration_seconds: 7200, grace_seconds: 30, min_volume_percent: 80, created_at: '2035-01-02T00:00:00Z', opens_at: null, closes_at: null, total_sessions: 0 }]; },
  classRoster(id, names, total = null) { const entry = classes.find(item => item.class_id === id); rosterOverride[id] = { class_id: id, name: entry.name, total: total ?? names.length, students: names.map(([account, name]) => ({ account_number: account, student_name: name })) }; },
  rosterFails(value) { rosterFails = value; }, holdRoster() { deferRoster = true; }, releaseRoster() { deferRoster = false; releaseRoster?.(); },
  classFile(value) { nextClassFile = value; }, createFails(value) { createFails = value; },
  renameFails(value) { renameFails = value; }, holdRename() { deferRename = true; }, releaseRename() { deferRename = false; releaseRename?.(); }, deleteFails(value) { deleteFails = value; }, replaceFails(value) { replaceFails = value; }, rosterChange(value) { nextRosterChange = value; }, pruned(value) { pruned = value; },
  working(value) { workingStudents = value; }, studentsLogInLate(value) { lateStudents = value; }, examFile(value) { nextImportFile = value ? { format: 'question', preview: { content: sampleContent, ...value } } : null; }, holdImportValidation() { holdValidation = true; }, releaseImportValidation() { holdValidation = false; releaseValidation?.(); }, importFails(value) { importFails = value; }, publishFails(value) { publishFails = value; }, pinFails(value) { pinFails = value; }, examPin(value) { examPin = value; }, examEndsAt(id, value) { exams.find(item => item.exam_id === id).ends_at = value; }, examWindow(id, value) { Object.assign(exams.find(item => item.exam_id === id), value); }, deleteExamFails(value) { deleteExamFails = value; },
  deleteScreenshots(value) { deleteScreenshots = value; }, deleteFilesPending(value) { deleteFilesPending = value; }, holdDelete() { deferDelete = true; }, releaseDelete() { deferDelete = false; releaseDelete?.(); },
  // Students still working in an exam that is not published, and a change in how many submissions an exam has since the page last looked.
  grader(choice, { refused = '', delay = 0 } = {}) { graderChoice = choice; graderRefused = refused; graderDelay = delay; },
  erase(state, pending = 0, refused = '') { eraseState = state; erasePending = pending; eraseRefused = refused; },
  examWorking(id, value) { workingIn[id] = value; }, examSessions(id, value) { exams.find(item => item.exam_id === id).total_sessions = value; }, catalogDown(value) { catalogDown = value; }, serverVersion(value) { serverVersion = value; }, stale(value) { stale = value; }, imagesMissing(value) { imageMissing = value; },
  failForce(value) { failForce = value; }, holdForce() { deferForce = true; }, releaseForce() { releaseForce?.(); }, originalSubmit() { forceStatus = 'submitted'; }, partialPurge() { partialPurge = true; },
  purgeFails(value) { purgeFails = value; }, purgeDeleted(value) { purgeDeleted = value; }, holdPurge() { deferPurge = true; }, releasePurge() { deferPurge = false; releasePurge?.(); },
  downloadPreview(value) { downloadPreviewOverride = value; }, downloadNeedsReplace(value = true) { downloadNeedsReplace = value; }, downloadExistingFormat(value) { downloadExistingFormat = value; }, downloadWarnings(value) { downloadWarnings = value; }, downloadFails(value) { downloadFails = value; }, downloadFailure(value) { downloadFailureFor = value; }, openFolderFails(value) { openFolderFails = value; },
  downloadFolder(value) { downloadFolder = value; }, chooseFolderFails(value) { chooseFolderFails = value; }, holdDownload() { downloadHeld = true; }, releaseDownload() { downloadHeld = false; releaseDownload?.(); releaseDownload = null; }, downloadProgress(value) { lastDownloadProgress = value; },
  holdHistory() { deferHistory = true; }, releaseHistory() { releaseHistory?.(); }, untrustedName() { rows[0].student_name = '<script>student name</script>'; },
  finished(index) { rows[index] = { ...rows[index], status: 'submitted', presence: { ...rows[index].presence, monitoring: false, connectivity: 'terminal' } }; },
  // A locked student: the monitoring window shows the lock first and offers the unlock dialog.
  lock(index = 0, reason = 'away') { rows[index] = { ...rows[index], locked: { since: '2035-01-01T00:00:00Z', reason } }; },
  unlock(index = 0) { rows[index] = { ...rows[index], locked: null }; },
  // Changes what the roster says about one student, as it would after a heartbeat: fields of the row, and of its presence and focus.
  rowPatch(index, { presence, ...fields }) {
    rows[index] = { ...rows[index], ...fields };
    if (presence) { const { focus, ...rest } = presence; rows[index].presence = { ...rows[index].presence, ...rest, focus: { ...rows[index].presence.focus, ...focus } }; }
  },
  // Someone tried to open the account of the student at `index` while it was open on that student's computer.
  // What the application says it found on a student's computer: a list of { kind, name, detail }; none says it found nothing.
  remoteFound(index = 0, found = []) { rows[index] = { ...rows[index], presence: { ...rows[index].presence, remote: found } }; },
  loginRefused(index = 0, count = 1, addr = '10.0.9.9', at = '2035-01-01T00:00:50Z') { rows[index] = { ...rows[index], login_gate: { refusals: count, last_refused_at: at, last_refused_addr: addr, released_at: null } }; },
  // The student's next login was accepted: the report and any release it waited for are over.
  loggedIn(index = 0) { rows[index] = { ...rows[index], login_gate: null }; },
  releaseFails(value) { releaseFails = value; }, unlockFails(value) { unlockFails = value; },
  settings(value) { settings = { ...settings, ...value }; },
  settingsFails(value) { settingsFails = value; },
  settingsStale() { settingsStale = true; } };

// The exam preview dialog's fakes (owner decision 2026-10-23): the previewed calculator evaluates with canned
// results; the wiring is what the tests check. PreviewExam('no-calc') previews an exam without a calculator.
let previewExam = null;
export async function PreviewExam(examID) {
  record('PreviewExam');
  previewExam = examID;
  if (examID === 'missing') throw Error('not found');
  const entry = exams.find(item => item.exam_id === examID) ?? {};
  return {
    exam_id: examID, title: entry.title ?? 'Preview exam', navigation: entry.navigation ?? 'free',
    content: structuredClone(sampleContent),
    calculator: entry.tools?.calculator?.enabled ? { ...entry.tools.calculator } : null,
  };
}
export async function DiscardPreview() { record('DiscardPreview'); previewExam = null; }
export async function CalcAllowedFunctions() {
  record('CalcAllowedFunctions');
  if (!previewExam || previewExam === 'no-calc') return [];
  return ['abs', 'acos', 'asin', 'atan', 'atan2', 'cbrt', 'ceil', 'cos', 'e', 'exp', 'factorial', 'floor', 'ln', 'log', 'log10', 'mod', 'nand', 'nor', 'pi', 'rol', 'round', 'ror', 'sin', 'sinh', 'cosh', 'tanh', 'sqrt', 'tan'].sort();
}
export async function CalcEvaluate(input, angleMode) {
  record('CalcEvaluate');
  if (!previewExam || previewExam === 'no-calc') throw Error('The calculator is not available.');
  if (input.trim() === 'log(8)') return { ok: false, code: 'ARITY' };
  const canned = { 'sin(30)': '0.5', '2+3*4': '14' }[input.trim()];
  if (canned) return { ok: true, display: canned };
  return { ok: false, code: 'SYNTAX' };
}
export async function CalcEvaluateInt(input, word, signedMode) {
  record('CalcEvaluateInt');
  if (!previewExam || previewExam === 'no-calc') throw Error('The calculator is not available.');
  if (/^\d+$/.test(input.trim()) && BigInt(input.trim()) < (1n << BigInt(word))) {
    const bits = BigInt(input.trim());
    return { ok: true, unsigned: input.trim(),
      signed: (bits >= (1n << BigInt(word - 1)) ? bits - (1n << BigInt(word)) : bits).toString(10),
      hex: '0x' + bits.toString(16).toUpperCase().padStart(word / 4, '0'),
      octal: bits.toString(8).padStart(Math.ceil(word / 3), '0'),
      binary: bits.toString(2).padStart(word, '0'), bits: input.trim(), carry: false, overflow: false };
  }
  return { ok: false, code: 'SYNTAX' };
}
export async function CalcInspect(input, format, direction) {
  record('CalcInspect');
  if (!previewExam || previewExam === 'no-calc') throw Error('The calculator is not available.');
  const text = input.trim();
  const canned = direction === 'decode' ? { 'binary16': { '0x3C00': '0x3C00' } }[format]?.[text] : { 'binary16': { '1.0': '0x3C00' }, 'bfloat16': { '1.0': '0x3F80' } }[format]?.[text];
  if (canned) return { ok: true, format, bits: canned, sign: '0', exponent_field: '15', unbiased_exponent: '0', mantissa_field: '0', class: 'normal', value: '1', rounded: false };
  return { ok: false, code: 'SYNTAX' };
}
// The session-logging calls are the student host's; the preview has none, but the shared component may call
// them optionally, so the stand-in offers no-ops.
export async function CalcOpened() { record('CalcOpened'); }
export async function CalcClosed() { record('CalcClosed'); }
export async function CalcModeChanged() { record('CalcModeChanged'); }
export async function CalcTabChanged() { record('CalcTabChanged'); }
export async function CalcConvertFraction(input) {
  record('CalcConvertFraction');
  if (!previewExam || previewExam === 'no-calc') throw Error('The calculator is not available.');
  const canned = { '10.625': { binary: '1010.101', octal: '12.5', hex: 'A.A' } }[input.trim()];
  if (canned) return { ok: true, ...canned };
  return { ok: false, code: 'SYNTAX' };
}
// The release the build stamps into the binary (the real one comes from -ldflags).
// Not recorded: like Snapshot, it is a read the page makes on its own, and the tests that list native calls mean the proctor's actions.
export async function Version() { return 'v0.15.0-test'; }

export async function WorkspaceSession(id) {
  calls.workspace = calls.workspace ?? [];
  calls.workspace.push({ call: 'WorkspaceSession', id });
  if (!workspaceData || workspaceData.session.session_id !== id) throw new Error('Requested record or image is unavailable, missing or purged.');
  return structuredClone(workspaceData.session);
}
export async function WorkspaceTree(kind, id) {
  calls.workspace.push({ call: 'WorkspaceTree', kind, id });
  if (workspaceReadFails) throw new Error(workspaceReadFails);
  const entries = workspaceData?.trees?.[`${kind}:${id}`];
  if (!entries) throw new Error('Requested record or image is unavailable, missing or purged.');
  return structuredClone(entries);
}
export async function WorkspaceFile(kind, id, path) {
  calls.workspace.push({ call: 'WorkspaceFile', kind, id, path });
  const file = workspaceData?.files?.[`${kind}:${id}:${path}`];
  if (!file) throw new Error('Requested record or image is unavailable, missing or purged.');
  return structuredClone(file);
}
// A picture of the workspace, in workspaceData.pictures by "kind:id:path": { path, size, data } with its bytes in base64.
export async function WorkspacePicture(kind, id, path) {
  calls.workspace.push({ call: 'WorkspacePicture', kind, id, path });
  const picture = workspaceData?.pictures?.[`${kind}:${id}:${path}`];
  if (!picture) throw new Error('Requested record or image is unavailable, missing or purged.');
  return structuredClone(picture);
}
export async function WorkspaceTranscript(id) {
  calls.workspace.push({ call: 'WorkspaceTranscript', id });
  const text = workspaceData?.casts?.[id];
  if (text === undefined) throw new Error('Requested record or image is unavailable, missing or purged.');
  return text;
}
// Grading (Phase 6): the runs of the first student, newest first, in workspaceData.gradings = { todos, runs }; a run carries what the
// detail shows (results, stdout, stderr), and the list leaves the output out, as the server's does.
let gradeExamResult = { queued: [1, 2], skipped: [] };
let gradeFailure = '';
const gradingRuns = () => workspaceData?.gradings?.runs ?? null;
export async function WorkspaceGradings(id) {
  calls.workspace = calls.workspace ?? [];
  calls.workspace.push({ call: 'WorkspaceGradings', id });
  if (!workspaceData || workspaceData.session.session_id !== id) throw new Error('Requested record or image is unavailable, missing or purged.');
  const gradings = workspaceData.gradings;
  return { session_id: id, todos: structuredClone(gradings?.todos ?? []), gradings: (gradings?.runs ?? []).map(({ stdout, stderr, stdout_truncated, stderr_truncated, ...rest }) => structuredClone(rest)) };
}
export async function WorkspaceGrading(id) {
  calls.workspace.push({ call: 'WorkspaceGrading', id });
  const run = gradingRuns()?.find(item => item.id === id);
  if (!run) throw new Error('Requested record or image is unavailable, missing or purged.');
  return structuredClone(run);
}
export async function GradeStudent(sessionId, submissionId) {
  calls.workspace.push({ call: 'GradeStudent', sessionId, submissionId });
  if (gradeFailure) throw new Error(gradeFailure);
  const runs = workspaceData.gradings.runs;
  const id = Math.max(0, ...runs.map(run => run.id)) + 1;
  runs.unshift({ id, submission: submissionId || workspaceData.session.submissions.at(-1).id, state: 'queued', failure: '', failure_text: '', queued_at: '2035-01-01T22:25:00Z', confirmed: false, results: [], stdout: '', stderr: '', skipped: [] });
  return id;
}
export async function GradeExam(sessionIds) {
  calls.workspace = calls.workspace ?? [];
  calls.workspace.push({ call: 'GradeExam', sessionIds });
  if (gradeFailure) throw new Error(gradeFailure);
  return structuredClone(gradeExamResult);
}
export async function ConfirmGrading(id, confirm) {
  calls.workspace.push({ call: 'ConfirmGrading', id, confirm });
  if (gradeFailure) throw new Error(gradeFailure);
  const runs = gradingRuns();
  const run = runs?.find(item => item.id === id);
  if (!run || (confirm && run.state !== 'done')) throw new Error('The server refused the change: only a run that is done can be confirmed.');
  if (confirm) for (const other of runs) other.confirmed = other.id === id;
  else run.confirmed = false;
}
export async function SaveWorkspaceZip(sessionId, submissionId) { calls.workspace.push({ call: 'SaveWorkspaceZip', sessionId, submissionId }); return saveCancelled ? '' : `${workspaceSavePath}-files.zip`; }
export async function SaveWorkspaceReport(sessionId) { calls.workspace.push({ call: 'SaveWorkspaceReport', sessionId }); return saveCancelled ? '' : `${workspaceSavePath}-report.md`; }
export async function SaveWorkspaceGrades(examId) { calls.workspace = calls.workspace ?? []; calls.workspace.push({ call: 'SaveWorkspaceGrades', examId }); if (gradeFailure) throw new Error(gradeFailure); return saveCancelled ? '' : `${workspaceSavePath}-grades.csv`; }
let workspaceBatchResult = { cancelled: true };
let workspaceBatchHold = null;
let releaseWorkspaceBatch;
export async function DownloadWorkspaceBatch(examId, server, kind, overwrite) {
  calls.workspace = calls.workspace ?? [];
  calls.workspace.push({ call: 'DownloadWorkspaceBatch', examId, server, kind, overwrite });
  await workspaceBatchHold;
  return structuredClone(workspaceBatchResult);
}
export function WorkspaceDownloadProgress() { return { done: 1, total: 3 }; }
Object.assign(window.ProctorHarness, {
  workspaceBatch(result, hold = false) {
    workspaceBatchResult = result;
    workspaceBatchHold = hold ? new Promise(resolve => { releaseWorkspaceBatch = resolve; }) : null;
  },
  releaseWorkspaceBatch() { releaseWorkspaceBatch?.(); },
  // Makes the monitored exam a workspace exam: `roster` is what the dashboard reads with the sessions; `data` is what the review window
  // reads of the first student's workspace (session, trees by "kind:id", files by "kind:id:path", transcripts by terminal id).
  workspace(roster, data = null) { workspaceRoster = roster; workspaceData = data; },
  workspaceRoster(roster) { workspaceRoster = roster; },
  workspaceReadFails(message) { workspaceReadFails = message; },
  // What the next request to grade the class answers, what makes a grading call fail, and a change to a run (a run that ends).
  gradeExamResult(value) { gradeExamResult = value; },
  gradeFails(message) { gradeFailure = message; },
  gradingRun(id, change) { Object.assign(gradingRuns().find(run => run.id === id), change); },
});

// Importing a workspace package and building its own image (Phase 7). The exams of the catalog carry kind, todos and image, as the server's
// do; `imageDetail` has what only the image dialog reads: the builds of an exam and their logs. A build does not move by itself: the test
// moves it with the harness, so what the dialog shows at each step is the test's to check.
let importWorkspaceFails = '';
let buildFailure = '';
let imageReadFails = '';
const imageDetail = {};
const IMAGE_DIGEST = 'sha256:baac8cde6b9011521f80a878fc8fc475f9cf173da0ee274c2c0d316a9715cbb9';
calls.workspaceImport = { chosen: [], imported: [], discarded: 0, builds: [], reads: [], buildReads: [] };
const examById = id => exams.find(item => item.exam_id === id);
const buildOf = (id, state, extra = {}) => ({ build_id: id, state, failure: '', message: '', cached: false, rebuild: false, hash: state === 'ok' ? '0123456789abcdef' : '', base_name: 'cbe/cpp20', base_digest: IMAGE_DIGEST, warnings: [],
  live: false, log_from: 0, log_next: 0, step: 0, steps: 0, step_text: '', last_output_at: null,
  duration_ms: state === 'ok' || state === 'failed' ? 3600 : 0, queued_at: AT, started_at: state === 'queued' ? null : AT, finished_at: state === 'ok' || state === 'failed' ? AT : null, log: '', ...extra });
// The state of an exam's image as the server's view says it, from the exam's entry and its builds.
function imageView(id, withLog, logFrom = 0) {
  const entry = examById(id);
  if (!entry?.image) throw new Error('Requested record or image is unavailable, missing or purged.');
  const detail = imageDetail[id] ?? { builds: [] };
  const builds = detail.builds.map(({ log, ...rest }) => structuredClone(rest));
  const latest = detail.builds[0];
  const build = latest ? structuredClone(withLog ? latest : { ...latest, log: '' }) : null;
  // A build that is waiting or going has its log read from an offset, with where it is, as the server's does; one that has ended has all of it.
  if (build && (build.state === 'queued' || build.state === 'running')) {
    const text = latest.log ?? '';
    const from = logFrom >= 0 && logFrom <= text.length ? logFrom : 0;
    Object.assign(build, { live: true, log: withLog ? text.slice(from) : '', log_from: withLog ? from : 0, log_next: withLog ? text.length : 0 });
  } else if (build) {
    Object.assign(build, { live: false, log_from: 0, log_next: build.log.length });
  }
  return { exam_id: id, state: entry.image.state, image: entry.image.image, ...(entry.image.own_base ? { own_base: true } : {}), present: entry.image.state === 'ready' ? true : null, ready: entry.image.ready, build, builds };
}
// Changes the state of an exam's image in the catalog to match its latest build.
function settleImage(id) {
  const entry = examById(id);
  const detail = imageDetail[id];
  const latest = detail.builds[0];
  const good = detail.builds.some(item => item.state === 'ok');
  entry.image = { exam_id: id, state: { queued: 'queued', running: 'building', ok: 'ready', failed: 'failed' }[latest.state], image: entry.image.image, own_base: entry.image.own_base, ready: good, build: structuredClone({ ...latest, log: '' }), builds: [] };
}
export async function ImportWorkspaceExam(classId, selectionId, pin) {
  const file = consumeExamImport(classId, selectionId, 'workspace');
  calls.workspaceImport.imported.push({ classId, pin });
  if (importWorkspaceFails) throw new Error(importWorkspaceFails);
  const id = '88888888-8888-4888-8888-888888888888';
  const image = { exam_id: id, state: file.own_image ? 'not_built' : 'none', image: file.image, ready: !file.own_image, build: null, builds: [] };
  exams = [{ exam_id: id, class_id: classId, title: file.title, exercise_count: 0, navigation: 'free', duration_seconds: file.duration_seconds, grace_seconds: 120, min_volume_percent: 80, created_at: AT, opens_at: null, closes_at: null, ends_at: null,
    extra_grace_seconds: 0, total_sessions: 0, kind: 'workspace', todos: file.todos.length, image }, ...exams];
  imageDetail[id] = { builds: [] };
  return { exam_id: id };
}
// The room for workspaces (SLOT-5). A server that does not tell of it is the default, so that the dashboard shows no card.
let room = { supported: false, uses: [] };
export async function WorkspaceRoom() {
  return structuredClone(room);
}
// A removal takes the container out of the room's list and counts, as the server's next answer would.
let removal = { outcomes: {}, delay: 0, asked: [] };
export async function RemoveWorkspaceContainer(session) {
  removal.asked.push(session);
  if (removal.delay) await new Promise(resolve => setTimeout(resolve, removal.delay));
  const gone = room.unused.find(item => item.session === session);
  const outcome = removal.outcomes[session] ?? (gone?.kind === 'worked' ? 'saved' : 'removed');
  if (outcome instanceof Object && outcome.fail) throw new Error(outcome.fail);
  if (outcome instanceof Object) return { outcome: 'kept', reason: outcome.reason };
  if (gone) {
    const share = gone.kind === 'leftover' ? room.leftover : room.failed;
    share.containers--; share.memory_mb -= gone.memory_mb;
    room = { ...room, committed_mb: room.committed_mb - gone.memory_mb, free: room.free + gone.memory_mb / room.memory_mb, unused: room.unused.filter(item => item !== gone) };
  }
  return { outcome, reason: '' };
}
export async function ExamImage(id, withLog, logFrom) {
  calls.workspaceImport.reads.push({ id, withLog, logFrom });
  if (imageReadFails) throw new Error(imageReadFails);
  return imageView(id, withLog, logFrom);
}
export async function BuildExamImage(id, rebuild) {
  calls.workspaceImport.builds.push({ id, rebuild });
  if (buildFailure) throw new Error(buildFailure);
  const detail = imageDetail[id] ?? (imageDetail[id] = { builds: [] });
  if (detail.builds[0] && (detail.builds[0].state === 'queued' || detail.builds[0].state === 'running')) throw new Error('The server refused: this exam’s image is already waiting to be built or being built');
  detail.builds.unshift(buildOf(Math.max(0, ...detail.builds.map(item => item.build_id)) + 1, 'queued', { rebuild }));
  settleImage(id);
  return imageView(id, false);
}
export async function ExamImageBuild(id, buildId) {
  calls.workspaceImport.buildReads.push({ id, buildId });
  const found = imageDetail[id]?.builds.find(item => item.build_id === buildId);
  if (!found) throw new Error('Requested record or image is unavailable, missing or purged.');
  return structuredClone(found);
}
Object.assign(window.ProctorHarness, {
  // The package selected by the next import picker, and failure switches for workspace uploads and builds.
  workspacePackage(value) { nextImportFile = value ? { format: 'workspace', preview: value } : null; },
  importWorkspaceFails(message) { importWorkspaceFails = message; },
  buildFails(message) { buildFailure = message; },
  imageReadFails(message) { imageReadFails = message; },
  workspaceRoom(value) { room = value; },
  // How removals go: by session, the outcome the server answers ('removed' unless said), an Error it fails with, or a delay.
  removals(outcomes = {}, delay = 0) { removal = { outcomes, delay, asked: [] }; },
  removalsAsked() { return removal.asked; },
  // Makes an exam a workspace exam with an image in a state, and the builds it has (newest first, with their logs).
  workspaceExam(id, { state = 'not_built', ready = false, todos = 2, builds = [], image = 'cbe/cpp20', own_base = false } = {}) {
    const entry = examById(id);
    entry.kind = 'workspace'; entry.todos = todos; entry.exercise_count = 0;
    imageDetail[id] = { builds: builds.map(item => buildOf(item.build_id, item.state, item)) };
    entry.image = { exam_id: id, state, image, own_base, ready, build: imageDetail[id].builds[0] ? { ...imageDetail[id].builds[0], log: '' } : null, builds: [] };
  },
  // The exam's student work was erased already.
  erasedWork(id) { examById(id).erased_at = '2035-01-03T12:00:00Z'; },
  // A change to the latest build of an exam (a build that goes on, ends, or fails) and what the catalog then says.
  imageBuild(id, change) {
    const detail = imageDetail[id];
    Object.assign(detail.builds[0], change);
    const entry = examById(id);
    const latest = detail.builds[0];
    entry.image = { ...entry.image, state: { queued: 'queued', running: 'building', ok: 'ready', failed: 'failed' }[latest.state], ready: detail.builds.some(item => item.state === 'ok'), build: { ...latest, log: '' } };
  },
});
