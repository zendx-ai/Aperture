import { afterAll, beforeAll, expect, test, vi } from 'vitest';
import { chromium, type BrowserContext } from 'patchright';
import { createServer, request as httpRequest, type Server } from 'node:http';
import { mkdtemp, mkdir, rm, readFile, writeFile, symlink } from 'node:fs/promises';
import { randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createBrowserRuntime } from '../src/runtime/index';
import type { BrowserRuntime, Profile, RuntimeLaunch } from '../src/shared/types';

let root: string;
let server: Server;
let base: string;
let runtime: BrowserRuntime;
const fixture = `<!doctype html><meta charset="utf-8"><title>Runtime fixture</title>
<label>Message <input id="message"></label><input type="password" value="private-value" aria-label="Password">
<button id="save" onclick="localStorage.setItem('message',document.querySelector('#message').value);document.querySelector('#result').textContent='Saved: '+localStorage.getItem('message')">Save</button>
<p id="result"></p><a href="/next">Next page</a>
<input type="file" aria-label="Attachment" onchange="document.querySelector('#filename').textContent=this.files[0]?.name||''"><p id="filename"></p>
<label>Fault mode <select id="fault-mode"><option value="normal">Normal</option><option value="uncertain">Uncertain outcome</option></select></label>
<article><a href="/source/1">First source</a><p>中文 evidence 😀</p></article>
<script>document.querySelector('#message').value=localStorage.getItem('message')||'';</script>`;

beforeAll(async () => {
  root = await mkdtemp(join(tmpdir(), 'aperture-runtime-test-'));
  server = createServer((request, response) => {
    response.setHeader('Content-Type', 'text/html; charset=utf-8');
    if (request.url === '/never') { response.write('<!doctype html><title>Slow fixture</title>'); return; }
    if (request.url === '/never-headers') return;
    if (request.url === '/late-verification') {
      response.end('<p id="status">Waiting</p><script>setTimeout(()=>{document.querySelector("#status").textContent="Late confirmation"},17000)</script>');
      return;
    }
    if (request.url === '/flipping') {
      response.end(`<article>state 0</article><script>let i=0;history.replaceState(null,'','/state/0');const timer=setInterval(()=>{i++;history.replaceState(null,'','/state/'+i);document.querySelector('article').textContent='state '+i},10);setTimeout(()=>clearInterval(timer),200)</script>`);
      return;
    }
    const credentialDestination = `http://synthetic-user:synthetic-password@${request.headers.host}/credential-destination?query=one%2Ftwo&repeat=1&repeat=2#section`;
    if (request.url === '/credential-start') {
      response.end(`<a id="credential-link" href="${credentialDestination}">Visit destination</a>`);
      return;
    }
    if (request.url?.startsWith('/credential-destination')) {
      response.end(`<title>Credential destination</title><article><a href="${credentialDestination}">Source evidence 中文</a></article>`);
      return;
    }
    response.end(fixture);
  });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  base = `http://127.0.0.1:${(server.address() as { port: number }).port}`;
  runtime = createBrowserRuntime({ dataDir: root });
});

afterAll(async () => {
  await runtime?.close();
  await new Promise<void>(resolve => server?.close(() => resolve()));
  await rm(root, { recursive: true, force: true });
});

function profile(id = 'native-profile'): Profile {
  return { id, name: 'Fixture', notes: '', tags: [], color: '#667766', engine: 'chromium', mode: 'persistent', locale: 'en-US', timezone: 'UTC', viewport: { width: 1024, height: 768 }, seed: 1000, interaction: 'instant', proxy: null, startUrl: base, allowUnattendedWrites: false, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), lastUsedAt: null };
}

async function input(sessionId: string, item = profile()): Promise<RuntimeLaunch> {
  const uploadDir = join(root, 'uploads');
  const artifactDir = join(root, 'artifacts');
  await Promise.all([mkdir(uploadDir, { recursive: true }), mkdir(artifactDir, { recursive: true })]);
  return { sessionId, profile: item, proxy: null, dataDir: join(root, 'profiles', item.id), headless: true, artifactDir, uploadDir };
}

