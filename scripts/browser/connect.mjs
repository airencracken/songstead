// SPDX-License-Identifier: AGPL-3.0-or-later
// Connecting Overlook in a real browser: signing in on the way, the approval
// page under its own policy, and the return to the reader with a code.
import { findBrowser, reservePort, waitForHTTP, stopProcess } from '../browser-runtime.mjs';
import { act } from '../browser-controls.mjs';
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { mkdtemp, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';
import AxeBuilder from '@axe-core/playwright';

const binary = process.env.SONGSTEAD_BINARY || fileURLToPath(new URL('../../bin/songstead', import.meta.url));
const directory = await mkdtemp(resolve(tmpdir(), 'songstead-browser-connect-'));
const environment = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SONGSTEAD_')));
const password = 'a-browser-test-password';
let app, browser;
// The reader stands in for Overlook.
const reader = createServer((_, response) => response.end('Back at the reader'));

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
  await new Promise(done => reader.listen(0, '127.0.0.1', done));
  const from = `http://127.0.0.1:${reader.address().port}`;

  const verifier = randomBytes(32).toString('base64url');
  const state = randomBytes(32).toString('base64url');
  const challenge = createHash('sha256').update(verifier).digest('base64url');
  browser = await chromium.launch({ executablePath: await findBrowser({ required: true }) });
  const context = await browser.newContext({ viewport: { width: 390, height: 800 } });
  const page = await context.newPage();
  await page.goto(`${base}/connect?${new URLSearchParams({ reader: 'overlook', from, state, challenge })}`);
  await page.waitForURL('**/login');
  await act(page.getByLabel('Username', { exact: true }), 'fill', 'owner');
  await act(page.getByLabel('Password', { exact: true }), 'fill', password);
  await act(page.getByRole('button', { name: 'Sign in', exact: true }), 'click');

  // The approval page is a document of its own, not swapped into sign-in.
  await page.waitForURL('**/connect?*');
  await page.locator('body.comfy-connect-page').waitFor();
  const found = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  assert.deepEqual(found.violations.map(v => ({ id: v.id, nodes: v.nodes.length })), [], 'Accessibility on the approval page');
  if (process.env.SONGSTEAD_SCREENSHOT) await page.screenshot({ path: process.env.SONGSTEAD_SCREENSHOT, fullPage: true });

  await act(page.getByLabel('Your Songstead password'), 'fill', password);
  await act(page.getByRole('button', { name: 'Allow', exact: true }), 'click');
  await page.waitForURL(`${from}/**`);
  const back = new URL(page.url()).searchParams;
  assert.equal(back.get('state'), state);
  assert.equal(back.get('iss'), base);

  const traded = await fetch(`${base}/connect/token`, { method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code: back.get('code'), verifier, from }) });
  assert.equal(traded.status, 200);
  const { key } = await traded.json();
  const queue = await fetch(`${base}/api/v1/queue`, { headers: { Authorization: `Bearer ${key}` } });
  assert.equal(queue.status, 200);
  console.log('connect: signed in, approved and read the queue');
} finally {
  await browser?.close();
  reader.close();
  if (app) await stopProcess(app);
  await rm(directory, { recursive: true, force: true });
}
