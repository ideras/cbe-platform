// Turns a page of a session's history into table rows. A focus loss and the return that ends it become one "away" row
// with its duration; everything else is one row per record. Client-supplied details are untrusted text: they are only
// ever shown as text, never as markup.
import { localTime, parseTime } from './dates.js';
import { vmLabel } from './roster.js';

const labels = {
  login: 'Logged in', app_started: 'Application started', app_closed: 'Application closed', grace_started: 'Grace period started',
  network_gap: 'Network gap', network_connected: 'Network connected', network_reconnected: 'Network back', connection_changed: 'Connection changed',
  capture_ready: 'Screenshot test passed', capture_failed: 'Screenshot capture failed', capture_restored: 'Screenshot capture restored', capture_health: 'Screenshot status', remote_changed: 'Remote access',
  submitted: 'Submitted', force_submitted: 'Force-submitted', focus_lost: 'Left the exam window', focus_regained: 'Back in the exam window', marker: 'Marker',
  login_refused: 'Login refused', login_released: 'Next login allowed',
  locked: 'Exam locked', unlocked: 'Exam unlocked', grace_extended: 'Grace extended', end_time_changed: 'End time changed',
  calc_opened: 'Calculator opened', calc_closed: 'Calculator closed', calc_mode_changed: 'Calculator mode changed', calc_tab_changed: 'Calculator tab changed',
  calc_evaluated: 'Calculator evaluated', calc_inspected: 'IEEE 754 inspected',
  // Workspace exams: what the student did in their workspace, written by the server as it happened.
  'workspace.opened': 'Workspace opened', 'workspace.disconnected': 'Workspace disconnected', 'workspace.submitted': 'Workspace submitted', 'workspace.agent_restarted': 'Workspace restarted',
  'file.saved': 'File saved', 'file.created': 'File created', 'file.renamed': 'File renamed', 'file.deleted': 'File deleted', 'pty.opened': 'Terminal opened', 'pty.closed': 'Terminal closed',
  'run.started': 'Run or Check ended', 'todo.set': 'TODO changed', 'paste.blocked': 'Paste blocked',
};

/** The table's filter groups. */
export const groups = [
  { id: 'answers', label: 'Answers' },
  { id: 'focus', label: 'Focus' },
  { id: 'network', label: 'Network' },
  { id: 'calculator', label: 'Calculator' },
  { id: 'workspace', label: 'Workspace' },
  { id: 'other', label: 'Other' },
];

/** Whether an event is one of a workspace's (the server writes them: docs/workspace, Phase 5). */
export function isWorkspaceEvent(type) {
  return type.startsWith('workspace.') || type.startsWith('file.') || type.startsWith('pty.') || type.startsWith('run.') || type === 'todo.set' || type === 'paste.blocked';
}

/** What a workspace row reads. The details are the server's, from what the student's application did: paths and sizes, never the text
 *  of a file or of a paste. They are only shown as text. */
export function workspaceDetail(type, detail) {
  const d = detail ?? {};
  const signed = n => (n > 0 ? `+${n}` : String(n));
  switch (type) {
    case 'file.saved': return `${d.path} · ${d.bytes} bytes${Number.isFinite(d.delta_bytes) ? ` (${signed(d.delta_bytes)})` : ''}`;
    case 'file.created': return `${d.path}${d.dir ? ' (folder)' : ''}`;
    case 'file.renamed': return `${d.path} → ${d.to}`;
    case 'file.deleted': return `${d.path}`;
    case 'pty.opened': return `${{ shell: 'terminal', run: 'Run', check: 'Check' }[d.kind] ?? d.kind ?? 'terminal'} ${d.id}`;
    case 'pty.closed': return `terminal ${d.id}`;
    case 'run.started': return `${d.which === 'check' ? 'Check' : 'Run'} ended with code ${d.exit_code ?? 'unknown'}`;
    case 'todo.set': return `${d.id} marked ${d.done ? 'done' : 'not done'} (self-reported)`;
    case 'paste.blocked': return `Blocked a paste into the ${d.target} (${d.bytes} bytes)`;
    case 'workspace.submitted': return `${d.final ? 'Final submission' : 'Save pressed'} · snapshot ${d.snapshot} · ${d.files} files`;
    default: return '';
  }
}