test('a saved profile retains Unicode input after the real browser restarts', async () => {
  await runtime.launch(await input('first'));
  const observation = await runtime.observe('first');
  expect(observation.title).toBe('Runtime fixture');
  const message = observation.elements.find(element => element.name === 'Message');
  expect(message).toBeDefined();
  expect(observation.elements.find(element => element.type === 'password')?.value).toBeUndefined();
  await runtime.act('first', { type: 'fill', ref: message!.ref, revision: observation.revision, text: 'Research 中文 😀' });
  await runtime.act('first', { type: 'click', selector: '#save' });
  expect((await runtime.verify('first', { selector: '#result', text: 'Saved: Research 中文 😀' })).confirmed).toBe(true);
  await runtime.stop('first');
  await runtime.launch(await input('second'));
  expect((await runtime.observe('second')).elements.find(element => element.name === 'Message')?.value).toBe('Research 中文 😀');
  await runtime.stop('second');
});

test('page-initiated credential URLs are private while public provenance retains its query and fragment', async () => {
  const item = { ...profile('credential-navigation-profile'), startUrl: `${base}/credential-start` };
  await runtime.launch(await input('credential-navigation', item));
  try {
    await runtime.act('credential-navigation', { type: 'click', selector: '#credential-link' });
    expect((await runtime.verify('credential-navigation', { selector: 'article', text: 'Source evidence 中文' })).confirmed).toBe(true);
    const safeUrl = `${base}/credential-destination?query=one%2Ftwo&repeat=1&repeat=2#section`;
    const info = await runtime.info('credential-navigation');
    const observation = await runtime.observe('credential-navigation');
    const records = await runtime.extract('credential-navigation', { selector: 'article' });
    expect(info.pages[0].url).toBe(safeUrl);
    expect(observation.url).toBe(safeUrl);
    expect((await runtime.verify('credential-navigation', { urlIncludes: observation.url, timeoutMs: 0 })).confirmed).toBe(true);
    expect(records).toHaveLength(1);
    expect(records[0]).toMatchObject({ text: 'Source evidence 中文', href: safeUrl, sourceUrl: safeUrl });
    expect(JSON.stringify({ info, observation, records })).not.toMatch(/synthetic-user|synthetic-password/);
    // Matching remains private: a public URL projection must not change the actual destination.
    expect((await runtime.verify('credential-navigation', { urlIncludes: 'synthetic-user:synthetic-password@' })).confirmed).toBe(true);
    await expect(runtime.act('credential-navigation', { type: 'navigate', url: safeUrl.replace('http://', 'http://synthetic-user:synthetic-password@') })).rejects.toMatchObject({ code: 'INVALID_URL' });
  } finally { await runtime.stop('credential-navigation'); }
});

test('private draft identity includes the full browser URL when its public URL is identical', async () => {
  const originalLaunch = chromium.launchPersistentContext.bind(chromium);
  let context: BrowserContext | undefined;
  const launchSpy = vi.spyOn(chromium, 'launchPersistentContext').mockImplementationOnce(async (...args) => {
    context = await originalLaunch(...args);
    return context;
  });
  try {
    await runtime.launch(await input('credential-digest', profile('credential-digest-profile')));
    const page = context!.pages()[0];
    const urlSpy = vi.spyOn(page, 'url');
    // Inject only the boundary URL to isolate URL identity from document revision changes.
    urlSpy.mockReturnValue(base.replace('http://', 'http://first-user:first-password@') + '/same');
    const firstUrl = (await runtime.observe('credential-digest')).url;
    const before = await runtime.draftDigest('credential-digest');
    expect(await runtime.draftDigest('credential-digest')).toBe(before);
    urlSpy.mockReturnValue(base.replace('http://', 'http://second-user:second-password@') + '/same');
    expect(await runtime.draftDigest('credential-digest')).not.toBe(before);
    expect((await runtime.observe('credential-digest')).url).toBe(firstUrl);
    expect(before).toMatch(/^[0-9a-f]{64}$/);
    urlSpy.mockReturnValueOnce(`${base}/before`).mockReturnValueOnce(`${base}/after`);
    await expect(runtime.draftDigest('credential-digest')).rejects.toMatchObject({ code: 'STALE_OBSERVATION' });
    urlSpy.mockRestore();
  } finally { launchSpy.mockRestore(); await runtime.stop('credential-digest'); }
});

