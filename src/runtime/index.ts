import { chromium, type BrowserContext, type Browser, type Page, type ElementHandle, type CDPSession } from 'patchright';
import { existsSync } from 'node:fs';
import { mkdir, realpath, stat, readFile } from 'node:fs/promises';
import { createHash, randomUUID } from 'node:crypto';
import { basename, resolve, sep, join } from 'node:path';
import { tmpdir } from 'node:os';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { cleanupWorker, fingerprintAvailability, launchWorker, workerMemory, workerUrl } from './worker';
import { startRecording, recordingAvailable, type Recorder } from './recording';
import { cleanupNativeOwner, removeNativeOwner, saveNativeOwner } from './native-owner';
import { browserDraftDigest } from './draft-digest';
import { NaturalInput, NaturalInputError } from './natural-input';
import { publicUrl, redactUrlCredentialsInText } from '../shared/url';
import { COMMAND_LIMITS } from '../shared/limits';
import type { BrowserRuntime, BrowserAction, EngineStatus, Observation, ResearchRecord, RuntimeArtifact, RuntimeLaunch, RuntimeSessionInfo, SessionMetrics, Verification, ExtractInput } from '../shared/types';

export class RuntimeError extends Error {
  constructor(public code: string, message: string) { super(message); this.name = 'RuntimeError'; }
}

interface Reference { handle: ElementHandle; revision: number }
interface PageState { id: string; page: Page; revision: number; refs: Map<string, Reference>; cdp: CDPSession | null; naturalInput: NaturalInput }
interface Running {
  input: RuntimeLaunch;
  context: BrowserContext;
  browser: Browser | null;
  version: string;
  pages: Map<string, PageState>;
  pendingPages: Set<Promise<unknown>>;
  activePageId: string | null;
  metrics: SessionMetrics;
  closed: boolean;
  stopping: boolean;
  lastMemorySample: number;
  recorder: Recorder | null;
  recordingArtifacts: RuntimeArtifact[];
}

function nativeExecutables(): string[] {
  const candidates = [
    process.env.APERTURE_CHROMIUM_PATH,
    chromium.executablePath(),
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
    process.env.PROGRAMFILES && `${process.env.PROGRAMFILES}\\Google\\Chrome\\Application\\chrome.exe`,
    process.env.LOCALAPPDATA && `${process.env.LOCALAPPDATA}\\Google\\Chrome\\Application\\chrome.exe`,
  ];
  return [...new Set(candidates.filter((path): path is string => !!path && existsSync(path)))];
}

const nativeExecutable = () => nativeExecutables()[0];

function abort(signal?: AbortSignal): void {
  if (signal?.aborted) throw new RuntimeError('ACTION_CANCELLED', 'Browser input was cancelled. Inspect the page before retrying a consequential action.');
}