export function label(type) { return labels[type] ?? type.replaceAll('_', ' '); }

/** "45 s", "2 min 30 s", "1 h 4 min". */
export function duration(ms) {
  if (ms == null) return 'unknown';
  const seconds = Math.round(ms / 1000);
  if (seconds < 60) return `${seconds} s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return seconds % 60 ? `${minutes} min ${seconds % 60} s` : `${minutes} min`;
  return `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

function group(type) {
  if (type === 'focus_lost' || type === 'focus_regained') return 'focus';
  if (type.startsWith('network_') || type === 'connection_changed') return 'network';
  if (type.startsWith('calc_')) return 'calculator';
  if (isWorkspaceEvent(type)) return 'workspace';
  return 'other';
}

const OFF_SCREEN = 'The student\'s session was not the one on screen';
// What each reason the application gives says. An application that gives none was a Linux one from before the reasons, which
// could only name a text console or another user.
const sessionNotes = {
  other_console: `${OFF_SCREEN}: a text console or another user.`,
  other_session: `${OFF_SCREEN}: another user\'s session was, or (on Windows) a remote connection took the session over.`,
};

/** What an absence says about the student's session, from the reports that made it (the loss, and the return when there is one):
 *  nothing when the session was not part of it. The application's reason is its own word, so one this page does not know is
 *  still shown as the session being off screen. */
function sessionOffScreenNote(...reports) {
  const reason = reports.map(report => report?.detail?.client?.session_reason).find(value => typeof value === 'string' && value);
  if (reason) return sessionNotes[reason] ?? `${OFF_SCREEN}.`;
  return reports.some(report => report?.detail?.client?.source === 'session_inactive') ? sessionNotes.other_console : undefined;
}

/** What a remote_changed report says: what the student application found that shows the computer is watched or controlled from
 *  elsewhere, or that it found nothing any more. The names are the application's own word, so they are only ever shown as text. */
export function remoteDetail(detail) {
  const active = Array.isArray(detail?.client?.active) ? detail.client.active : [];
  const names = active.filter(item => item && typeof item.name === 'string' && item.name)
    .map(item => item.kind === 'virtual_machine' ? `a virtual machine (${vmLabel(item)})` : item.kind === 'remote_session' ? (item.detail ? `Remote Desktop session from ${item.detail}` : 'Remote Desktop session') : item.name);
  return names.length ? `Found on the student's computer: ${names.join(', ')}.` : 'Nothing found any more: no Remote Desktop session, no remote-control software and no virtual machine.';
}
/** The title of a remote_changed row: what was found, as far as the kinds go (a virtual machine is not remote access). */
export function remoteTitle(detail) {
  const active = (Array.isArray(detail?.client?.active) ? detail.client.active : []).filter(item => item && typeof item.name === 'string' && item.name);
  const vm = active.some(item => item.kind === 'virtual_machine');
  const access = active.some(item => item.kind !== 'virtual_machine');
  return vm && access ? 'Remote access and virtual machine' : vm ? 'Virtual machine' : 'Remote access';
}

/** What the lock rows say: the reason of a lock, and the reason and time given back of an unlock. recordedAt is when the server
 *  made the record: a lock the student asked for while the server was out of reach began earlier, and the row says so. */
export function lockDetail(type, detail, recordedAt) {
  if (type === 'locked') {
    const reason = detail?.reason === 'no_contact' ? 'no contact' : detail?.reason === 'network' ? 'the student asked to lock the exam to change network' : 'away from the exam window';
    const source = detail?.source === 'client' ? 'the student application' : 'the server';
    // A lock the student asked for says which of the allowed requests it is, so a student past the limit stands out.
    const request = detail?.request > 0 ? ` Request ${detail.request} of ${detail.limit} allowed${detail.request > detail.limit ? ': over the limit' : ''}.` : '';
    const asked = parseTime(detail?.since), recorded = parseTime(recordedAt);
    const before = asked && recorded ? recorded - asked : 0;
    // Who made the lock decides how it reads: the student asked for the one to change network, the application made the other.
    const maker = detail?.reason === 'network' ? 'The student asked for it' : 'The application locked it';
    const earlier = before >= 2000 ? ` ${maker} at ${localTime(detail.since)}, ${duration(before)} before the server heard of it.` : '';
    return `Locked: ${reason} (seen by ${source}).${request}${earlier}`;
  }
  if (type === 'unlocked') {
    const extended = detail?.extended_ms > 0 ? ` ${duration(detail.extended_ms)} given back.` : ' No time given back.';
    return `Unlocked by the proctor: ${detail?.operator_reason || 'no reason recorded'}.${extended}`;
  }
  return '';
}

/** The programmer panel's settings of a row, which reproduce its result: "8 bits, signed". The input base
 *  (removed 2026-11-08) is shown only for the rows of older exams that logged one: "8 bits, hex, signed". */
function panel(d) {
  const base = d.input_base ? `, ${d.input_base}` : '';
  const signedness = d.signed === true ? ', signed' : d.signed === false ? ', unsigned' : '';
  return d.word_size ? `${d.word_size} bits${base}${signedness}` : '';
}

/** The programmer tab ids the student app logs, named as the student sees them; an unknown id is shown as sent. */
const programmerTabs = { keypad: 'Keypad', ieee754: 'IEEE 754', fraction: 'Radix Point' };
const tabLabel = id => (Object.hasOwn(programmerTabs, id) ? programmerTabs[id] : id ?? '?');

function calcEvaluation(d) {
  const outcome = d.ok === true ? `= ${d.display}` : `→ ${d.code}`;
  const context = d.angle_mode ? ` (${d.angle_mode})` : d.word_size ? ` (${panel(d)})` : '';
  return `${d.view === 'fraction' ? 'radix point: ' : ''}${d.expression} ${outcome}${context}`;
}

function calcInspection(d) {
  if (!d.format) return '';
  const settings = panel(d);
  return `${d.direction ? `${d.direction} ` : ''}${d.input} → ${d.ok ? d.bits : d.code} (${d.format}${settings ? `; ${settings}` : ''})`;
}

/** What a calculator row reads (plan Phases 4 and 6A): "sin(30) = 0.5 (deg)", "log(8) → ARITY",
 *  "radix point: 10.625 = 1010.101 (32 bits, dec, signed)", "encode 1.0 → 0x3C00 (binary16; 32 bits, dec, signed)".
 *  Client-supplied details are untrusted text and are only shown as text. */
export function calcDetail(type, detail) {
  const d = detail?.client ?? {};
  switch (type) {
    case 'calc_evaluated': return calcEvaluation(d);
    case 'calc_inspected': return calcInspection(d);
    case 'calc_opened': return d.mode ? `mode: ${d.mode}` : '';
    case 'calc_closed': return d.mode ? `open for ${duration(d.open_ms)} · ${d.mode}` : '';
    case 'calc_mode_changed': return d.from || d.to ? `${d.from ?? '?'} → ${d.to ?? '?'}` : '';
    case 'calc_tab_changed': return d.from || d.to ? `${tabLabel(d.from)} → ${tabLabel(d.to)}` : '';
    default: return '';
  }
}

function answered(answers) {
  const values = Object.values(answers);
  return { filled: values.filter(text => text.trim() !== '').length, total: values.length };
}

function focusReturns(items) {
  const returns = new Map();
  for (const item of items) {
    const lost = item.event?.event_type === 'focus_regained' ? item.event.detail?.focus_lost_event_log_id : null;
    if (Number.isSafeInteger(lost)) returns.set(lost, item);
  }
  return returns;
}

function answerRow(item, finalVersionId) {
  const version = item.answer_version;
  return { id: item.id, at: item.occurred_at, group: 'answers', kind: 'answers', title: 'Answers saved', final: version.version_id === finalVersionId,
    version, ...answered(version.answers), images: [] };
}

function describeFocusReturn(row, detail) {
  row.duration = detail?.unfocused_duration_ms;
  row.beyond = detail?.threshold_exceeded === true;
}

function describeAbsence(row, back) {
  row.kind = 'away';
  if (back) {
    row.until = back.occurred_at;
    describeFocusReturn(row, back.event.detail);
    row.details.push(back.event);
  }
  // The window may have kept its focus, which it cannot tell: the student switched to a text console or to another user. Either
  // report of the absence can say what took the session off screen, as the window may have lost its focus first.
  const sessionNote = sessionOffScreenNote(row.event, back?.event);
  if (sessionNote) row.note = sessionNote;
}

function refusedLoginNote(detail) {
  const address = detail?.remote_addr ? ` (${detail.remote_addr})` : '';
  const wait = Number.isFinite(detail?.retry_after_s) ? ` The session was assumed open for ${detail.retry_after_s} s more.` : '';
  return `Another computer${address} tried to open this account while it was open.${wait}`;
}

function describeEvent(row) {
  const { event_type: type, detail } = row.event;
  switch (type) {
    case 'focus_regained':
      describeFocusReturn(row, detail);
      break;
    case 'locked':
    case 'unlocked':
      row.note = lockDetail(type, detail, row.at);
      // The application takes screenshots while a lock the student asked for lasts, so its row says when there are none.
      row.expectsImages = type === 'locked' && (detail?.reason === 'network' || detail?.reason === 'no_contact');
      break;
    case 'remote_changed':
      row.note = remoteDetail(detail);
      row.title = remoteTitle(detail);
      break;
    case 'capture_failed':
      // A screen cannot be captured while another user's session has it: when the application says that was the case, it is why.
      if (detail?.client?.session_reason) row.note = 'The student\'s session was not the one on screen, so the screens could not be captured.';
      break;
    case 'login':
      if (detail?.resumed) row.note = detail.released ? 'Resumed the session after a proctor allowed the login.' : 'Resumed the session.';
      break;
    case 'login_refused':
      row.note = refusedLoginNote(detail);
      break;
    case 'login_released':
      row.note = `A proctor allowed the next login: ${detail?.operator_reason || 'no reason recorded'}.`;
      break;
    case 'grace_extended':
      row.note = `${duration(detail?.extended_ms)} added (${detail?.scope}): ${detail?.operator_reason ?? ''}`;
      break;
    case 'end_time_changed':
      row.note = detail?.ends_at ? `Ends ${new Date(detail.ends_at).toLocaleString()}` : 'End time cleared';
      break;
    default:
      if (type.startsWith('calc_')) row.note = calcDetail(type, detail);
      else if (isWorkspaceEvent(type)) row.note = workspaceDetail(type, detail);
  }
}

/** Rows for one history page, in its order. `finalVersionId` marks the designated final answer version. */
export function historyRows(items, finalVersionId) {
  const returns = focusReturns(items);
  const merged = new Set();
  const rows = [];
  for (const item of items) {
    if (item.kind === 'answer_version') {
      rows.push(answerRow(item, finalVersionId));
      continue;
    }
    if (merged.has(item.id)) continue;
    const event = item.event;
    const row = { id: item.id, at: item.occurred_at, group: group(event.event_type), kind: 'event', title: label(event.event_type), event, images: event.screenshots ?? [], details: [event] };
    if (event.event_type === 'focus_lost') {
      const back = returns.get(event.event_log_id);
      if (back) merged.add(back.id);
      describeAbsence(row, back);
    } else {
      describeEvent(row);
    }
    rows.push(row);
  }
  return rows;
}
