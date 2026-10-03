import Fastify from 'fastify';
import cookie from '@fastify/cookie';
import multipart from '@fastify/multipart';
import staticFiles from '@fastify/static';
import { randomBytes, randomUUID, timingSafeEqual } from 'node:crypto';
import { createReadStream, createWriteStream, existsSync } from 'node:fs';
import { chmod, mkdir, readFile, rm, stat, writeFile } from 'node:fs/promises';
import { pipeline } from 'node:stream/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { ZodError } from 'zod';
import { Workspace } from '../core/workspace.js';
import type { BrowserRuntime, Principal } from '../shared/types.js';
import { parseCommand } from '../shared/commands.js';
import { redactUrlCredentialsInText } from '../shared/url.js';
import { registerLab } from './lab.js';

export interface ServerOptions { dataDir?: string; runtime?: BrowserRuntime; token?: string; assetDir?: string; devOrigin?: string }

export async function createServer(options: ServerOptions = {}) {
  const dataDir = resolve(options.dataDir ?? process.env.APERTURE_DATA_DIR ?? '.data');
  await mkdir(dataDir, { recursive: true, mode: 0o700 });
  await chmod(dataDir, 0o700);
  let workspace: Workspace | undefined;
  try {
  const tokenPath = join(dataDir, 'agent-token');
  let token = options.token;
  if (!token) {
    try { token = (await readFile(tokenPath, 'utf8')).trim(); }
    catch (error) {
      if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error;
      token = randomBytes(32).toString('hex');
      try { await writeFile(tokenPath, token, { mode: 0o600, flag: 'wx' }); }
      catch (writeError) { if ((writeError as NodeJS.ErrnoException).code !== 'EEXIST') throw writeError; token = (await readFile(tokenPath, 'utf8')).trim(); }
    }
  }
  if (token.length < 20) throw new Error('The local agent token is invalid. Restore or replace the private token file.');
  const uiToken = randomBytes(32).toString('hex');
  const runtime = options.runtime ?? (await import('../runtime/browser-runtime.js')).createBrowserRuntime({ dataDir });
  workspace = new Workspace({ dataDir, runtime });
  await workspace.initialize();
  const activeWorkspace = workspace;
  const app = Fastify({ logger: false, bodyLimit: 2 * 1024 * 1024, requestTimeout: 120000 });
  await app.register(cookie);
  await app.register(multipart, { limits: { fileSize: 20 * 1024 * 1024, files: 1, fields: 2 } });
  const same = (a: string | undefined, b: string) => {
    if (!a) return false;
    const left = Buffer.from(a); const right = Buffer.from(b);
    return left.length === right.length && timingSafeEqual(left, right);
  };
  const principal = (headers: Record<string, unknown>, cookies: Record<string, string | undefined>): Principal | null => {
    if (same(cookies.aperture_ui, uiToken)) return { kind: 'human', id: 'local-user' };
    const auth = typeof headers.authorization === 'string' ? headers.authorization : '';
    if (same(auth.startsWith('Bearer ') ? auth.slice(7) : undefined, token!)) {
      const candidate = typeof headers['x-aperture-client'] === 'string' ? headers['x-aperture-client'] : 'api-client';
      return { kind: 'agent', id: /^[\w .:@-]{1,100}$/.test(candidate) ? candidate : 'api-client' };
    }
    return null;
  };
  app.addHook('onRequest', async (request, reply) => {
    let host: URL;
    try { host = new URL('http://' + request.headers.host); } catch { return reply.code(403).send({ error: { code: 'HOST_FORBIDDEN', message: 'Use the local Aperture address.' } }); }
    const isLab = request.url === '/lab' || request.url.startsWith('/lab/');
    const permittedHosts = isLab ? ['localhost', '127.0.0.1', '[::1]', 'host.docker.internal'] : ['localhost', '127.0.0.1', '[::1]'];
    if (!permittedHosts.includes(host.hostname)) return reply.code(403).send({ error: { code: 'HOST_FORBIDDEN', message: 'Use the local Aperture address.' } });
    reply.header('X-Content-Type-Options', 'nosniff');
    reply.header('Referrer-Policy', 'no-referrer');
    reply.header('Content-Security-Policy', "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'");
    if (!request.url.startsWith('/api/')) return;
    reply.header('Cache-Control', 'no-store');
    const origin = request.headers.origin;
    if ((origin && origin !== host.origin && origin !== options.devOrigin) || request.headers['sec-fetch-site'] === 'cross-site') {
      return reply.code(403).send({ error: { code: 'ORIGIN_FORBIDDEN', message: 'This website cannot control your local workspace.' } });
    }
    if (request.url === '/api/bootstrap' || request.url === '/api/health') return;
    if (!principal(request.headers, request.cookies)) return reply.code(401).send({ error: { code: 'AUTH_REQUIRED', message: 'Open Aperture locally or supply your agent token.' } });
  });
  app.setErrorHandler((error, _request, reply) => {
    if (error instanceof ZodError) return reply.code(400).send({ error: { code: 'INVALID_COMMAND', message: redactUrlCredentialsInText(error.issues.map(i => i.path.join('.') + ': ' + i.message).join('; ')).slice(0,1600), details: [...new Set(error.issues.map(i => i.path.join('.') || 'command'))].join(', ').slice(0,1600) } });
    const err = error as Error & { code?: string; statusCode?: number; details?: string };
    const message = redactUrlCredentialsInText(err.message || 'The operation could not be completed.').slice(0,1600);
    const status = err.statusCode && err.statusCode >= 400 && err.statusCode < 600 ? err.statusCode : (err.code?.includes('NOT_FOUND') ? 404 : 400);
    return reply.code(status).send({ error: { code: err.code ?? 'OPERATION_FAILED', message, ...(err.details ? { details: redactUrlCredentialsInText(err.details).slice(0,1600) } : {}) } });
  });
  app.get('/api/health', async () => ({ ok: true, version: '0.1.0' }));
  app.get('/api/bootstrap', async (_request, reply) => {
    reply.setCookie('aperture_ui', uiToken, { path: '/', httpOnly: true, sameSite: 'strict', maxAge: 43200 });
    return { ok: true, version: '0.1.0' };
  });
  app.get('/api/state', async () => activeWorkspace.getState());
  app.post('/api/command', async request => activeWorkspace.execute(parseCommand(request.body), principal(request.headers, request.cookies)!));
  app.get<{ Params: { id: string } }>('/api/sessions/:id/preview.jpg', async (request, reply) => {
    const bytes = await activeWorkspace.preview(request.params.id);
    return reply.type('image/png').send(bytes);
  });
  app.get<{ Params: { id: string } }>('/api/artifacts/:id/file', async (request, reply) => {
    const artifact = activeWorkspace.artifactFile(request.params.id);
    reply.header('Content-Disposition', 'inline; filename*=UTF-8\'\'' + encodeURIComponent(artifact.name));
    return reply.type(artifact.mimeType).send(createReadStream(artifact.path));
  });
  app.post('/api/uploads', async request => {
    const file = await request.file();
    if (!file) throw new Error('Choose a file to upload.');
    const fileId = randomUUID();
    const uploadDir = join(dataDir, 'uploads');
    await mkdir(uploadDir, { recursive: true, mode: 0o700 });
    const target = join(uploadDir, fileId);
    try {
      await pipeline(file.file, createWriteStream(target, { flags: 'wx', mode: 0o600 }));
      if (file.file.truncated) throw new Error('Files must be smaller than 20 MB.');
      await writeFile(target + '.json', JSON.stringify({ name: file.filename, mimeType: file.mimetype }), { mode: 0o600 });
      return { fileId, name: file.filename, bytes: (await stat(target)).size };
    } catch (error) { await rm(target, { force: true }); throw error; }
  });
  app.get('/api/connection', async (request, reply) => {
    if (principal(request.headers, request.cookies)?.kind !== 'human') return reply.code(403).send({ error: { code: 'HUMAN_REQUIRED', message: 'Connection setup is available in the local application.' } });
    const endpoint = 'http://' + request.headers.host;
    const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), existsSync(resolve(dirname(fileURLToPath(import.meta.url)), '../../package.json')) ? '../..' : '..');
    const built = join(projectRoot, 'dist-server', 'mcp.js');
    const args = existsSync(built) ? [built] : ['--import', fileURLToPath(import.meta.resolve('tsx')), join(projectRoot, 'src/adapters/mcp.ts')];
    return { endpoint, version: '0.1.0', tokenConfigured: true, mcp: { command: process.execPath, args, env: { APERTURE_URL: endpoint, APERTURE_DATA_DIR: dataDir, ...(process.versions.electron ? { ELECTRON_RUN_AS_NODE: '1' } : {}) } }, examples: { curl: 'curl -H "Authorization: Bearer $APERTURE_TOKEN" ' + endpoint + '/api/state', cli: 'npm run cli -- state' } };
  });
  app.post('/api/connection/reveal-token', async (request, reply) => {
    if (principal(request.headers, request.cookies)?.kind !== 'human') return reply.code(403).send({ error: { code: 'HUMAN_REQUIRED', message: 'Copy the token from the local application.' } });
    return { token };
  });
  await registerLab(app, dataDir);
  const assetDir = resolve(options.assetDir ?? 'dist');
  if (existsSync(join(assetDir, 'index.html'))) {
    await app.register(staticFiles, { root: assetDir, prefix: '/', index: false });
    app.get('/', async (_req, reply) => reply.sendFile('index.html'));
    app.setNotFoundHandler((request, reply) => request.url.startsWith('/api/') ? reply.code(404).send({ error: { code: 'NOT_FOUND', message: 'No such API route.' } }) : reply.sendFile('index.html'));
  } else {
    app.get('/', async (_req, reply) => reply.type('text/html').send('<!doctype html><title>Aperture</title><h1>Aperture is running</h1><p>Run npm run dev:ui for development, or npm run build to serve the workspace here.</p>'));
  }
  app.addHook('onClose', async () => { await activeWorkspace.close(); });
  await app.ready();
  return { app, workspace: activeWorkspace, token };
  } catch (error) { await workspace?.close().catch(() => {}); throw error; }
}
