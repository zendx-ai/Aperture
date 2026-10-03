import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { createHash } from 'node:crypto';
import { chromium, type Browser, type BrowserContext } from 'patchright';
import type { RuntimeLaunch } from '../shared/types';
import { dockerExecutable } from './docker-executable';

const execute = promisify(execFile);
export const fingerprintImage = 'aperture/fingerprint:150.0.7871.186';
const digest = '48eff860053efd9ad498d51370f0a1f59f983df39c02a72ad2a8682cdead4055';
const fail = (code: string, message: string) => Object.assign(new Error(message), { code });
export const containerName = (id: string) => `aperture-session-${createHash('sha256').update(id).digest('hex').slice(0, 24)}`;
const delay = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));

export async function docker(args: string[], timeout = 15_000): Promise<string> {
  const { stdout } = await execute(dockerExecutable(), args, { timeout, maxBuffer: 2 * 1024 * 1024 });
  return stdout.trim();
}

export async function fingerprintAvailability(): Promise<{ available: boolean; reason?: string }> {
  try {
    const metadata = await docker(['image', 'inspect', fingerprintImage, '--format', '{{index .Config.Labels "io.aperture.engine.sha256"}}:{{index .Config.Labels "io.aperture.input.origin"}}'], 4000);
    if (metadata !== `${digest}:x11-corner-v1`) return { available: false, reason: 'The worker image needs the current engine and pointer initialization. Run npm run setup:fingerprint.' };
    return { available: true };
  } catch { return { available: false, reason: 'Start Docker Desktop, then run npm run setup:fingerprint.' }; }
}

export async function cleanupWorker(sessionId: string, force = false, run: typeof docker = docker): Promise<void> {
  const name = containerName(sessionId);
  async function inspect(target: string): Promise<{ id: string; session: string; running: boolean } | null> {
    try {
      return JSON.parse(await run(['inspect', target, '--format', '{"id":{{json .Id}},"session":{{json (index .Config.Labels "io.aperture.session")}},"running":{{json .State.Running}}}'], 4000));
    } catch (error) {
      const stderr = String((error as { stderr?: string }).stderr || '');
      if (/No such (object|container):/i.test(stderr) && stderr.includes(target)) return null;
      throw fail('CLEANUP_UNCONFIRMED', 'Docker did not confirm the worker state. Its ownership is retained; retry stop when Docker is available.');
    }
  }
  const original = await inspect(name);
  if (!original) return;
  if (original.session !== sessionId) throw fail('WORKER_OWNERSHIP_ERROR', 'The container name belongs to a different owner; it was not changed.');
  // Use the immutable container ID so a replaced name can never target another worker.
  if (!force && original.running) await run(['stop', '--time', '5', original.id], 8000).catch(() => {});
  if (!await inspect(original.id)) return;
  await run(['rm', '--force', original.id], 8000).catch(() => {});
  if (await inspect(original.id)) throw fail('CLEANUP_UNCONFIRMED', 'The worker still exists after cleanup. Its ownership is retained; retry stop.');
}

export function workerUrl(value: string): string {
  if (value === 'about:blank') return value;
  const url = new URL(value);
  if (['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)) url.hostname = 'host.docker.internal';
  return url.href;
}

export async function launchWorker(input: RuntimeLaunch): Promise<{ context: BrowserContext; browser: Browser; name: string }> {
  const availability = await fingerprintAvailability();
  if (!availability.available) throw fail('ENGINE_UNAVAILABLE', availability.reason!);
  const name = containerName(input.sessionId);
  for (const path of [input.dataDir, input.uploadDir]) if (path.includes(',')) throw fail('ENGINE_LAUNCH_FAILED', 'Docker profile and upload paths cannot contain commas.');
  const uid = process.getuid?.() ?? 1000;
  const gid = process.getgid?.() ?? 1000;
  const args = ['run', '--detach', '--rm', '--init', '--name', name,
    '--label', `io.aperture.session=${input.sessionId}`, '--label', 'io.aperture.managed=true',
    '--platform', 'linux/amd64', '--memory', '1536m', '--cpus', '2', '--shm-size', '512m', '--pids-limit', '256',
    '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges', '--read-only', '--tmpfs', '/tmp:rw,size=512m,mode=1777',
    '--user', `${uid}:${gid}`, '--publish', '127.0.0.1::9222',
    '--mount', `type=bind,source=${input.dataDir},target=/profile`,
    '--mount', `type=bind,source=${input.uploadDir},target=/uploads,readonly`,
    '--env', `APERTURE_SEED=${input.profile.seed}`, '--env', `APERTURE_LOCALE=${input.profile.locale}`,
    '--env', `APERTURE_TIMEZONE=${input.profile.timezone}`, '--env', `APERTURE_WIDTH=${input.profile.viewport.width}`,
    '--env', `APERTURE_HEIGHT=${input.profile.viewport.height}`];
  if (input.proxy) args.push('--env', `APERTURE_PROXY=${workerUrl(input.proxy.server).replace(/\/$/, '')}`);
  if (process.platform === 'linux') args.push('--add-host', 'host.docker.internal:host-gateway');
  args.push(fingerprintImage);
  try {
    await docker(args, 30000);
    const port = await docker(['inspect', name, '--format', '{{(index (index .NetworkSettings.Ports "9222/tcp") 0).HostPort}}']);
    const endpoint = `http://127.0.0.1:${port}`;
    let lastError: unknown;
    for (let attempt = 0; attempt < 120; attempt++) {
      try {
        const response = await fetch(`${endpoint}/json/version`, { signal: AbortSignal.timeout(700) });
        if (!response.ok) throw new Error('CDP not ready');
        const version = await response.json() as { webSocketDebuggerUrl: string };
        const ws = new URL(version.webSocketDebuggerUrl);
        ws.host = new URL(endpoint).host;
        const browser = await chromium.connectOverCDP(ws.href, { timeout: 15000 });
        const context = browser.contexts()[0];
        if (!context) { await browser.close(); throw new Error('No persistent browser context'); }
        return { context, browser, name };
      } catch (error) { lastError = error; }
      if (attempt % 10 === 0) {
        const running = await docker(['inspect', name, '--format', '{{.State.Running}}'], 2000).catch(() => 'false');
        if (running !== 'true') break;
      }
      await delay(250);
    }
    throw lastError || new Error('CDP startup timed out');
  } catch {
    await cleanupWorker(input.sessionId, true);
    throw fail('ENGINE_LAUNCH_FAILED', 'The fingerprint worker did not become ready. Check Docker resources and rebuild with npm run setup:fingerprint.');
  }
}

export async function workerMemory(sessionId: string): Promise<number | null> {
  try {
    const value = await docker(['stats', '--no-stream', '--format', '{{.MemUsage}}', containerName(sessionId)], 5000);
    const match = /^([\d.]+)\s*(B|KiB|MiB|GiB)/.exec(value);
    if (!match) return null;
    return Number(match[1]) * ({ B: 1 / 1048576, KiB: 1 / 1024, MiB: 1, GiB: 1024 }[match[2]] ?? 0);
  } catch { return null; }
}