test('injected browser errors redact URL credentials before truncation', async () => {
  const originalLaunch = chromium.launchPersistentContext.bind(chromium);
  let context: BrowserContext | undefined;
  const launchSpy = vi.spyOn(chromium, 'launchPersistentContext').mockImplementationOnce(async (...args) => {
    context = await originalLaunch(...args);
    return context;
  });
  try {
    await runtime.launch(await input('credential-error', profile('credential-error-profile')));
    const page = context!.pages()[0];
    const password = 'synthetic-password-'.repeat(30);
    const url = `${base.replace('http://', `http://synthetic-user:${password}@`)}/failure?query=one%2Ftwo#section`;
    vi.spyOn(page, 'reload').mockRejectedValueOnce(new Error(`Browser failed at ${url}`));
    await expect(runtime.act('credential-error', { type: 'reload' })).rejects.toMatchObject({ code: 'BROWSER_ACTION_FAILED', message: `Browser failed at ${base}/failure?query=one%2Ftwo#section` });
  } finally { launchSpy.mockRestore(); await runtime.stop('credential-error'); }
});

test('verification honors a requested timeout beyond fifteen seconds', async () => {
  const item = { ...profile('late-verification-profile'), startUrl: `${base}/late-verification` };
  await runtime.launch(await input('late-verification', item));
  try {
    expect((await runtime.verify('late-verification', { selector: '#status', text: 'Late confirmation', timeoutMs: 20000 })).confirmed).toBe(true);
  } finally { await runtime.stop('late-verification'); }
});

test('collections contain real source evidence and old document references cannot act after navigation', async () => {
  await runtime.launch(await input('research', profile('research-profile')));
  const observation = await runtime.observe('research');
  const save = observation.elements.find(element => element.name === 'Save')!;
  const records = await runtime.extract('research', { selector: 'article', limit: 1 });
  expect(records).toHaveLength(1);
  expect(records[0]).toMatchObject({ text: expect.stringContaining('中文 evidence 😀'), href: `${base}/source/1`, sourceUrl: `${base}/` });
  expect(Number.isNaN(Date.parse(records[0].capturedAt))).toBe(false);
  expect((await runtime.screenshot('research')).subarray(0, 8).toString('hex')).toBe('89504e470d0a1a0a');
  await runtime.act('research', { type: 'navigate', url: `${base}/next` });
  await expect(runtime.act('research', { type: 'click', ref: save.ref, revision: observation.revision })).rejects.toMatchObject({ code: 'STALE_OBSERVATION' });
  expect((await runtime.verify('research', { selector: '#result', text: 'Saved:', timeoutMs: 0 })).confirmed).toBe(false);
  await runtime.stop('research');
});

test('optional recording produces a real WebM and leaves the browser usable', async () => {
  await runtime.launch(await input('recording', profile('recording-profile')));
  await runtime.record('recording', true);
  expect((await runtime.info('recording')).recording).toBe(true);
  await runtime.act('recording', { type: 'fill', selector: '#message', text: 'Recorded action 中文' });
  await new Promise(resolve => setTimeout(resolve, 1200));
  const artifact = await runtime.record('recording', false);
  expect(artifact?.mimeType).toBe('video/webm');
  expect(artifact!.bytes).toBeGreaterThan(1000);
  expect((await readFile(artifact!.path)).subarray(0, 4).toString('hex')).toBe('1a45dfa3');
  expect((await runtime.info('recording')).recording).toBe(false);
  expect((await runtime.observe('recording')).elements.find(element => element.name === 'Message')?.value).toBe('Recorded action 中文');
  await runtime.stop('recording');
});

test('cancelling paced Unicode input stops further typing while preserving the browser', async () => {
  const item = profile('paced-profile'); item.interaction = 'natural';
  await runtime.launch(await input('paced', item));
  const controller = new AbortController();
  setTimeout(() => controller.abort(), 250);
  await expect(runtime.act('paced', { type: 'fill', selector: '#message', text: '中文😀'.repeat(100) }, controller.signal)).rejects.toMatchObject({ code: 'ACTION_CANCELLED' });
  const partial = (await runtime.observe('paced')).elements.find(element => element.name === 'Message')?.value;
  expect(partial!.length).toBeLessThan(400);
  await new Promise(resolve => setTimeout(resolve, 200));
  expect((await runtime.observe('paced')).elements.find(element => element.name === 'Message')?.value).toBe(partial);
  await runtime.act('paced', { type: 'fill', selector: '#message', text: 'Human continues' });
  await runtime.stop('paced');
});

