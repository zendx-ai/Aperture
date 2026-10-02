import { createHash } from 'node:crypto';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdir, readFile, writeFile, unlink } from 'node:fs/promises';
import { join } from 'node:path';
import type { Browser } from 'patchright';

const execute = promisify(execFile);
interface Owner { sessionId: string; pid: number; started: string; profileDirectory: string }
const file = (directory: string, id: string) => join(directory, `${createHash('sha256').update(id).digest('hex')}.json`);
const unresolved = () => Object.assign(new Error('Native browser termination could not be confirmed. Ownership is retained; retry stop.'), { code: 'CLEANUP_UNCONFIRMED' });

async function processIdentity(pid: number): Promise<{ started: string; command: string }> {
  const [started, command] = await Promise.all([
    execute('ps', ['-p', String(pid), '-o', 'lstart='], { timeout: 2000 }),
    execute('ps', ['-p', String(pid), '-o', 'command='], { timeout: 2000 }),
  ]);
  return { started: started.stdout.trim(), command: command.stdout.trim() };
}

export async function saveNativeOwner(directory: string, sessionId: string, profileDirectory: string, browser: Browser | null): Promise<void> {
  if (!browser || process.platform === 'win32') return;
  const cdp = await browser.newBrowserCDPSession();
  try {
    const { processInfo } = await cdp.send('SystemInfo.getProcessInfo');
    const pid = processInfo.find(item => item.type === 'browser')?.id;
    if (!pid || pid <= 1) return;
    const identity = await processIdentity(pid);
    if (!identity.command.includes(`--user-data-dir=${profileDirectory}`)) return;
    await mkdir(directory, { recursive: true, mode: 0o700 });
    const owner: Owner = { sessionId, pid, profileDirectory, started: identity.started };
    await writeFile(file(directory, sessionId), JSON.stringify(owner), { mode: 0o600 });
  } finally { await cdp.detach().catch(() => {}); }
}

export async function removeNativeOwner(directory: string, sessionId: string): Promise<void> {
  try { await unlink(file(directory, sessionId)); }
  catch (error) { if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw unresolved(); }
}

export async function cleanupNativeOwner(directory: string, sessionId: string): Promise<boolean> {
  let owner: Owner;
  try { owner = JSON.parse(await readFile(file(directory, sessionId), 'utf8')) as Owner; }
  catch (error) { if ((error as NodeJS.ErrnoException).code === 'ENOENT') return false; throw unresolved(); }
  if (owner.sessionId !== sessionId || !Number.isInteger(owner.pid) || owner.pid <= 1 || owner.pid === process.pid || process.platform === 'win32') throw unresolved();
  async function inspect() {
    try { return await processIdentity(owner.pid); }
    catch {
      try { process.kill(owner.pid, 0); }
      catch (error) { if ((error as NodeJS.ErrnoException).code === 'ESRCH') return null; }
      throw unresolved();
    }
  }
  function same(identity: { started: string; command: string } | null): boolean {
    return !!identity && identity.started === owner.started && identity.command.includes(`--user-data-dir=${owner.profileDirectory}`);
  }
  const identity = await inspect();
  if (same(identity)) {
    process.kill(owner.pid, 'SIGTERM');
    for (let attempt = 0; attempt < 30; attempt++) {
      if (!same(await inspect())) break;
      await new Promise(resolve => setTimeout(resolve, 100));
    }
    if (same(await inspect())) process.kill(owner.pid, 'SIGKILL');
    for (let attempt = 0; attempt < 20 && same(await inspect()); attempt++) await new Promise(resolve => setTimeout(resolve, 100));
    if (same(await inspect())) throw unresolved();
  }
  await removeNativeOwner(directory, sessionId);
  return true;
}