async function pause(ms: number, signal?: AbortSignal): Promise<void> {
  abort(signal);
  await new Promise<void>((resolveWait, reject) => {
    const onAbort = () => { clearTimeout(timer); signal?.removeEventListener('abort', onAbort); reject(new RuntimeError('ACTION_CANCELLED', 'Browser input was cancelled.')); };
    const timer = setTimeout(() => { signal?.removeEventListener('abort', onAbort); resolveWait(); }, ms);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

function urlForNavigation(value: string): string {
  if (value === 'about:blank') return value;
  let url: URL;
  try { url = new URL(value.includes('://') ? value : `https://${value}`); }
  catch { throw new RuntimeError('INVALID_URL', 'Enter a valid HTTP or HTTPS address.'); }
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new RuntimeError('INVALID_URL', 'Browser navigation supports HTTP and HTTPS addresses without embedded credentials.');
  return url.href;
}

function validateProxy(input: RuntimeLaunch['proxy']): void {
  if (!input) return;
  let url: URL;
  try { url = new URL(input.server); }
  catch { throw new RuntimeError('PROXY_ERROR', 'Proxy server must include http://, https://, or socks5:// and a valid host.'); }
  if (!['http:', 'https:', 'socks5:'].includes(url.protocol) || url.username || url.password || (url.pathname && url.pathname !== '/') || url.search || url.hash) throw new RuntimeError('PROXY_ERROR', 'Use a supported proxy URL; supply credentials in the separate username and password fields.');
  if (url.protocol === 'socks5:' && (input.username || input.password)) throw new RuntimeError('PROXY_ERROR', 'Authenticated SOCKS5 is unsupported. Use an authenticated HTTP/HTTPS proxy or a SOCKS5 proxy without authentication.');
}

function cleanError(error: unknown, running?: Running): string {
  let message = error instanceof Error ? redactUrlCredentialsInText(error.message).split('\n')[0] : 'Browser operation failed';
  for (const secret of [running?.input.proxy?.password, running?.input.proxy?.username]) if (secret) message = message.split(secret).join('[redacted]');
  return message.slice(0, 220);
}

function emptyMetrics(): SessionMetrics {
  return { memoryMb: null, memorySource: 'Unavailable; not sampled', responseBytes: 0, requests: 0, failedRequests: 0, actions: 0 };
}

export function createBrowserRuntime(options: { dataDir?: string } = {}): BrowserRuntime {
  const sessions = new Map<string, Running>();
  const stoppedSessions = new Set<string>();
  const ownerDirectory = join(options.dataDir || join(tmpdir(), `aperture-${process.getuid?.() ?? 'local'}`), 'runtime-owners');
  let nativeVersion: string | null = null;
  let engineCache: { at: number; availability: { available: boolean; reason?: string } } | null = null;

  function get(id: string): Running {
    const session = sessions.get(id);
    if (!session || session.closed) throw new RuntimeError('SESSION_CLOSED', 'This browser session has closed. Start the saved profile again.');
    return session;
  }

  function current(session: Running, pageId?: string): PageState {
    const page = session.pages.get(pageId || session.activePageId || '');
    if (!page || page.page.isClosed()) throw new RuntimeError('PAGE_CLOSED', 'The selected page is no longer open. Select another page or open a new one.');
    return page;
  }

  function clearRefs(state: PageState): void {
    for (const reference of state.refs.values()) void reference.handle.dispose().catch(() => {});
    state.refs.clear();
  }

  async function addPage(session: Running, page: Page): Promise<PageState> {
    const existing = [...session.pages.values()].find(item => item.page === page);
    if (existing) return existing;
    const state: PageState = { id: randomUUID(), page, revision: 1, refs: new Map(), cdp: null, naturalInput: new NaturalInput(page, () => session.activePageId === state.id ? state.revision : NaN, session.input.profile.engine === 'chromium' && process.platform === 'darwin') };
    session.pages.set(state.id, state);
    if (!session.activePageId) session.activePageId = state.id;
    page.on('framenavigated', frame => { if (frame === page.mainFrame()) { state.revision++; clearRefs(state); } });
    page.on('close', () => {
      clearRefs(state);
      session.pages.delete(state.id);
      if (session.activePageId === state.id) session.activePageId = session.pages.keys().next().value || null;
    });
    page.on('crash', () => { state.revision++; clearRefs(state); });
    try {
      state.cdp = await session.context.newCDPSession(page);
      if (session.input.profile.engine === 'fingerprint') {
        await page.setViewportSize(session.input.profile.viewport);
        await state.cdp.send('Emulation.setLocaleOverride', { locale: session.input.profile.locale });
        await state.cdp.send('Emulation.setTimezoneOverride', { timezoneId: session.input.profile.timezone });
        if (session.input.proxy?.username || session.input.proxy?.password) {
          const cdp = state.cdp;
          const proxy = session.input.proxy;
          const attempts = new Set<string>();
          cdp.on('Fetch.requestPaused', event => { void cdp.send('Fetch.continueRequest', { requestId: event.requestId }).catch(() => {}); });
          cdp.on('Fetch.authRequired', event => {
            const provide = event.authChallenge.source === 'Proxy' && !attempts.has(event.requestId);
            attempts.add(event.requestId);
            void cdp.send('Fetch.continueWithAuth', { requestId: event.requestId, authChallengeResponse: provide ? { response: 'ProvideCredentials', username: proxy.username || '', password: proxy.password || '' } : { response: event.authChallenge.source === 'Proxy' ? 'CancelAuth' : 'Default' } }).catch(() => {});
          });
          await cdp.send('Fetch.enable', { handleAuthRequests: true });
        }
      }
      await state.cdp.send('Network.enable');
      state.cdp.on('Network.loadingFinished', event => { session.metrics.responseBytes += Math.max(0, event.encodedDataLength || 0); });
    } catch (error) {
      if (!page.isClosed()) throw error;
    }
    return state;
  }

  async function info(id: string): Promise<RuntimeSessionInfo> {
    const session = get(id);
    await Promise.allSettled([...session.pendingPages]);
    const pages = await Promise.all([...session.pages.values()].filter(item => !item.page.isClosed()).map(async item => ({ id: item.id, url: publicUrl(item.page.url()), title: await item.page.title().catch(() => '') })));
    if (Date.now() - session.lastMemorySample > 5000) {
      session.lastMemorySample = Date.now();
      if (session.input.profile.engine === 'fingerprint') {
        session.metrics.memoryMb = await workerMemory(id);
        session.metrics.memorySource = session.metrics.memoryMb === null ? 'Docker memory unavailable' : 'Docker container memory; includes browser and display helpers';
      } else if (session.browser && process.platform !== 'win32') {
        let cdp: CDPSession | null = null;
        try {
          cdp = await session.browser.newBrowserCDPSession();
          const { processInfo } = await cdp.send('SystemInfo.getProcessInfo');
          const pids = processInfo.map(item => item.id).filter(pid => Number.isInteger(pid) && pid > 0);
          if (pids.length) {
            const { stdout } = await promisify(execFile)('ps', ['-o', 'rss=', '-p', pids.join(',')], { timeout: 2000 });
            session.metrics.memoryMb = stdout.trim().split(/\s+/).reduce((sum, value) => sum + Number(value), 0) / 1024;
            session.metrics.memorySource = 'Browser process RSS sum; shared pages may be counted more than once';
          }
        } catch { session.metrics.memoryMb = null; session.metrics.memorySource = 'Native browser memory unavailable'; }
        finally { await cdp?.detach().catch(() => {}); }
      }
    }
    return { version: session.version, pages, activePageId: session.activePageId, metrics: { ...session.metrics }, recording: session.recorder?.active || false };
  }

  async function observe(id: string, pageId?: string): Promise<Observation> {
    const session = get(id);
    const state = current(session, pageId);
    const revision = state.revision;
    const array = await state.page.evaluateHandle(() => Array.from(document.querySelectorAll('a[href],button,input:not([type="hidden"]),textarea,select,[role="button"],[role="link"],[contenteditable="true"],[tabindex]')).filter(element => {
      const rect = element.getBoundingClientRect();
      const style = getComputedStyle(element);
      return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none' && style.opacity !== '0';
    }).slice(0, 150));
    const metadata = await array.evaluate(elements => elements.map(element => {
      const input = element as HTMLInputElement;
      const tag = element.tagName.toLowerCase();
      const type = tag === 'input' ? input.type : undefined;
      const labels = 'labels' in input && input.labels ? Array.from(input.labels).map(label => label.innerText).join(' ') : '';
      const labelled = (element.getAttribute('aria-labelledby') || '').split(/\s+/).map(id => document.getElementById(id)?.textContent || '').join(' ');
      const name = element.getAttribute('aria-label') || labelled.trim() || labels || (element as HTMLElement).innerText || element.getAttribute('placeholder') || element.getAttribute('title') || element.getAttribute('name') || tag;
      const role = element.getAttribute('role') || (tag === 'button' ? 'button' : tag === 'a' ? 'link' : tag === 'select' ? 'combobox' : type === 'checkbox' ? 'checkbox' : type === 'radio' ? 'radio' : ['input', 'textarea'].includes(tag) || element.getAttribute('contenteditable') === 'true' ? 'textbox' : tag);
      const sensitive = type === 'password' || /password|one-time-code|cc-/.test(element.getAttribute('autocomplete') || '');
      return { role, name: name.trim().replace(/\s+/g, ' ').slice(0, 180), tag, type, ...(!sensitive && ['input', 'textarea', 'select'].includes(tag) ? { value: String(input.value || '').slice(0, 1000) } : {}) };
    }));
    const properties = await array.getProperties();
    const elements: Observation['elements'] = [];
    for (let i = 0; i < metadata.length; i++) {
      const handle = properties.get(String(i))?.asElement();
      if (!handle) continue;
      const ref = `${state.id}:${revision}:${randomUUID().slice(0, 8)}`;
      state.refs.set(ref, { handle, revision });
      elements.push({ ref, ...metadata[i] });
    }
    await array.dispose();
    while (state.refs.size > 600) {
      const first = state.refs.keys().next().value!;
      void state.refs.get(first)!.handle.dispose().catch(() => {});
      state.refs.delete(first);
    }
    const title = await state.page.title();
    const text = (await state.page.locator('body').innerText({ timeout: 3000 }).catch(() => '')).slice(0, 20000);
    if (revision !== state.revision) throw new RuntimeError('STALE_OBSERVATION', 'The page navigated while being observed. Read the current page again.');
    return { sessionId: id, pageId: state.id, revision, url: publicUrl(state.page.url()), title, capturedAt: new Date().toISOString(), text, elements };
  }

  async function target(state: PageState, action: { ref?: string; selector?: string; revision?: number }, signal?: AbortSignal): Promise<ElementHandle> {
    abort(signal);
    if (action.revision !== undefined && action.revision !== state.revision) throw new RuntimeError('STALE_OBSERVATION', 'This action targets an older page document. Observe the page again.');
    let handle: ElementHandle | null = null;
    if (action.ref) {
      const reference = state.refs.get(action.ref);
      if (!reference || reference.revision !== state.revision) throw new RuntimeError('STALE_OBSERVATION', 'The reference has expired or belongs to another page. Observe the selected page again.');
      handle = reference.handle;
    } else if (action.selector) handle = await state.page.locator(action.selector).first().elementHandle({ timeout: 2000 });
    if (!handle) throw new RuntimeError('TARGET_NOT_FOUND', 'Provide a current element reference or a selector that matches the page.');
    const connected = await handle.evaluate(element => element.isConnected).catch(() => false);
    if (!connected) throw new RuntimeError('STALE_OBSERVATION', 'The referenced element was replaced. Observe the page again.');
    abort(signal);
    return handle;
  }

  async function waitForDocument(state: PageState, signal?: AbortSignal): Promise<void> {
    abort(signal);
    await new Promise<void>((resolveReady, reject) => {
      let settled = false;
      const finish = (error?: Error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        state.page.off('domcontentloaded', loaded);
        state.page.off('close', closed);
        signal?.removeEventListener('abort', cancelled);
        error ? reject(error) : resolveReady();
      };
      const loaded = () => finish();
      const closed = () => finish(new RuntimeError('PAGE_CLOSED', 'The page closed while loading.'));
      const cancelled = () => {
        // The navigation has committed. Only this passive readiness wait remains;
        // acknowledge stopLoading before handing control back to the coordinator.
        void (state.cdp?.send('Page.stopLoading') || Promise.resolve()).catch(() => {}).finally(() => finish(new RuntimeError('ACTION_CANCELLED', 'Navigation was cancelled. Inspect the current page before continuing.')));
      };
      const timeout = setTimeout(() => finish(new RuntimeError('NAVIGATION_TIMEOUT', 'The document did not become ready within 15 seconds.')), 15000);
      state.page.on('domcontentloaded', loaded);
      state.page.on('close', closed);
      signal?.addEventListener('abort', cancelled, { once: true });
      void state.page.evaluate(() => document.readyState).then(ready => { if (ready !== 'loading') finish(); }, error => finish(new RuntimeError('BROWSER_ACTION_FAILED', cleanError(error))));
      if (signal?.aborted) cancelled();
    });
  }

  async function act(id: string, action: BrowserAction, signal?: AbortSignal): Promise<void> {
    const session = get(id);
    abort(signal);
    const cancelNavigation = () => {
      const page = session.pages.get(session.activePageId || '');
      if (page?.cdp) void page.cdp.send('Page.stopLoading').catch(() => {});
    };
    signal?.addEventListener('abort', cancelNavigation, { once: true });
    session.metrics.actions++;
    try {
      if (action.type === 'newPage') {
        const page = await session.context.newPage();
        const entry = await addPage(session, page);
        await Promise.all([...session.pendingPages]);
        session.activePageId = entry.id;
        abort(signal);
        if (action.url) {
          await page.goto(session.input.profile.engine === 'fingerprint' ? workerUrl(urlForNavigation(action.url)) : urlForNavigation(action.url), { waitUntil: 'commit', timeout: 30000 });
          await waitForDocument(entry, signal);
        }
        return;
      }
      if (action.type === 'switchPage' || action.type === 'closePage') {
        const entry = current(session, action.pageId);
        if (action.type === 'closePage') await entry.page.close();
        else { session.activePageId = entry.id; await entry.page.bringToFront(); }
        return;
      }
      const entry = current(session);
      const page = entry.page;
      const natural = session.input.profile.interaction === 'natural';
      switch (action.type) {
        case 'navigate': await page.goto(session.input.profile.engine === 'fingerprint' ? workerUrl(urlForNavigation(action.url)) : urlForNavigation(action.url), { waitUntil: 'commit', timeout: 30000 }); await waitForDocument(entry, signal); break;
        case 'back': await page.goBack({ waitUntil: 'commit', timeout: 15000 }); await waitForDocument(entry, signal); break;
        case 'forward': await page.goForward({ waitUntil: 'commit', timeout: 15000 }); await waitForDocument(entry, signal); break;
        case 'reload': await page.reload({ waitUntil: 'commit', timeout: 15000 }); await waitForDocument(entry, signal); break;
        case 'click': {
          const element = await target(entry, action, signal);
          try {
            if (natural) await entry.naturalInput.act(action, element, signal);
            else { abort(signal); await element.click({ timeout: 1500, noWaitAfter: true }); }
          } finally { if (!action.ref) await element.dispose().catch(() => {}); }
          break;
        }
        case 'fill': case 'type': {
          const element = await target(entry, action, signal);
          const documentRevision = entry.revision;
          try {
            if (action.type === 'fill' && await element.evaluate(element => (element as Element).tagName === 'SELECT')) { abort(signal); await element.selectOption(action.text, { timeout: 1500 }); }
            else if (natural) await entry.naturalInput.act(action, element, signal);
            else if (action.type === 'fill') { abort(signal); await element.fill(action.text, { timeout: 1500 }); }
            else {
              await element.focus();
              for (const character of Array.from(action.text)) {
                abort(signal);
                if (documentRevision !== entry.revision || !await element.evaluate(element => element.isConnected && (document.activeElement === element || element.contains(document.activeElement))).catch(() => false)) throw new RuntimeError('STALE_OBSERVATION', 'Input focus or the document changed while typing. Observe the page before continuing.');
                abort(signal); await page.keyboard.insertText(character);
              }
            }
          } finally { if (!action.ref) await element.dispose().catch(() => {}); }
          break;
        }
        case 'press':
          if (natural) await entry.naturalInput.act(action, undefined, signal);
          else { abort(signal); await page.keyboard.press(action.key); }
          break;
        case 'scroll':
          if (natural) await entry.naturalInput.act(action, undefined, signal);
          else { abort(signal); await page.mouse.wheel(action.x || 0, action.y); }
          break;
        case 'pointer':
          if (natural) await entry.naturalInput.act(action, undefined, signal);
          else { abort(signal); await page.mouse.click(action.x, action.y, { button: action.button || 'left' }); }
          break;
        case 'upload': {
          if (!/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i.test(action.fileId)) throw new RuntimeError('INVALID_FILE', 'Choose a file uploaded to this workspace.');
          const root = await realpath(session.input.uploadDir);
          const path = await realpath(resolve(root, action.fileId)).catch(() => { throw new RuntimeError('INVALID_FILE', 'The uploaded file is unavailable.'); });
          if (!path.startsWith(root + sep)) throw new RuntimeError('INVALID_FILE', 'The file is outside this workspace upload directory.');
          const file = await stat(path);
          if (!file.isFile() || file.size > 20 * 1024 * 1024) throw new RuntimeError('INVALID_FILE', 'Uploads must be regular files up to 20 MiB.');
          const metadataPath = await realpath(`${path}.json`).catch(() => null);
          if (metadataPath && !metadataPath.startsWith(root + sep)) throw new RuntimeError('INVALID_FILE', 'The upload metadata is outside this workspace upload directory.');
          const metadata = metadataPath ? await readFile(metadataPath, 'utf8').then(value => JSON.parse(value) as { name?: string; mimeType?: string }).catch(() => ({} as { name?: string; mimeType?: string })) : {} as { name?: string; mimeType?: string };
          const name = String(metadata.name || basename(path)).split(/[\\/]/).pop() || 'upload';
          const mimeType = /^[\w.+-]+\/[\w.+-]+$/.test(metadata.mimeType || '') ? metadata.mimeType! : 'application/octet-stream';
          const element = await target(entry, action, signal);
          const buffer = await readFile(path);
          try { abort(signal); await element.setInputFiles({ name, mimeType, buffer }, { timeout: 5000 }); }
          finally { if (!action.ref) await element.dispose().catch(() => {}); }
          break;
        }
      }
      abort(signal);
    } catch (error) {
      abort(signal);
      if (error instanceof RuntimeError) throw error;
      if (error instanceof NaturalInputError) throw new RuntimeError(error.code, error.message);
      const code = /ERR_PROXY|ERR_TUNNEL|PROXY_CONNECTION|407/.test(String(error)) ? 'PROXY_ERROR' : 'BROWSER_ACTION_FAILED';
      throw new RuntimeError(code, cleanError(error, session));
    } finally { signal?.removeEventListener('abort', cancelNavigation); }
  }

  async function verify(id: string, verification: Verification): Promise<{ confirmed: boolean; evidence: string }> {
    const session = get(id);
    if (!verification.selector && !verification.text && !verification.urlIncludes) return { confirmed: false, evidence: 'No observable verification condition was provided.' };
    const deadline = Date.now() + Math.max(0, Math.min(verification.timeoutMs ?? 2500, COMMAND_LIMITS.verificationMaxTimeoutMs));
    do {
      const page = current(session).page;
      try {
        const locator = verification.selector ? page.locator(verification.selector).first() : page.locator('body');
        const visible = !verification.selector || await locator.isVisible();
        const textMatches = !verification.text || (await locator.innerText({ timeout: 300 })).includes(verification.text);
        const url = page.url();
        const urlMatches = !verification.urlIncludes || url.includes(verification.urlIncludes) || publicUrl(url).includes(verification.urlIncludes);
        if (visible && textMatches && urlMatches) return { confirmed: true, evidence: `Observed the requested ${[verification.selector && 'visible element', verification.text && 'text', verification.urlIncludes && 'URL'].filter(Boolean).join(', ')} at ${new Date().toISOString()}. This verifies the stated page condition.` };
      } catch {}
      if (Date.now() >= deadline) break;
      await pause(100);
    } while (Date.now() <= deadline);
    return { confirmed: false, evidence: 'The requested page condition was not observed before the deadline. The external outcome remains unconfirmed.' };
  }

  async function stop(id: string): Promise<RuntimeArtifact[]> {
    const session = sessions.get(id);
    if (!session) {
      if (stoppedSessions.has(id)) return [];
      if (!await cleanupNativeOwner(ownerDirectory, id)) await cleanupWorker(id);
      stoppedSessions.add(id);
      return [];
    }
    session.stopping = true;
    if (session.recorder) await session.recorder.stop().catch(() => {});
    try {
      if (session.input.profile.engine === 'fingerprint') {
        await session.context.close().catch(() => {});
        await cleanupWorker(id);
      } else {
        try { await session.context.close(); }
        catch { throw new RuntimeError('CLEANUP_UNCONFIRMED', 'Native Chromium did not acknowledge closing. Ownership is retained; retry stop.'); }
        await cleanupNativeOwner(ownerDirectory, id);
      }
    } catch (error) { session.stopping = false; throw error; }
    sessions.delete(id);
    stoppedSessions.add(id);
    return session.recordingArtifacts.splice(0);
  }

  return {
    async engines(): Promise<EngineStatus[]> {
      if (!engineCache || Date.now() - engineCache.at > (engineCache.availability.available ? 30000 : 3000)) engineCache = { at: Date.now(), availability: await fingerprintAvailability() };
      const captureCapabilities = await recordingAvailable() ? ['screenshots', 'recording'] : ['screenshots'];
      return [
        { id: 'chromium', name: 'Native Chromium', available: !!nativeExecutable(), version: nativeVersion, description: 'A native browser with persistent state and the host rendering identity. No seed-based fingerprint spoofing.', reason: nativeExecutable() ? undefined : 'Run npm run setup:browser or install Google Chrome.', capabilities: ['persistent-profile', 'native-host-identity', 'proxy', 'locale', 'timezone', ...captureCapabilities] },
        { id: 'fingerprint', name: 'Fingerprint Chromium · Linux worker', available: engineCache.availability.available, version: engineCache.availability.available ? '150.0.7871.186' : null, description: 'Experimental seed-based Linux browser. Canvas spoofing is disabled; WebGL uses fixed software rendering. Not native host identity or verified detector resistance.', reason: engineCache.availability.reason, capabilities: ['persistent-profile', 'seeded-identity', 'linux-worker', 'software-webgl', 'canvas-spoofing-disabled', 'proxy', 'locale', 'timezone', ...captureCapabilities] },
      ];
    },
    async launch(input): Promise<RuntimeSessionInfo> {
      input = { ...input, dataDir: resolve(input.dataDir), artifactDir: resolve(input.artifactDir), uploadDir: resolve(input.uploadDir) };
      if (sessions.has(input.sessionId)) throw new RuntimeError('SESSION_EXISTS', 'This session is already running.');
      stoppedSessions.delete(input.sessionId);
      if ([...sessions.values()].some(session => resolve(session.input.dataDir) === resolve(input.dataDir))) throw new RuntimeError('PROFILE_BUSY', 'This profile still has an owned browser or unresolved cleanup. Stop it successfully before starting another session.');
      validateProxy(input.proxy);
      const executablePath = nativeExecutable();
      if (input.profile.engine === 'chromium' && !executablePath) throw new RuntimeError('ENGINE_UNAVAILABLE', 'Install Google Chrome or run npm run setup:browser.');
      await mkdir(input.dataDir, { recursive: true, mode: 0o700 });
      let context: BrowserContext;
      let browser: Browser | null;
      try {
        if (input.profile.engine === 'fingerprint') ({ context, browser } = await launchWorker(input));
        else {
          let launched: BrowserContext | undefined;
          let failure: unknown;
          for (const candidate of nativeExecutables()) {
            try {
              launched = await chromium.launchPersistentContext(input.dataDir, { executablePath: candidate, headless: input.headless, viewport: input.profile.viewport, locale: input.profile.locale, timezoneId: input.profile.timezone, acceptDownloads: true, proxy: input.proxy ? { ...input.proxy, bypass: '<-loopback>' } : undefined, args: ['--no-first-run', '--no-default-browser-check', '--disable-background-networking'] });
              break;
            } catch (error) { failure = error; }
          }
          if (!launched) throw failure || new Error('No supported native browser could be started');
          context = launched;
          browser = context.browser();
        }
      } catch (error) { if ((error as { code?: string }).code) throw error; throw new RuntimeError('ENGINE_LAUNCH_FAILED', `Chromium could not start. ${cleanError(error)}`); }
      const version = browser?.version() || 'Chromium';
      if (input.profile.engine === 'chromium') nativeVersion = version;
      const session: Running = { input, context, browser, version, pages: new Map(), pendingPages: new Set(), activePageId: null, metrics: emptyMetrics(), closed: false, stopping: false, lastMemorySample: 0, recorder: null, recordingArtifacts: [] };
      sessions.set(input.sessionId, session);
      context.on('close', () => { session.closed = true; });
      context.on('request', () => { session.metrics.requests++; });
      context.on('requestfailed', () => { session.metrics.failedRequests++; });
      context.on('page', page => {
        const promise = addPage(session, page);
        session.pendingPages.add(promise);
        void promise.catch(() => {}).finally(() => session.pendingPages.delete(promise));
      });
      try {
        if (input.profile.engine === 'chromium') await saveNativeOwner(ownerDirectory, input.sessionId, input.dataDir, browser);
        for (const page of context.pages()) await addPage(session, page);
        if (!session.pages.size) await addPage(session, await context.newPage());
        if (input.profile.startUrl && input.profile.startUrl !== 'about:blank') await current(session).page.goto(input.profile.engine === 'fingerprint' ? workerUrl(urlForNavigation(input.profile.startUrl)) : urlForNavigation(input.profile.startUrl), { waitUntil: 'domcontentloaded', timeout: 30000 });
        return await info(input.sessionId);
      } catch (error) { await stop(input.sessionId); throw new RuntimeError(input.proxy ? 'PROXY_ERROR' : 'ENGINE_LAUNCH_FAILED', cleanError(error, session)); }
    },
    stop,
    info, observe, act, verify,
    async draftDigest(id): Promise<string> {
      const session = get(id);
      const state = current(session);
      const revision = state.revision;
      const privateUrl = state.page.url();
      // tsx preserves nested function names with a module-local __name helper;
      // provide that harmless identity helper inside the serialized page scope.
      const source = `(async () => { const __name = (value) => value; return (${browserDraftDigest.toString()})(${JSON.stringify({ pageId: state.id, revision })}); })()`;
      const digest = await state.page.evaluate<string>(source);
      if (state.revision !== revision || session.activePageId !== state.id || state.page.url() !== privateUrl) throw new RuntimeError('STALE_OBSERVATION', 'The page changed while checking the draft. Review the current draft again.');
      // Browser location.href may omit userinfo that the actual navigation URL retains.
      return createHash('sha256').update(JSON.stringify({ privateUrl, digest })).digest('hex');
    },
    async extract(id: string, input: ExtractInput): Promise<ResearchRecord[]> {
      const state = current(get(id));
      const revision = state.revision;
      const page = state.page;
      const limit = Math.max(1, Math.min(Math.floor(input.limit || 100), COMMAND_LIMITS.extractionMaxRecords));
      try {
        const snapshot = await page.evaluate(({ selector, limit }) => {
          const sourceUrl = location.href;
          const capturedAt = new Date().toISOString();
          const records = Array.from(document.querySelectorAll(selector)).filter(element => {
            const rect = element.getBoundingClientRect(); const style = getComputedStyle(element);
            return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none' && style.opacity !== '0';
          }).slice(0, limit).map(element => {
            const link = element.matches('a[href]') ? element as HTMLAnchorElement : element.querySelector<HTMLAnchorElement>('a[href]');
            return { text: ((element as HTMLElement).innerText || element.textContent || '').trim().slice(0, 8000), href: link && /^https?:/.test(link.href) ? link.href : null };
          });
          return { records, sourceUrl, capturedAt };
        }, { selector: input.selector || 'article,[data-record],main li,main p,[role="listitem"]', limit });
        if (revision !== state.revision) throw new RuntimeError('STALE_OBSERVATION', 'The document changed during collection. Read the current page before collecting again.');
        return snapshot.records.filter(record => record.text).map(record => ({ id: randomUUID(), ...record, href: record.href ? publicUrl(record.href) : null, sourceUrl: publicUrl(snapshot.sourceUrl), capturedAt: snapshot.capturedAt }));
      } catch (error) { if (error instanceof RuntimeError) throw error; throw new RuntimeError('EXTRACTION_FAILED', cleanError(error, get(id))); }
    },
    async screenshot(id): Promise<Buffer> { return await current(get(id)).page.screenshot({ type: 'png', timeout: 10000 }); },
    async record(id, enabled): Promise<RuntimeArtifact | null> {
      const session = get(id);
      if (enabled) {
        if (session.recorder?.active) return null;
        session.recorder = await startRecording(() => current(session).page, session.input.artifactDir, artifact => {
          if (artifact) session.recordingArtifacts.push(artifact);
        });
        return null;
      }
      if (session.recorder) {
        const recorder = session.recorder;
        session.recorder = null;
        const artifact = await recorder.stop();
        session.recordingArtifacts = session.recordingArtifacts.filter(item => item.path !== artifact.path);
        return artifact;
      }
      return session.recordingArtifacts.shift() || null;
    },
    async close() {
      const errors: unknown[] = [];
      for (const id of [...sessions.keys()]) { try { await stop(id); } catch (error) { errors.push(error); } }
      if (errors.length) throw Object.assign(new AggregateError(errors, 'Some browser sessions could not be stopped; ownership is retained for retry.'), { code: 'CLEANUP_UNCONFIRMED' });
    },
  };
}
