// SPDX-License-Identifier: AGPL-3.0-or-later
// Requests to join in a real browser: the request form, the waiting page
// after signing in, an owner approving (the member can then use the app) and
// declining, and the owners' limits form.
import { findBrowser, reservePort, waitForHTTP, stopProcess } from '../browser-runtime.mjs';
import { act } from '../browser-controls.mjs';
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';
import AxeBuilder from '@axe-core/playwright';

const binary = process.env.SONGSTEAD_BINARY || fileURLToPath(new URL('../../bin/songstead', import.meta.url));
const directory = await mkdtemp(resolve(tmpdir(), 'songstead-browser-join-'));
const environment = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SONGSTEAD_')));
const password = 'a-browser-test-password';
const requester = 'a-requester-password';
let app, browser;
let checks = 0;
const check = (condition, message) => { assert.ok(condition, message); checks++; };

async function accessible(page, what) {
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  assert.deepEqual(result.violations.map(v => ({ id: v.id, nodes: v.nodes.length })), [], `Accessibility on ${what}`);
  checks++;
}

async function signIn(page, base, username, secret) {
  await page.goto(`${base}/login`);
  await act(page.getByLabel('Username', { exact: true }), 'fill', username);
  await act(page.getByLabel('Password', { exact: true }), 'fill', secret);
  await act(page.getByRole('button', { name: 'Sign in', exact: true }), 'click');
}

async function ask(page, base, username, message) {
  await page.goto(`${base}/login`);
  await act(page.getByRole('link', { name: 'Ask to join', exact: true }), 'click');
  await page.waitForURL('**/join');
  await act(page.getByLabel('Username', { exact: true }), 'fill', username);
  await act(page.getByLabel('Password', { exact: true }), 'fill', requester);
  await act(page.getByLabel('Password again', { exact: true }), 'fill', requester);
  await act(page.getByLabel(/Message to the owners/), 'fill', message);
  await act(page.getByRole('button', { name: 'Send request', exact: true }), 'click');
  await page.waitForURL('**/join/waiting');
}