test('uploads preserve original names and reject files outside the owned upload directory', async () => {
  await runtime.launch(await input('upload', profile('upload-profile')));
  const id = randomUUID();
  await writeFile(join(root, 'uploads', id), '研究附件');
  await writeFile(join(root, 'uploads', `${id}.json`), JSON.stringify({ name: '研究.txt', mimeType: 'text/plain' }));
  await runtime.act('upload', { type: 'upload', selector: 'input[type=file]', fileId: id });
  expect((await runtime.verify('upload', { selector: '#filename', text: '研究.txt' })).confirmed).toBe(true);
  await expect(runtime.act('upload', { type: 'upload', selector: 'input[type=file]', fileId: '../secret' })).rejects.toMatchObject({ code: 'INVALID_FILE' });
  const outside = join(root, 'outside'); await writeFile(outside, 'unrelated');
  const link = randomUUID(); await symlink(outside, join(root, 'uploads', link));
  await expect(runtime.act('upload', { type: 'upload', selector: 'input[type=file]', fileId: link })).rejects.toMatchObject({ code: 'INVALID_FILE' });
  await runtime.stop('upload');
});

test('an authenticated HTTP proxy is actually used and an unavailable proxy fails without direct fallback', async () => {
  let authenticatedRequests = 0;
  const proxy = createServer((request, response) => {
    if (request.headers['proxy-authorization'] !== `Basic ${Buffer.from('fixture-user:fixture-secret').toString('base64')}`) {
      response.writeHead(407, { 'Proxy-Authenticate': 'Basic realm="local-test"' }); response.end(); return;
    }
    authenticatedRequests++;
    const url = new URL(request.url!);
    if (url.origin !== base) { response.writeHead(403); response.end(); return; }
    const forward = httpRequest(url, { method: request.method }, upstream => { response.writeHead(upstream.statusCode || 502, upstream.headers); upstream.pipe(response); });
    forward.on('error', () => { response.writeHead(502); response.end(); }); request.pipe(forward);
  });
  await new Promise<void>(resolve => proxy.listen(0, '127.0.0.1', resolve));
  const proxyPort = (proxy.address() as { port: number }).port;
  const launch = await input('proxy', profile('proxy-profile'));
  launch.proxy = { server: `http://127.0.0.1:${proxyPort}`, username: 'fixture-user', password: 'fixture-secret' };
  try {
    await runtime.launch(launch);
    expect((await runtime.observe('proxy')).title).toBe('Runtime fixture');
    expect(authenticatedRequests).toBeGreaterThan(0);
    await runtime.stop('proxy');
  } finally { proxy.closeAllConnections(); await new Promise<void>(resolve => proxy.close(() => resolve())); }
  const dead = await input('dead-proxy', profile('dead-proxy-profile'));
  dead.proxy = { server: `http://127.0.0.1:${proxyPort}` };
  await expect(runtime.launch(dead)).rejects.toMatchObject({ code: 'PROXY_ERROR' });
});

test('startup cleanup closes only the named native session from an earlier runtime instance', async () => {
  await runtime.launch(await input('old-runtime', profile('orphan-profile')));
  await runtime.launch(await input('unrelated-runtime', profile('unrelated-profile')));
  const replacement = createBrowserRuntime({ dataDir: root });
  await replacement.stop('old-runtime');
  await expect(runtime.info('old-runtime')).rejects.toMatchObject({ code: 'SESSION_CLOSED' });
  expect((await runtime.observe('unrelated-runtime')).title).toBe('Runtime fixture');
  await runtime.stop('old-runtime');
  await runtime.stop('unrelated-runtime');
  await replacement.close();
});

test('fill can select a native option by its value', async () => {
  await runtime.launch(await input('select', profile('select-profile')));
  const observation = await runtime.observe('select');
  const select = observation.elements.find(element => element.role === 'combobox')!;
  await runtime.act('select', { type: 'fill', ref: select.ref, revision: observation.revision, text: 'uncertain' });
  expect((await runtime.observe('select')).elements.find(element => element.role === 'combobox')?.value).toBe('uncertain');
  await runtime.stop('select');
});

test.each(['/never', '/never-headers'])('cancelling a stalled navigation to %s drains it without waiting for the navigation timeout', async path => {
  await runtime.launch(await input('cancel-navigation', profile('cancel-navigation-profile')));
  const controller = new AbortController();
  const started = Date.now();
  setTimeout(() => controller.abort(), 200);
  await expect(runtime.act('cancel-navigation', { type: 'navigate', url: `${base}${path}` }, controller.signal)).rejects.toMatchObject({ code: 'ACTION_CANCELLED' });
  expect(Date.now() - started).toBeLessThan(2500);
  await runtime.act('cancel-navigation', { type: 'navigate', url: base });
  expect((await runtime.observe('cancel-navigation')).title).toBe('Runtime fixture');
  await runtime.stop('cancel-navigation');
});

