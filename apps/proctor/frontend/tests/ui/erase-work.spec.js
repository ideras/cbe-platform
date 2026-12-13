import { test, expect } from '@playwright/test';
import { connect, calls, examCard, examsPanel } from './helpers.js';

// Erasing the student work of a finished workspace exam. "Practice exam" (14 sessions, not published) is made a workspace exam.
const PRACTICE = '33333333-3333-4333-8333-333333333333';
const SESSION = '22222222-2222-4222-8222-222222222222';

async function open(page, prepare) {
  await connect(page, { openClass: 'Mathematics 10A' });
  await page.evaluate(id => window.ProctorHarness.workspaceExam(id, { state: 'ready', ready: true }), PRACTICE);
  if (prepare) await page.evaluate(prepare);
  return examCard(examsPanel(page), 'Practice exam');
}
const eraser = card => card.getByRole('button', { name: 'Erase student work of Practice exam…' });
const dialogOf = page => page.getByRole('dialog', { name: 'Erase student work' });
const eraseButton = dialog => dialog.locator('footer button[type=submit]');
const tick = dialog => dialog.getByText('I have downloaded what I want to keep.');
const nameField = dialog => dialog.getByLabel('Type the exam’s name, Practice exam');

test('erasing asks for the copies and the exam\'s name, keeps the safe choice in front and marks the card', async ({ page }) => {
  const card = await open(page, () => window.ProctorHarness.erase({ ungraded: 3, unconfirmed: 1 }));
  await eraser(card).click();
  const dialog = dialogOf(page);
  await expect(dialog).toContainText('Cannot be undone');
  // Without `compact` the Linux app's WebKitGTK stretches the dialog to the window's height; no browser here shows that.
  await expect(dialog).toHaveClass(/\bcompact\b/);
  await expect(dialog).toContainText('Practice exam · Mathematics 10A');
  await expect(dialog.getByRole('list', { name: 'What erasing does' })).toContainText('Grades and test results');
  await expect(dialog).toContainText('3 students have no grade.');
  await expect(dialog).toContainText('1 grade is not confirmed.');
  await expect(dialog.getByRole('button', { name: 'Keep files' })).toBeFocused();
  await expect(eraseButton(dialog)).toHaveText('Erase work of 14 students');
  await expect(eraseButton(dialog)).toBeDisabled();
  await expect(nameField(dialog)).toBeDisabled();

  await tick(dialog).click();
  await expect(nameField(dialog)).toBeFocused();
  await nameField(dialog).fill('Practice');
  await expect(eraseButton(dialog)).toBeDisabled();
  await nameField(dialog).fill('  practice   EXAM ');
  await expect(eraseButton(dialog)).toBeEnabled();
  // Unticking takes the typed name back.
  await tick(dialog).click();
  await expect(nameField(dialog)).toHaveValue('');
  await expect(eraseButton(dialog)).toBeDisabled();
  await tick(dialog).click();
  await nameField(dialog).fill('Practice exam');
  expect((await calls(page)).erase).toEqual([]);

  await eraseButton(dialog).click();
  await expect(dialog.getByRole('status')).toContainText('Student work erased');
  await expect(dialog).toContainText('14 students');
  await expect(dialog).toContainText('Your downloads and backups still hold student work.');
  expect((await calls(page)).erase).toEqual([{ examId: PRACTICE, students: 14, confirmed: true }]);
  await dialog.locator('footer').getByRole('button', { name: 'Close' }).click();
  await expect(card).toContainText('Work erased');
  await expect(eraser(card)).toHaveCount(0);
});

test('a refused erasure says why, reads the exam again and asks again', async ({ page }) => {
  const card = await open(page, () => window.ProctorHarness.erase({}, 0, 'The exam changed since you were shown it, so nothing was erased. Open the window again.'));
  await eraser(card).click();
  const dialog = dialogOf(page);
  await tick(dialog).click();
  await nameField(dialog).fill('Practice exam');
  await eraseButton(dialog).click();
  await expect(dialog.getByRole('alert')).toContainText('nothing was erased');
  await expect(tick(dialog)).toBeVisible();
  await expect(nameField(dialog)).toHaveValue('');
  await expect(eraseButton(dialog)).toBeDisabled();
  expect((await calls(page)).erasePreview).toHaveLength(2);
});

test('what stands in the way is listed, and nothing can be erased', async ({ page }) => {
  const card = await open(page, () => window.ProctorHarness.erase({ grading: 2, unsaved: 1 }));
  await eraser(card).click();
  const dialog = dialogOf(page);
  await expect(dialog.getByRole('alert')).toContainText('cannot be erased yet');
  await expect(dialog).toContainText('2 submissions being graded');
  await expect(dialog).toContainText('1 workspace not saved yet');
  await expect(eraseButton(dialog)).toHaveCount(0);
  await dialog.locator('footer').getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toBeHidden();
});

test('only a workspace exam that students took can be erased', async ({ page }) => {
  await connect(page, { openClass: 'Mathematics 10A' });
  const exams = examsPanel(page);
  await expect(examCard(exams, 'Practice exam').getByRole('button', { name: /^Delete exam/ })).toBeVisible();
  await expect(exams.getByRole('button', { name: /^Erase student work/ })).toHaveCount(0);
});

test('the review of an erased exam says its files are gone and keeps the history', async ({ page }) => {
  const data = { session: { session_id: SESSION, state: 'removed', agent_restarts: 0, done: {}, snapshots: [], submissions: [], terminals: [], erased_at: '2035-01-03T12:00:00Z' }, trees: {}, files: {}, casts: {} };
  await page.addInitScript(value => { window.__proctorFake = { ...window.__proctorFake, workspace: { roster: { students: [] }, data: value } }; }, data);
  await page.goto(`/#/review/${SESSION}`);
  const panel = page.getByRole('region', { name: 'Session review' });
  await expect(page.getByRole('tab', { name: /^History/ })).toBeVisible();
  for (const name of [/^Files/, /^Terminals/]) {
    await page.getByRole('tab', { name }).click();
    await expect(panel.getByRole('tabpanel')).toContainText('Files erased on');
    await expect(panel.getByRole('tabpanel')).toContainText('The grade, test results, events and screenshots are still here.');
  }
});

test('the monitoring window of an erased exam offers no downloads and no grading', async ({ page }) => {
  await page.goto('/#/monitoring');
  await expect(page.getByRole('table', { name: /All sessions/ })).toBeVisible();
  await page.evaluate(async () => {
    const api = await import('/tests/fake-api.js');
    window.ProctorHarness.erasedWork((await api.Snapshot()).exam_id);
    window.ProctorHarness.workspace({ students: [] });
  });
  const group = page.getByRole('group', { name: 'Workspace downloads' });
  await expect(group).toContainText('Off because this exam’s student work was erased');
  for (const button of await group.getByRole('button').all()) await expect(button).toBeDisabled();
  await page.getByRole('tab', { name: /^Grading/ }).click();
  await expect(page.getByRole('button', { name: 'Grade submissions…' })).toBeDisabled();
  await expect(page.getByRole('group', { name: 'Grading actions' })).toContainText('Grading is off');
});
