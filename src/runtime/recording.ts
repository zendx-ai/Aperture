import { spawn } from 'node:child_process';
import { access, mkdir, stat, unlink } from 'node:fs/promises';
import { constants } from 'node:fs';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import ffmpegPath from 'ffmpeg-static';
import type { Page } from 'patchright';
import type { RuntimeArtifact } from '../shared/types';

const maxBytes = 100 * 1024 * 1024;
const maxDurationMs = 10 * 60 * 1000;
const error = (message: string) => Object.assign(new Error(message), { code: 'RECORDING_ERROR' });
export interface Recorder { readonly active: boolean; stop(): Promise<RuntimeArtifact> }

export async function recordingAvailable(): Promise<boolean> {
  if (!ffmpegPath) return false;
  return access(ffmpegPath, constants.X_OK).then(() => true, () => false);
}

export async function startRecording(getPage: () => Page, directory: string, completed: (artifact: RuntimeArtifact | null) => void): Promise<Recorder> {
  if (!ffmpegPath) throw error('Recording is unavailable: ffmpeg is not installed for this platform.');
  await access(ffmpegPath, constants.X_OK).catch(() => { throw error('Recording is unavailable. Run npm rebuild ffmpeg-static to install its encoder.'); });
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const name = `browser-${new Date().toISOString().replace(/[:.]/g, '-')}-${randomUUID().slice(0, 8)}.webm`;
  const path = join(directory, name);
  const process = spawn(ffmpegPath, ['-hide_banner', '-loglevel', 'error', '-y', '-f', 'image2pipe', '-vcodec', 'mjpeg', '-framerate', '5', '-i', 'pipe:0', '-an', '-vf', 'scale=min(1280\\,iw):-2', '-c:v', 'libvpx', '-deadline', 'realtime', '-cpu-used', '8', '-b:v', '900k', '-fs', String(maxBytes), '-f', 'webm', path], { stdio: ['pipe', 'ignore', 'pipe'] });
  let detail = '';
  let active = true;
  let writing: Promise<void> | null = null;
  let stopPromise: Promise<RuntimeArtifact> | null = null;
  let timer: ReturnType<typeof setInterval> | undefined;
  let closed = false;
  let frames = 0;
  const started = Date.now();
  process.stderr.on('data', data => { detail = (detail + String(data)).slice(-1200); });
  process.stdin.on('error', () => {});
  const exited = new Promise<number | null>(resolve => {
    process.once('error', exception => { detail = exception.message; closed = true; resolve(-1); });
    process.once('close', code => { closed = true; resolve(code); });
  });
  await new Promise<void>((resolve, reject) => {
    process.once('spawn', resolve);
    process.once('error', () => reject(error('The video encoder could not start.')));
  });

  function stop(): Promise<RuntimeArtifact> {
    if (stopPromise) return stopPromise;
    active = false;
    clearInterval(timer);
    stopPromise = (async () => {
      try {
        await writing?.catch(() => {});
        if (!closed) process.stdin.end();
        const timeout = setTimeout(() => process.kill('SIGKILL'), 12000);
        const code = await exited;
        clearTimeout(timeout);
        if (code !== 0 || frames === 0) throw error(`Recording could not be finalized.${detail ? ` ${detail.split('\n').filter(Boolean).at(-1)?.slice(0, 160)}` : ''}`);
        const file = await stat(path);
        if (!file.size) throw error('The recording contains no frames.');
        const artifact = { path, name, mimeType: 'video/webm', bytes: file.size };
        completed(artifact);
        return artifact;
      } catch (exception) {
        if (!closed) process.kill('SIGKILL');
        await unlink(path).catch(() => {});
        completed(null);
        throw exception;
      }
    })();
    return stopPromise;
  }

  async function capture(): Promise<void> {
    if (!active || writing || process.stdin.writableNeedDrain || closed) return;
    if (Date.now() - started >= maxDurationMs) { void stop().catch(() => {}); return; }
    writing = (async () => {
      const page = getPage();
      if (page.isClosed()) throw error('The recorded page closed.');
      const frame = await page.screenshot({ type: 'jpeg', quality: 65, scale: 'css', timeout: 5000 });
      if (active && !closed && !process.stdin.destroyed) { process.stdin.write(frame); frames++; }
    })();
    try { await writing; }
    catch { active = false; clearInterval(timer); }
    finally { writing = null; }
    if (!active) void stop().catch(() => {});
  }

  // Bounded periodic capture drops ticks while a frame or encoder write is busy.
  await capture();
  if (!active) await stop();
  if (active) timer = setInterval(() => { void capture(); }, 200);
  void exited.then(() => { if (active) void stop().catch(() => {}); });
  return { get active() { return active; }, stop };
}
