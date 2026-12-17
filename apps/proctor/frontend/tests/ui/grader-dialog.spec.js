import { test, expect } from '@playwright/test';
import { connect, calls, examCard, examsPanel } from './helpers.js';

// Replacing the grader of a workspace exam that is already in its class. "Practice exam" (14 sessions, not published) is made one.
const PRACTICE = '33333333-3333-4333-8333-333333333333';

async function open(page, choice = {}, options = {}) {
  await connect(page, { openClass: 'Mathematics 10A' });
  await page.evaluate(([id, choice, options]) => {
    window.ProctorHarness.workspaceExam(id, { state: 'ready', ready: true });
    window.ProctorHarness.grader(choice, options);
  }, [PRACTICE, choice, options]);
  await opener(page).click();
  return page.getByRole('dialog', { name: 'Replace grader' });
}
const opener = page => examCard(examsPanel(page), 'Practice exam').getByRole('button', { name: 'Replace grader of Practice exam…' });
const choose = dialog => dialog.getByRole('button', { name: 'Choose package…' });
const replace = dialog => dialog.locator('footer button[type=submit]');
const tick = dialog => dialog.getByRole('checkbox');
const asked = async (page, call) => (await calls(page)).grader.filter(item => item.call === call);

test('the grader is replaced with the one of the package chosen, after a tick, and the dialog says to grade again', async ({ page }) => {
  const dialog = await open(page);
  // Without `compact` the Linux app's WebKitGTK stretches the dialog to the window's height; no browser here shows that.
  await expect(dialog).toHaveClass(/\bcompact\b/);
  await expect(dialog).toContainText('Practice exam · Mathematics 10A');
  const plan = dialog.getByRole('list', { name: 'What replacing the grader does' });
  await expect(plan).toContainText('every grade there is, confirmed or not');
  await expect(plan).toContainText('Its instructions, starter project and image.');
  await expect(choose(dialog)).toBeFocused();
  await choose(dialog).click();

  await expect(dialog).toContainText('exam-2/grading · 4 files');
  await expect(dialog.getByLabel('Grades of the exam')).toContainText('8');
  await expect(replace(dialog)).toHaveText('Replace grader');
  await expect(replace(dialog)).toBeDisabled();
  await tick(dialog).check();
  // Another package asks for another tick, and a cancelled picker leaves the one there is.
  await dialog.getByRole('button', { name: 'Choose another…' }).click();
  await expect(tick(dialog)).not.toBeChecked();
  await tick(dialog).check();
  await page.evaluate(() => window.ProctorHarness.grader(null));
  await dialog.getByRole('button', { name: 'Choose another…' }).click();
  await expect(tick(dialog)).toBeChecked();
  await page.evaluate(() => window.ProctorHarness.grader({}));

  await replace(dialog).click();
  await expect(dialog.getByRole('status')).toHaveText('Grader replaced.');
  await expect(dialog).toContainText('8 students have grades from the earlier grader, 5 of them confirmed.');
  await expect(dialog).toContainText('A confirmed grade stands, in the reports too, until you confirm the new one.');
  expect(await asked(page, 'replace')).toEqual([{ call: 'replace', examId: PRACTICE, selectionId: 'grader-2', confirmed: true }]);

  await dialog.getByRole('button', { name: 'Open monitoring' }).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(async () => (await calls(page)).windows.map(item => item.name)).toContain('monitoring');
  expect((await calls(page)).select).toContain(PRACTICE);
});

test('after it is closed, the exam list says what is left to do', async ({ page }) => {
  const dialog = await open(page);
  await choose(dialog).click();
  await tick(dialog).check();
  await replace(dialog).click();
  await dialog.locator('footer').getByRole('button', { name: 'Close' }).click();
  await expect(examsPanel(page)).toContainText('The grader of “Practice exam” was replaced. Grade the class again in the monitoring window and confirm the new grades.');
  await expect(opener(page)).toBeFocused();
});

test('a package that does not fit the exam cannot be used, and says why', async ({ page }) => {
  const dialog = await open(page, { title: 'Lab 2', problems: ['the exam has the TODO item "a" and the package does not', 'the package has the TODO item "b" and the exam does not'] });
  await choose(dialog).click();
  await expect(dialog.getByRole('alert')).toContainText('This package cannot grade the exam.');
  await expect(dialog.getByRole('alert').getByRole('listitem')).toHaveCount(2);
  await expect(replace(dialog)).toHaveCount(0);

  await page.evaluate(() => window.ProctorHarness.grader({ same: true }));
  await dialog.getByRole('button', { name: 'Choose again…' }).click();
  await expect(dialog).toContainText('The exam already has this grader.');
  await expect(replace(dialog)).toHaveCount(0);

  // One that fits can still be a mistake: another title and a run that is going are said, and the server decides.
  await page.evaluate(() => window.ProctorHarness.grader({ title: 'Lab 2', running: 1 }));
  await dialog.getByRole('button', { name: 'Choose again…' }).click();
  await expect(dialog).toContainText('The package’s title is Lab 2 and this exam’s is Practice exam.');
  await expect(dialog).toContainText('1 grading is waiting or running.');
  await expect(replace(dialog)).toBeVisible();

  await page.evaluate(() => window.ProctorHarness.grader({ fails: 'The server does not have this exam, or it is too old to replace a grader. Update the server.' }));
  await dialog.getByRole('button', { name: 'Choose another…' }).click();
  await expect(dialog.getByRole('alert')).toContainText('too old to replace a grader');
});

test('a refusal is said and can be tried again; closing forgets the package', async ({ page }) => {
  const dialog = await open(page, { has_grader: false, graded: 0, confirmed: 0 }, { refused: 'The server refused the change: a grading of this exam is waiting or running.' });
  await choose(dialog).click();
  await expect(replace(dialog)).toHaveText('Add grader');
  await tick(dialog).check();
  await replace(dialog).click();
  await expect(dialog.getByRole('alert')).toContainText('waiting or running');
  await expect(tick(dialog)).not.toBeChecked();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => asked(page, 'discard')).toEqual([{ call: 'discard', selectionId: 'grader-1' }]);

  await page.evaluate(() => window.ProctorHarness.grader({ has_grader: false, graded: 0, confirmed: 0 }));
  await opener(page).click();
  await choose(dialog).click();
  await tick(dialog).check();
  await replace(dialog).click();
  await expect(dialog).toContainText('Nobody has been graded yet');
});

test('nothing can be closed while the grader is being sent', async ({ page }) => {
  const dialog = await open(page, {}, { delay: 700 });
  await choose(dialog).click();
  await tick(dialog).check();
  await replace(dialog).click();
  await expect(dialog.getByRole('progressbar')).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Close' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('status')).toHaveText('Grader replaced.');
});

test('only a workspace exam with work to grade offers it', async ({ page }) => {
  await connect(page, { openClass: 'Mathematics 10A' });
  await expect(examsPanel(page).getByRole('button', { name: /^Replace grader of/ })).toHaveCount(0);
  await page.evaluate(id => window.ProctorHarness.workspaceExam(id, { state: 'ready', ready: true }), PRACTICE);
  await expect(opener(page)).toBeEnabled();
  await page.evaluate(id => window.ProctorHarness.erasedWork(id), PRACTICE);
  await expect(opener(page)).toHaveCount(0);
});

test('the dialog fits a narrow window', async ({ page }) => {
  const dialog = await open(page, { title: 'Lab 2' });
  await choose(dialog).click();
  await page.setViewportSize({ width: 390, height: 740 });
  await expect(replace(dialog)).toBeVisible();
  expect(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