try {
  const made = spawnSync(binary, ['create-owner', '--data-dir', directory, '--username', 'owner', '--password-stdin'],
    { input: `${password}\n`, env: environment, encoding: 'utf8' });
  assert.equal(made.status, 0, made.stderr);
  const port = await reservePort();
  const base = `http://127.0.0.1:${port}`;
  app = spawn(binary, ['serve', '--addr', `127.0.0.1:${port}`, '--data-dir', directory], { env: environment, stdio: ['ignore', 'ignore', 'pipe'] });
  let errors = '';
  app.stderr.on('data', chunk => { errors += chunk; });
  await waitForHTTP(base + '/healthz', { process: app, output: () => errors });
  browser = await chromium.launch({ executablePath: await findBrowser({ required: true }) });
  const failures = [];
  const ownerContext = await browser.newContext({ viewport: { width: 1280, height: 960 } });
  const owner = await ownerContext.newPage();
  owner.on('pageerror', error => failures.push(error.message));

  // The owner turns requests on and sets the limits.
  await signIn(owner, base, 'owner', password);
  await owner.waitForURL('**/shelf');
  await owner.goto(`${base}/admin/settings`);
  await act(owner.getByRole('combobox', { name: 'Who can join?', exact: true }), 'selectOption', 'requests');
  await act(owner.getByRole('button', { name: 'Save settings', exact: true }), 'click');
  await owner.waitForURL('**/admin/settings?saved=1');
  check(await owner.getByRole('combobox', { name: 'Who can join?', exact: true }).inputValue() === 'requests', 'Requests mode saved');
  const waiting = owner.getByLabel('Requests that may wait at once', { exact: true });
  const hourly = owner.getByLabel('Requests one visitor may send an hour', { exact: true });
  check(await waiting.inputValue() === '50' && await hourly.inputValue() === '5', 'Limits show the defaults');
  await act(waiting, 'fill', '20');
  await act(hourly, 'fill', '30');
  await act(owner.locator('#join-limits').getByRole('button', { name: 'Save', exact: true }), 'click');
  await owner.waitForURL('**/admin/settings?limits=1*');
  check((await owner.locator('#join-limits').innerText()).includes('Limits saved'), 'Limits saved notice');
  check(await waiting.inputValue() === '20' && await hourly.inputValue() === '30', 'Limits persist');
  await accessible(owner, 'settings with limits');

  // A visitor asks to join, sees the waiting page, and still does after
  // signing out and back in, from any member page.
  const guestContext = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const guest = await guestContext.newPage();
  guest.on('pageerror', error => failures.push(error.message));
  await guest.goto(`${base}/join`);
  await accessible(guest, 'request form');
  await ask(guest, base, 'petra', 'Sam\'s cousin. I bring folk records.');
  check((await guest.locator('main').innerText()).includes('waiting for an owner to approve it'), 'Waiting page after asking');
  await accessible(guest, 'waiting page');
  check(await guest.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), 'Waiting page fits a phone');
  await act(guest.getByRole('button', { name: 'Sign out', exact: true }), 'click');
  await guest.waitForURL('**/login');
  await signIn(guest, base, 'petra', requester);
  await guest.waitForURL('**/join/waiting');
  check((await guest.locator('main').innerText()).includes('waiting for an owner'), 'Waiting page after signing in');
  await guest.goto(`${base}/shelf`);
  check(guest.url().endsWith('/join/waiting'), 'Member pages send a pending account to the waiting page');

  // The owner sees the badge and the request, and approves it.
  await owner.goto(`${base}/shelf`);
  check(await owner.locator('summary .comfy-join-badge').isVisible(), 'Badge shows on the closed Account menu');
  check(await owner.locator('a[href="/admin/settings"] .comfy-join-badge').getAttribute('title') === '1 request to join', 'Badge beside Admin');
  await owner.goto(`${base}/admin/users`);
  const queue = owner.locator('#requests');
  check((await queue.innerText()).includes('Sam\'s cousin'), 'Queue shows the message');
  await accessible(owner, 'accounts with the queue');
  await act(owner.getByRole('button', { name: 'Approve petra', exact: true }), 'click');
  check((await owner.getByRole('status').first().innerText()).includes('Approved petra'), 'Approval notice');
  const entry = owner.locator('section').filter({ has: owner.getByRole('heading', { name: 'petra', exact: true }) });
  check((await entry.innerText()).includes('Joined by request'), 'Accounts page records the request');
  await guest.goto(`${base}/join/waiting`);
  check((await guest.locator('main').innerText()).includes('approved'), 'Waiting page says approved');
  await signIn(guest, base, 'petra', requester);
  await guest.waitForURL('**/shelf');
  check(await guest.getByRole('link', { name: 'Share music', exact: true }).isVisible(), 'Approved member can use the app');

  // Another visitor asks; the owner declines, which deletes the request.
  const otherContext = await browser.newContext();
  const other = await otherContext.newPage();
  other.on('pageerror', error => failures.push(error.message));
  await ask(other, base, 'quinn', '');
  await owner.goto(`${base}/admin/users`);
  await act(owner.getByRole('button', { name: 'Decline and delete quinn', exact: true }), 'click');
  check((await owner.getByRole('status').first().innerText()).includes('Declined quinn'), 'Decline notice');
  await other.goto(`${base}/join/waiting`);
  check(!(await other.locator('main').innerText()).includes('waiting for an owner'), 'Declined request no longer waits');
  await signIn(other, base, 'quinn', requester);
  check((await other.getByRole('alert').innerText()).includes('did not match'), 'Declined account cannot sign in');

  // Limits outside their bounds are refused.
  await owner.goto(`${base}/admin/settings`);
  await owner.evaluate(() => document.querySelector('#comfy-join-waiting').removeAttribute('max'));
  await act(owner.getByLabel('Requests that may wait at once', { exact: true }), 'fill', '5000');
  await act(owner.locator('#join-limits').getByRole('button', { name: 'Save', exact: true }), 'click');
  await owner.locator('#join-limits [role=alert]').waitFor();
  check((await owner.locator('#join-limits').innerText()).includes('Choose 1 to 1000'), 'Limits outside their bounds refused');

  assert.deepEqual(failures, [], 'No browser runtime errors');
  console.log(`Passed ${checks} requests to join browser checks.`);
} finally {
  if (browser) await browser.close();
  await stopProcess(app);
  await rm(directory, { recursive: true, force: true });
}
