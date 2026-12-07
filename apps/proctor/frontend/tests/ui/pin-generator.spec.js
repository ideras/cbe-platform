import { test, expect } from '@playwright/test';
import { confirmImportKind, connect, calls, examsPanel } from './helpers.js';

// The Generate button next to the exam PIN, in both import cards: it fills the field with six random digits, shows them, and the PIN
// imported is exactly the one shown.

async function openQuestionImport(page) {
  await connect(page, { openClass: 'Mathematics 10A' });
  await page.evaluate(() => window.ProctorHarness.examFile({
    file: 'exam.md', valid: true, title: 'Quiz', exercise_count: 2, slot_count: 2, navigation: 'free', duration_seconds: 1800,
    grace_seconds: 30, min_volume_percent: 80, calculator: null, opens_at: null, closes_at: null,
  }));
  await examsPanel(page).getByRole('button', { name: 'Import exam…' }).click();
  await confirmImportKind(page);
  return page.locator('.import-stack').getByRole('region', { name: 'Exam access', exact: true });
}

async function openWorkspaceImport(page) {
  await connect(page, { openClass: 'Mathematics 10A' });
  await page.evaluate(() => window.ProctorHarness.workspacePackage({
    folder: 'lab', valid: true, title: 'Lab', duration_seconds: 3600, image: 'cbe/cpp20', terminal: true, run: 'make run', check: '',
    cpu: 1, memory_mb: 1024, disk_mb: 100, todos: [{ id: 't1', text: 'Build it', points: 10 }], points: 10, starter_files: 2, grading_files: 0,
    has_grading: false, own_image: false, image_files: 0, image_warnings: [],
  }));
  await examsPanel(page).getByRole('button', { name: 'Import exam…' }).click();
  await confirmImportKind(page);
  return page.getByTestId('workspace-import');
}

test('Generate fills a random six-digit PIN, shows it, and that PIN is the one imported', async ({ page }) => {
  const access = await openQuestionImport(page);
  const pin = access.getByLabel('Exam PIN', { exact: true });
  const generate = access.getByRole('button', { name: 'Generate PIN' });
  const submit = access.getByRole('button', { name: 'Import exam', exact: true });
  const note = access.getByText('A random PIN. You can see it again when you publish the exam.');
  await expect(generate).toHaveAttribute('title', 'Generate a random 6-digit PIN');
  await expect(generate).toHaveText('Generate');
  await expect(submit).toBeDisabled();
  await expect(note).toHaveCount(0);

  await generate.click();
  await expect(pin).toHaveValue(/^[0-9]{6}$/);
  const first = await pin.inputValue();
  await expect(pin).toHaveAttribute('type', 'text');
  await expect(access.getByRole('button', { name: 'Hide PIN' })).toHaveAttribute('aria-pressed', 'true');
  await expect(note).toBeVisible();
  await expect(note).toHaveAttribute('aria-live', 'polite');
  await expect(submit).toBeEnabled();
  await expect(access.getByText('Enter a PIN to continue')).toHaveCount(0);

  // Again: another PIN replaces it (the chance of the same six digits twice is one in a million).
  await generate.click();
  await expect(pin).not.toHaveValue(first);
  await expect(pin).toHaveValue(/^[0-9]{6}$/);
  const second = await pin.inputValue();

  // The proctor may hide it again; it stays what it was.
  await access.getByRole('button', { name: 'Hide PIN' }).click();
  await expect(pin).toHaveAttribute('type', 'password');
  await expect(pin).toHaveValue(second);
  await expect(note).toBeVisible();

  await submit.click();
  expect((await calls(page)).imported).toEqual([{ classId: '44444444-4444-4444-8444-444444444444', pin: second, forwardOnly: false }]);
});

test('a PIN typed over the generated one is kept as typed, and the note goes', async ({ page }) => {
  const access = await openQuestionImport(page);
  const pin = access.getByLabel('Exam PIN', { exact: true });
  await access.getByRole('button', { name: 'Generate PIN' }).click();
  await expect(access.getByText('A random PIN.', { exact: false })).toBeVisible();
  await pin.fill('aula-7');
  await expect(access.getByText('A random PIN.', { exact: false })).toHaveCount(0);
  await pin.press('Enter');
  expect((await calls(page)).imported).toEqual([{ classId: '44444444-4444-4444-8444-444444444444', pin: 'aula-7', forwardOnly: false }]);
});

test('Generate works from the keyboard and keeps the focus', async ({ page }) => {
  const access = await openQuestionImport(page);
  const pin = access.getByLabel('Exam PIN', { exact: true });
  await pin.focus();
  await page.keyboard.press('Tab'); // the eye
  await page.keyboard.press('Tab');
  const generate = access.getByRole('button', { name: 'Generate PIN' });
  await expect(generate).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(pin).toHaveValue(/^[0-9]{6}$/);
  await expect(generate).toBeFocused();
  await expect(generate).toHaveCSS('outline-width', '2px');
  // The PIN is still described by the hint alone; the note is a live region of its own.
  await expect(pin).toHaveAccessibleDescription('Students log in with it. It is not stored in the file.');
});

test('the workspace package card has the same Generate button', async ({ page }) => {
  const card = await openWorkspaceImport(page);
  const pin = card.getByLabel('Exam PIN', { exact: true });
  // The field is shared with the question exam's card; only what the exam comes from is named differently.
  await expect(pin).toHaveAccessibleDescription('Students log in with it. It is not stored in the package.');
  const submit = card.getByRole('button', { name: 'Import workspace exam' });
  await expect(submit).toBeDisabled();
  await card.getByRole('button', { name: 'Generate PIN' }).click();
  await expect(pin).toHaveValue(/^[0-9]{6}$/);
  await expect(pin).toHaveAttribute('type', 'text');
  await expect(card.getByText('A random PIN. You can see it again when you publish the exam.')).toBeVisible();
  const value = await pin.inputValue();
  await submit.click();
  expect((await calls(page)).workspaceImport.imported).toEqual([{ classId: '44444444-4444-4444-8444-444444444444', pin: value }]);
});
