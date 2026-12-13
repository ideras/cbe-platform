import { test, expect } from '@playwright/test';
import { connect, examsPanel, examCard, goTo, tickPublish } from './helpers.js';

// The room for workspaces (SLOT-5): the sidebar's card, what is using the memory, and the warning when a class does not fit.
const PRACTICE = '33333333-3333-4333-8333-333333333333';
const share = (containers, memory_mb = containers * 1024) => ({ containers, memory_mb });
const room = (extra = {}) => ({
  supported: true, known: true, problem: '', budget_mb: 45875, committed_mb: 34816, memory_mb: 1024, free: 10,
  exam: { exam_id: PRACTICE, title: 'Practice exam', class_name: 'Mathematics 10A', needed: 14 },
  working: share(28), failed: share(2), finished: share(0), leftover: share(4),
  uses: [{ exam_id: PRACTICE, title: 'Practice exam', class_name: 'Mathematics 10A', working: 28, failed: 2, finished: 0, memory_mb: 30720 }],
  ...extra,
});
const card = page => page.getByRole('button', { name: /^Workspaces/ });
const dialog = page => page.getByRole('dialog', { name: 'Room for workspaces' });
const give = (page, value) => page.evaluate(value => window.ProctorHarness.workspaceRoom(value), value);
// The room has to be there before the dashboard connects, which is when it first asks.
const start = (page, value, openClass = '') => connect(page, { openClass, prepare: `window.ProctorHarness.workspaceRoom(${JSON.stringify(value)})` });

test('a server that does not tell of room shows no card', async ({ page }) => {
  await connect(page);
  await expect(page.getByRole('group', { name: 'Connection status' })).toBeVisible();
  await expect(card(page)).toHaveCount(0);
});

test('the card says how many more can start, and warns when the class does not fit', async ({ page }) => {
  await start(page, room());
  await expect(card(page)).toContainText('Room for 10 more');
  await expect(card(page)).toContainText('34 of 44 in use');
  await expect(card(page)).toContainText('14 students still have none');
  await goTo(page, 'Settings');
  await expect(card(page)).toBeVisible(); // on every page
  // It follows the server: enough room, none, and a runner that cannot be asked.
  await give(page, room({ free: 40 }));
  await expect(card(page)).toContainText('Room for 40 more', { timeout: 10000 });
  await expect(card(page)).not.toContainText('still have none');
  await give(page, room({ free: 0 }));
  await expect(card(page)).toContainText('No room left', { timeout: 10000 });
  await expect(card(page)).toContainText('14 students have no workspace');
  await give(page, { supported: true, known: false, problem: 'The workspace runner is not answering.', uses: [] });
  await expect(card(page)).toContainText('Room unknown', { timeout: 10000 });
  await card(page).click();
  await expect(dialog(page)).toContainText('The workspace runner is not answering.');
});

test('the card opens what is using the memory, with the leftovers and the command that removes them', async ({ page }) => {
  await start(page, room());
  await card(page).click();
  const open = dialog(page);
  await expect(open).toContainText('10more can start (1 GB each)');
  await expect(open).toContainText('34containers holding memory');
  await expect(open).toContainText('44.8 GBkept for workspaces');
  await expect(open.getByRole('img', { name: '28 working, 2 failed, 4 left over, room for 10' })).toBeVisible();
  const using = open.getByRole('region', { name: 'What is using it' }).getByRole('listitem');
  await expect(using).toHaveCount(2);
  await expect(using.first()).toContainText('Mathematics 10A · 28 working · 2 failed');
  await expect(using.first()).toContainText('30 GB');
  await expect(using.last()).toContainText('4 containers nothing needs');
  await expect(using.last()).toContainText('sudo cbe-portalctl container prune');
  // Refresh reads again while the dialog is open.
  await give(page, room({ free: 14, leftover: share(0), committed_mb: 30720 }));
  await open.getByRole('button', { name: 'Refresh' }).click();
  await expect(open).toContainText('14more can start');
  await expect(using).toHaveCount(1);
  await open.locator('footer').getByRole('button', { name: 'Close' }).click();
  await expect(open).toBeHidden();
});

test('publishing a workspace exam warns when its class does not fit, and still publishes', async ({ page }) => {
  await start(page, room(), 'Mathematics 10A');
  await page.evaluate(id => window.ProctorHarness.workspaceExam(id, { state: 'ready', ready: true }), PRACTICE);
  const exams = examsPanel(page);
  const publish = page.getByRole('dialog', { name: 'Publish exam' });
  await expect(examCard(exams, 'Practice exam')).toContainText('TODO', { timeout: 10000 });
  await examCard(exams, 'Practice exam').getByRole('button', { name: /^Publish/ }).click();
  await expect(publish).toContainText('Not enough room for this class. Only 10 of the 14 students still without a workspace could start one');
  await publish.getByRole('button', { name: 'See what is using it' }).click();
  await expect(dialog(page)).toContainText('What is using it');
  await dialog(page).locator('footer').getByRole('button', { name: 'Close' }).click();
  await expect(publish).toBeVisible();
  // It only warns: the usual ticks are all it takes.
  await tickPublish(publish);
  await expect(publish.getByRole('button', { name: 'Publish & admit students' })).toBeEnabled();
});