test('collection source and DOM records come from the same document state during URL changes', async () => {
  await runtime.launch(await input('provenance', profile('provenance-profile')));
  await runtime.act('provenance', { type: 'navigate', url: `${base}/flipping` });
  let completed = 0;
  for (let attempt = 0; attempt < 20; attempt++) {
    try {
      const [record] = await runtime.extract('provenance', { selector: 'article' });
      const sequence = new URL(record.sourceUrl).pathname.split('/').at(-1);
      expect(record.text).toBe(`state ${sequence}`);
      completed++;
    } catch (error) { expect(error).toMatchObject({ code: 'STALE_OBSERVATION' }); }
    await new Promise(resolve => setTimeout(resolve, 15));
  }
  expect(completed).toBeGreaterThan(0);
  await runtime.stop('provenance');
});

test('draft digests detect suffix changes that public observations intentionally truncate', async () => {
  await runtime.launch(await input('draft-digest', profile('draft-digest-profile')));
  await runtime.act('draft-digest', { type: 'fill', selector: '#message', text: 'x'.repeat(1000) + 'A' });
  const beforeObservation = await runtime.observe('draft-digest');
  const before = await runtime.draftDigest('draft-digest');
  await runtime.act('draft-digest', { type: 'fill', selector: '#message', text: 'x'.repeat(1000) + 'B' });
  const afterObservation = await runtime.observe('draft-digest');
  expect(beforeObservation.elements.find(item => item.name === 'Message')?.value).toBe(afterObservation.elements.find(item => item.name === 'Message')?.value);
  expect(await runtime.draftDigest('draft-digest')).not.toBe(before);
  await runtime.act('draft-digest', { type: 'fill', selector: '#message', text: 'x'.repeat(1000) + 'A' });
  expect(await runtime.draftDigest('draft-digest')).toBe(before);
  expect(before).toMatch(/^[0-9a-f]{64}$/);
  await runtime.stop('draft-digest');
});

test('failed native close retains ownership and a restarted controller can retry safely', async () => {
  const originalLaunch = chromium.launchPersistentContext.bind(chromium);
  let context: BrowserContext | undefined;
  let restoreClose: (() => void) | undefined;
  const launchSpy = vi.spyOn(chromium, 'launchPersistentContext').mockImplementationOnce(async (...args) => {
    context = await originalLaunch(...args);
    const closeSpy = vi.spyOn(context, 'close').mockRejectedValueOnce(new Error('Injected native transport close failure'));
    restoreClose = () => closeSpy.mockRestore();
    return context;
  });
  try {
    const launch = await input('failed-close', profile('failed-close-profile'));
    await runtime.launch(launch);
    await expect(runtime.stop('failed-close')).rejects.toMatchObject({ code: 'CLEANUP_UNCONFIRMED' });
    expect((await runtime.observe('failed-close')).title).toBe('Runtime fixture');
    await expect(runtime.launch({ ...launch, sessionId: 'premature-reuse' })).rejects.toMatchObject({ code: 'PROFILE_BUSY' });
    const restarted = createBrowserRuntime({ dataDir: root });
    await restarted.stop('failed-close');
    await expect(runtime.info('failed-close')).rejects.toMatchObject({ code: 'SESSION_CLOSED' });
    await runtime.stop('failed-close');
    await restarted.close();
  } finally {
    restoreClose?.(); launchSpy.mockRestore();
    await context?.close().catch(() => {});
    await runtime.stop('failed-close').catch(() => {});
  }
});

test('the full draft digest works in the tsx source-server execution environment', async () => {
  const launch = await input('tsx-digest', profile('tsx-digest-profile'));
  const code = `import { createBrowserRuntime } from './src/runtime/browser-runtime.ts'; const runtime=createBrowserRuntime({dataDir:${JSON.stringify(root)}}); try { await runtime.launch(${JSON.stringify(launch)}); console.log(await runtime.draftDigest('tsx-digest')); } finally { await runtime.close(); }`;
  const { stdout } = await promisify(execFile)(process.execPath, ['--import', 'tsx', '--input-type=module', '-e', code], { cwd: process.cwd(), timeout: 20000 });
  expect(stdout.trim()).toMatch(/^[0-9a-f]{64}$/);
});
