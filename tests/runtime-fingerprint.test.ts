import { afterAll, beforeAll, describe, expect, test } from 'vitest';
import { createServer, request as httpRequest, type Server } from 'node:http';
import { mkdtemp, mkdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import type { BrowserRuntime, Profile } from '../src/shared/types';
import { createBrowserRuntime } from '../src/runtime/index';
import { workerUrl } from '../src/runtime/worker';

describe.skipIf(process.env.APERTURE_TEST_FINGERPRINT !== '1')('real fingerprint worker', () => {
  let root: string;
  let server: Server;
  let base: string;
  let runtime: BrowserRuntime;
  beforeAll(async () => {
    root = await mkdtemp(join(tmpdir(), 'aperture-worker-test-'));
    await Promise.all(['artifacts', 'uploads'].map(name => mkdir(join(root, name), { mode: 0o700 })));
    server = createServer((request, response) => {
      response.setHeader('Content-Type', 'text/html; charset=utf-8');
      const credentialUrl = `http://synthetic-user:synthetic-password@${request.headers.host}/credential-destination?query=one%2Ftwo&repeat=1&repeat=2#section`;
      if (request.url?.startsWith('/credential-')) {
        response.end(`<title>Credential fixture</title><a id="credential-link" href="${credentialUrl}">Visit destination</a><article><a href="${credentialUrl}">Source evidence 中文</a></article>`);
        return;
      }
      response.end(`<!doctype html><meta charset="utf-8"><title>Fingerprint fixture</title>
        <h1>Fingerprint fixture 中文</h1><pre id="identity"></pre><p id="visits"></p>
        <script>
          const canvas=document.createElement('canvas');const context=canvas.getContext('2d');context.font='18px Arial';context.fillText('Browser 中文',10,20);
          const gl=document.createElement('canvas').getContext('webgl');
          document.querySelector('#identity').textContent=JSON.stringify({hardwareConcurrency:navigator.hardwareConcurrency,language:navigator.language,locale:Intl.DateTimeFormat().resolvedOptions().locale,timezone:Intl.DateTimeFormat().resolvedOptions().timeZone,canvas:canvas.toDataURL(),textWidth:context.measureText('Browser 中文').width,webgl:!!gl});
          const visits=Number(localStorage.getItem('visits')||0)+1;localStorage.setItem('visits',String(visits));document.querySelector('#visits').textContent='Visit '+visits;
        </script>`);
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

  const profile = (seed: number): Profile => ({ id: `seed-${seed}`, name: 'Worker', notes: '', tags: [], color: '#778877', engine: 'fingerprint', mode: 'persistent', locale: 'zh-CN', timezone: 'Asia/Singapore', viewport: { width: 1024, height: 768 }, seed, interaction: 'instant', proxy: null, startUrl: base, allowUnattendedWrites: false, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), lastUsedAt: null });
  async function launch(id: string, seed: number) {
    const item = profile(seed);
    return runtime.launch({ sessionId: id, profile: item, proxy: null, dataDir: join(root, item.id), artifactDir: join(root, 'artifacts'), uploadDir: join(root, 'uploads'), headless: true });
  }
  async function identity(id: string) {
    const records = await runtime.extract(id, { selector: '#identity' });
    return JSON.parse(records[0].text) as { hardwareConcurrency: number; locale: string; timezone: string; canvas: string; textWidth: number; webgl: boolean };
  }

  test('seeded identity and saved state survive restart through the public runtime', async () => {
    expect((await runtime.engines()).find(engine => engine.id === 'fingerprint')?.available).toBe(true);
    const first = await launch('worker-first', 1000);
    expect(first.version).toBe('150.0.7871.186');
    expect(first.metrics.memoryMb).toBeGreaterThan(0);
    const before = await identity('worker-first');
    expect(await runtime.draftDigest('worker-first')).toMatch(/^[0-9a-f]{64}$/);
    expect(before).toMatchObject({ locale: 'zh-CN', timezone: 'Asia/Singapore', webgl: true });
    expect(before.textWidth).toBeGreaterThan(50);
    expect((await runtime.verify('worker-first', { text: 'Visit 1' })).confirmed).toBe(true);
    await runtime.stop('worker-first');
    await launch('worker-second', 1000);
    expect(await identity('worker-second')).toEqual(before);
    expect((await runtime.verify('worker-second', { text: 'Visit 2' })).confirmed).toBe(true);
    await runtime.stop('worker-second');
    await launch('worker-other-seed', 2000);
    expect((await identity('worker-other-seed')).hardwareConcurrency).not.toBe(before.hardwareConcurrency);
    await runtime.stop('worker-other-seed');
  }, 90000);

  test('the worker uses authenticated HTTP proxies and cleans only its scoped orphan', async () => {
    let authenticated = 0;
    const proxy = createServer((request, response) => {
      if (request.headers['proxy-authorization'] !== `Basic ${Buffer.from('worker-user:worker-secret').toString('base64')}`) { response.writeHead(407, { 'Proxy-Authenticate': 'Basic realm="fixture"' }); response.end(); return; }
      authenticated++;
      const url = new URL(request.url!);
      if (url.port !== new URL(base).port || !['127.0.0.1', 'host.docker.internal'].includes(url.hostname)) { response.writeHead(403); response.end(); return; }
      url.hostname = '127.0.0.1';
      const forward = httpRequest(url, upstream => { response.writeHead(upstream.statusCode || 502, upstream.headers); upstream.pipe(response); });
      forward.on('error', () => { response.writeHead(502); response.end(); }); request.pipe(forward);
    });
    await new Promise<void>(resolve => proxy.listen(0, '127.0.0.1', resolve));
    const proxyPort = (proxy.address() as { port: number }).port;
    try {
      const item = profile(3000);
      await runtime.launch({ sessionId: 'worker-proxy', profile: item, proxy: { server: `http://127.0.0.1:${proxyPort}`, username: 'worker-user', password: 'worker-secret' }, dataDir: join(root, item.id), artifactDir: join(root, 'artifacts'), uploadDir: join(root, 'uploads'), headless: true });
      expect((await runtime.observe('worker-proxy')).title).toBe('Fingerprint fixture');
      expect(authenticated).toBeGreaterThan(0);
      const replacement = createBrowserRuntime({ dataDir: root });
      await replacement.stop('worker-proxy');
      await expect(runtime.info('worker-proxy')).rejects.toMatchObject({ code: 'SESSION_CLOSED' });
      await runtime.stop('worker-proxy');
      await replacement.close();
    } finally { proxy.closeAllConnections(); await new Promise<void>(resolve => proxy.close(() => resolve())); }
  }, 60000);

  test('the worker omits credentials from public page and collected URLs', async () => {
    await launch('worker-url-privacy', 4000);
    try {
      await runtime.act('worker-url-privacy', { type: 'navigate', url: `${base}/credential-start` });
      await runtime.act('worker-url-privacy', { type: 'click', selector: '#credential-link' });
      expect((await runtime.verify('worker-url-privacy', { urlIncludes: '/credential-destination', text: 'Source evidence 中文' })).confirmed).toBe(true);
      const safeUrl = new URL('/credential-destination?query=one%2Ftwo&repeat=1&repeat=2#section', workerUrl(base)).href;
      const info = await runtime.info('worker-url-privacy');
      const observation = await runtime.observe('worker-url-privacy');
      const records = await runtime.extract('worker-url-privacy', { selector: 'article' });
      expect(info.pages[0].url).toBe(safeUrl);
      expect(observation.url).toBe(safeUrl);
      expect(records[0]).toMatchObject({ text: 'Source evidence 中文', href: safeUrl, sourceUrl: safeUrl });
      expect(JSON.stringify({ info, observation, records })).not.toMatch(/synthetic-user|synthetic-password/);
      expect((await runtime.verify('worker-url-privacy', { urlIncludes: 'synthetic-user:synthetic-password@' })).confirmed).toBe(true);
    } finally { await runtime.stop('worker-url-privacy'); }
  }, 60000);

  test.skipIf(process.platform !== 'darwin')('Docker remains discoverable with a Finder-like minimal PATH', async () => {
    const { stdout } = await promisify(execFile)(process.execPath, ['--import', 'tsx', '--input-type=module', '-e', "import {createBrowserRuntime} from './src/runtime/browser-runtime.ts'; const runtime=createBrowserRuntime(); console.log(JSON.stringify(await runtime.engines())); await runtime.close();"], {
      cwd: process.cwd(), env: { ...process.env, PATH: '/usr/bin:/bin' }, timeout: 15000,
    });
    const engines = JSON.parse(stdout) as { id: string; available: boolean }[];
    expect(engines.find(engine => engine.id === 'fingerprint')?.available).toBe(true);
  });
});