test('publishing a workspace exam that fits says so, and a question exam says nothing of room', async ({ page }) => {
  await start(page, room({ free: 40 }), 'Mathematics 10A');
  const exams = examsPanel(page);
  const publish = page.getByRole('dialog', { name: 'Publish exam' });
  await examCard(exams, 'Practice exam').getByRole('button', { name: /^Publish/ }).click();
  await expect(publish).toContainText('Who can log in');
  await expect(publish).not.toContainText('room for this class', { ignoreCase: true });
  await publish.getByRole('button', { name: 'Cancel' }).click();
  await page.evaluate(id => window.ProctorHarness.workspaceExam(id, { state: 'ready', ready: true }), PRACTICE);
  await expect(examCard(exams, 'Practice exam')).toContainText('TODO', { timeout: 10000 });
  await examCard(exams, 'Practice exam').getByRole('button', { name: /^Publish/ }).click();
  await expect(publish).toContainText('Room for this class: up to 14 workspaces needed, 40 can start.');
});

// Removing unused containers (SLOT-6).
const item = (n, kind, extra = {}) => ({ session: `9999999${n}-9999-4999-8999-999999999999`, kind, exam_title: 'Parser lab', account_number: `1202100${n}`, student: `Student ${n}`, memory_mb: 1024, ...extra });
const unused = [
  item(1, 'leftover', { exam_title: '', account_number: '', student: '' }), item(2, 'unstarted'), item(3, 'worked'), item(4, 'worked'),
  item(5, 'retryable', { exam_title: 'Practice exam' }),
];
const removing = () => room({ failed: share(4), leftover: share(1), committed_mb: 33 * 1024, free: 11, unused });
const confirming = page => page.getByRole('dialog', { name: 'Remove unused containers' });
const review = async page => {
  await card(page).click();
  await dialog(page).getByRole('button', { name: 'Remove…' }).click();
  return confirming(page);
};
const tick = open => open.locator('label.confirm').click();

test('the confirmation lists what goes and what stays, and needs its tick', async ({ page }) => {
  await start(page, removing());
  await card(page).click();
  await expect(dialog(page)).toContainText('4 containers can be removed');
  await expect(dialog(page)).toContainText('That frees 4 GB.');
  await expect(dialog(page)).not.toContainText('cbe-portalctl');
  await dialog(page).getByRole('button', { name: 'Remove…' }).click();
  const open = confirming(page);
  await expect(open).toContainText('Room for 11 more');
  await expect(open).toContainText('Room for 15 more');
  const rows = open.getByRole('list', { name: 'What happens' }).getByRole('listitem');
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(1)).toContainText('12021002 Student 2');
  await expect(rows.nth(2)).toContainText('saves their files as the final submission');
  await expect(rows.nth(3)).toContainText('28 working, and 1 failed in Practice exam whose student can still try again.');
  const go = open.getByRole('button', { name: 'Remove 4 containers' });
  await expect(go).toBeDisabled();
  await expect(open.getByRole('checkbox')).toBeFocused();
  await tick(open);
  await expect(go).toBeEnabled();
  // The list changes under the tick: it has to be given again.
  await give(page, room({ failed: share(4), leftover: share(1), committed_mb: 33 * 1024, free: 11, unused: unused.slice(1) }));
  await expect(open.getByRole('button', { name: 'Remove 3 containers' })).toBeDisabled({ timeout: 10000 });
  await expect(open.getByRole('checkbox')).not.toBeChecked();
  await open.getByRole('button', { name: 'Back' }).click();
  await expect(dialog(page)).toContainText('3 containers can be removed');
});

test('removing shows progress, cannot be closed, and then says what was done', async ({ page }) => {
  await start(page, removing());
  await page.evaluate(() => window.ProctorHarness.removals({}, 700));
  const open = await review(page);
  await tick(open);
  await open.getByRole('button', { name: 'Remove 4 containers' }).click();
  await expect(open).toContainText('Removing containers…');
  await expect(open).toContainText('/ 4');
  await expect(open.locator('header').getByRole('button', { name: 'Close' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(open).toBeVisible();
  await expect(open).toContainText('4 containers removed', { timeout: 10000 });
  await expect(open).toContainText('Room for 15 more.');
  await expect(open).toContainText('2final submissions saved');
  await expect(open).toContainText('29kept');
  await expect(open.locator('footer').getByRole('button', { name: 'Close' })).toBeFocused();
  expect(await page.evaluate(() => window.ProctorHarness.removalsAsked())).toEqual(unused.slice(0, 4).map(c => c.session));
  await open.getByRole('button', { name: 'Show what is using it' }).click();
  await expect(dialog(page)).toContainText('29containers holding memory');
  await expect(dialog(page).getByRole('button', { name: 'Remove…' })).toHaveCount(0);
});

test('a container the server keeps is named with the command, and a server that goes away is told of', async ({ page }) => {
  await start(page, removing());
  await page.evaluate(([kept, away]) => window.ProctorHarness.removals({ [kept]: { reason: 'The server could not copy its files.' }, [away]: { fail: 'The server is not answering.' } }),
    [unused[2].session, unused[3].session]);
  const open = await review(page);
  await tick(open);
  await open.getByRole('button', { name: 'Remove 4 containers' }).click();
  await expect(open).toContainText('2 containers removed');
  await expect(open).toContainText('1 container was kept.');
  await expect(open).toContainText('12021003 Student 3 · Parser lab: The server could not copy its files.');
  await expect(open).toContainText(`sudo cbe-portalctl container remove ${unused[2].session}`);
  await expect(open.getByRole('alert')).toContainText('1 container not tried: The server is not answering.');
});

test('the removal dialog fits a narrow window', async ({ page }) => {
  await start(page, removing());
  await page.setViewportSize({ width: 390, height: 700 });
  const open = await review(page);
  await tick(open);
  await expect(open.getByRole('button', { name: 'Remove 4 containers' })).toBeInViewport();
  expect(await open.locator('.body').evaluate(body => body.scrollWidth <= body.clientWidth)).toBe(true);
});
