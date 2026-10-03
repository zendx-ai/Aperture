import { afterEach, expect, test } from 'vitest';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from '../src/server/app';
import { CredentialRuntime } from './fixtures/credential-runtime';

const cleanup: Array<() => Promise<void>> = [];
afterEach(async () => { for (const close of cleanup.splice(0).reverse()) await close(); });

const urlCases = [
  ['username-only', 'https://username-only@browser.test/path?query=one%2Ftwo#section'],
  ['multiple-at-signs', 'https://first@second:password@browser.test/path?query=one%2Ftwo#section'],
  ['long-credentials', `https://synthetic-user:${'synthetic-password'.repeat(200)}@browser.test/path?query=one%2Ftwo#section`],
] as const;

test.each(['session.observe', 'session.extract'] as const)('%s HTTP errors redact URL userinfo before truncation', async type => {
  const dataDir = await mkdtemp(join(tmpdir(), 'aperture-http-public-data-'));
  cleanup.push(() => rm(dataDir, { recursive: true, force: true }));
  const runtime = new CredentialRuntime();
  const { app } = await createServer({ dataDir, runtime, token: 'test-privacy-token-1234567890' });
  cleanup.push(() => app.close());
  const boot = await app.inject({ url: '/api/bootstrap' });
  const cookie = String(boot.headers['set-cookie']).split(';')[0];
  const headers = { cookie, origin: 'http://localhost' };
  const created = await app.inject({ method: 'POST', url: '/api/command', headers, payload: { type: 'profile.create', input: { name: 'HTTP privacy' } } });
  expect(created.statusCode).toBe(200);
  const started = await app.inject({ method: 'POST', url: '/api/command', headers, payload: { type: 'session.start', profileId: created.json().data.profile.id } });
  expect(started.statusCode).toBe(200);
  const sessionId = started.json().data.session.id as string;
  for (const [label, url] of urlCases) {
    const error = Object.assign(new Error(`Injected ${label} browser failure at ${url}`), { code: 'INJECTED_BROWSER_FAILURE', details: `Diagnostic address: ${url}` });
    if (type === 'session.observe') runtime.observeFailure = error;
    else runtime.extractFailure = error;
    const response = await app.inject({ method: 'POST', url: '/api/command', headers, payload: { type, sessionId, ...(type === 'session.extract' ? { input: {} } : {}) } });
    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ error: {
      code: 'INJECTED_BROWSER_FAILURE',
      message: `Injected ${label} browser failure at https://browser.test/path?query=one%2Ftwo#section`,
      details: 'Diagnostic address: https://browser.test/path?query=one%2Ftwo#section',
    } });
  }
});
