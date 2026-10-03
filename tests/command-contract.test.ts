import { afterEach, expect, test } from 'vitest';
import { execFile } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';
import { createServer } from '../src/server/app.js';
import { Workspace } from '../src/core/workspace.js';
import type { BrowserAction, BrowserRuntime, Command, CommandData, Lease, RuntimeSessionInfo } from '../src/shared/types.js';

const cleanups: Array<() => Promise<void>> = [];
const human = { kind: 'human', id: 'local-user' } as const;
const agent = { kind: 'agent', id: 'contract-test' } as const;
const run = promisify(execFile);
afterEach(async () => { for (const cleanup of cleanups.splice(0).reverse()) await cleanup(); });

function browser(): BrowserRuntime & { actions: BrowserAction[]; extractions: number } {
  const actions: BrowserAction[] = [];
  const info = async (): Promise<RuntimeSessionInfo> => ({ version: 'contract-test', pages: [{ id: 'page-1', url: 'https://example.test', title: 'Test page' }], activePageId: 'page-1', recording: false, metrics: { memoryMb: null, memorySource: 'unavailable', responseBytes: 0, requests: 0, failedRequests: 0, actions: actions.length } });
  return {
    actions, extractions: 0,
    engines: async () => [{ id: 'chromium', name: 'Test Chromium adapter', version: 'test', available: true, description: 'Contract test adapter', capabilities: [] }],
    launch: info, info, stop: async () => [], close: async () => {},
    act: async (_id, action) => { actions.push(action); },
    observe: async sessionId => ({ sessionId, pageId: 'page-1', revision: 1, url: 'https://example.test', title: 'Test page', text: 'Test content', elements: [], capturedAt: new Date().toISOString() }),
    draftDigest: async () => 'unchanged-draft',
    extract: async function () { this.extractions++; return []; },
    verify: async () => ({ confirmed: false, evidence: 'No receipt yet' }),
    screenshot: async () => Buffer.from('image'), record: async () => null,
  };
}

type Transport = 'workspace' | 'http' | 'cli' | 'mcp';
async function connect(transport: Transport) {
  const dataDir = await mkdtemp(join(tmpdir(), 'aperture-contract-'));
  cleanups.push(() => rm(dataDir, { recursive: true, force: true }));
  const runtime = browser();
  const token = 'contract-test-token-private-and-temporary';
  const { app, workspace } = await createServer({ dataDir, runtime, token });
  cleanups.push(() => app.close());
  const endpoint = await app.listen({ host: '127.0.0.1', port: 0 });
  const env = { ...process.env, APERTURE_URL: endpoint, APERTURE_DATA_DIR: dataDir, APERTURE_TOKEN: token, APERTURE_CLIENT: agent.id };
  let mcp: Client | undefined;
  if (transport === 'mcp') {
    mcp = new Client({ name: 'contract-test', version: '1.0.0' });
    cleanups.push(() => mcp!.close());
    await mcp.connect(new StdioClientTransport({ command: process.execPath, args: ['--import', fileURLToPath(import.meta.resolve('tsx')), resolve('src/adapters/mcp.ts')], env, stderr: 'pipe' }));
  }
  const leases = new Map<string, Lease>();
  async function send(command: Command): Promise<CommandData> {
    if (transport === 'mcp') {
      let name: string, args: Record<string, unknown>;
      if (command.type === 'profile.create') { name = 'aperture_create_profile'; args = { ...command.input }; }
      else if (command.type === 'session.quick') { name = 'aperture_start'; args = { url: command.url, engine: command.engine }; }
      else if (command.type === 'session.act') { name = 'aperture_act'; const { type: _type, ...input } = command; args = input; }
      else if (command.type === 'session.extract') { name = 'aperture_collect'; args = { sessionId: command.sessionId, ...command.input }; }
      else if (command.type === 'proposal.create') { name = 'aperture_propose_write'; const { type: _type, ...input } = command; args = input; }
      else throw new Error('No MCP test mapping for ' + command.type);
      const result = await mcp!.callTool({ name, arguments: args });
      if (result.isError) throw new Error(JSON.stringify(result.content));
      const content = result.content as Array<{ type: string; text?: string }>;
      return JSON.parse(content.find(item => item.type === 'text')!.text!);
    }
    if (transport === 'cli') {
      try {
        const result = await run(process.execPath, ['--import', fileURLToPath(import.meta.resolve('tsx')), resolve('src/adapters/cli.ts'), 'command', JSON.stringify(command)], { env });
        return JSON.parse(result.stdout);
      } catch (error) {
        throw new Error('CLI rejected the command: ' + String((error as { stderr?: string }).stderr ?? '').slice(0, 1000));
      }
    }
    if ('sessionId' in command && ['session.act', 'session.extract', 'proposal.create'].includes(command.type)) command = { ...command, lease: leases.get(command.sessionId) } as Command;
    const result = transport === 'workspace' ? await workspace.execute(command, agent) : await (async () => {
      const response = await app.inject({ method: 'POST', url: '/api/command', headers: { authorization: 'Bearer ' + token, 'x-aperture-client': agent.id }, payload: command });
      if (response.statusCode !== 200) throw new Error(response.body);
      return response.json();
    })();
    if (result.data.lease) leases.set(result.data.lease.sessionId, result.data.lease);
    return result.data;
  }
  return { send, workspace, runtime, app, mcp };
}

for (const transport of ['workspace', 'http', 'cli', 'mcp'] as const) {
  test(`${transport}: profile bounds and trimming match the workspace contract`, async () => {
    const { send } = await connect(transport);
    const input = { name: '  Wide research  ', tags: Array.from({ length: 25 }, (_, i) => ` ${i}-${'t'.repeat(41)} `), viewport: { width: 3840, height: 2160 } };
    const result = await send({ type: 'profile.create', input });
    expect(result.profile).toMatchObject({ name: 'Wide research', viewport: input.viewport, tags: input.tags.map(tag => tag.trim()) });
    await expect(send({ type: 'profile.create', input: { ...input, viewport: { width: 3841, height: 2160 } } })).rejects.toThrow();
  });

  test(`${transport}: unknown profile fields fail without silently changing the request`, async () => {
    const { send, workspace } = await connect(transport);
    const invalid = [
      { name: 'Unknown profile field', unknownSetting: true },
      { name: 'Unknown nested field', viewport: { width: 1000, height: 800, unknownSetting: true } },
    ];
    for (const input of invalid) await expect(send({ type: 'profile.create', input })).rejects.toThrow();
    expect((await workspace.getState()).profiles).toHaveLength(0);
  });

  test(`${transport}: bounded text and long request IDs retain identical retry semantics`, async () => {
    const { send, runtime } = await connect(transport);
    const sessionId = (await send({ type: 'session.quick' })).session!.id;
    const command: Command = { type: 'session.act', sessionId, requestId: 'r'.repeat(180), action: { type: 'fill', selector: '#draft', text: '文'.repeat(16000) } };
    await send(command);
    await send(command);
    expect(runtime.actions).toEqual([command.action]);
    await expect(send({ ...command, requestId: 'new-request', action: { type: 'fill', selector: '#draft', text: '文'.repeat(16001) } })).rejects.toThrow();
    expect(runtime.actions).toHaveLength(1);
  });

  test(`${transport}: unsupported extraction and verification bounds fail before runtime or proposal creation`, async () => {
    const { send, workspace, runtime } = await connect(transport);
    const sessionId = (await send({ type: 'session.quick' })).session!.id;
    await expect(send({ type: 'session.extract', sessionId, input: { limit: 501 } })).rejects.toThrow();
    await expect(send({ type: 'proposal.create', sessionId, title: 'Receipt check', action: { type: 'click', selector: '#submit' }, verification: { selector: '#receipt', timeoutMs: 30001 } })).rejects.toThrow();
    expect(runtime.extractions).toBe(0);
    expect((await workspace.getState()).proposals).toHaveLength(0);
  });

  test(`${transport}: a zero-timeout verification is a valid immediate check`, async () => {
    const { send } = await connect(transport);
    const sessionId = (await send({ type: 'session.quick' })).session!.id;
    const result = await send({ type: 'proposal.create', sessionId, title: '  Receipt check  ', action: { type: 'click', selector: '#submit' }, verification: { selector: '#receipt', timeoutMs: 0 } });
    expect(result.proposal).toMatchObject({ status: 'pending', title: 'Receipt check', verification: { timeoutMs: 0 } });
  });
}

test('stdio MCP rejects misspelled retry IDs before actions or write proposals reach the journal', async () => {
  const { send, workspace, runtime, mcp } = await connect('mcp');
  const sessionId = (await send({ type: 'session.quick' })).session!.id;
  const before = await workspace.getState();
  const advertised = await mcp!.listTools();
  const calls = [
    { name: 'aperture_act', arguments: { sessionId, action: { type: 'click', selector: '#submit' }, requestID: 'misspelled-action-id' } },
    { name: 'aperture_propose_write', arguments: { sessionId, title: 'Publish once', action: { type: 'click', selector: '#submit' }, verification: { selector: '#receipt', timeoutMs: 0 }, requestID: 'misspelled-proposal-id' } },
  ];
  for (const call of calls) {
    expect(advertised.tools.find(tool => tool.name === call.name)?.inputSchema.additionalProperties).toBe(false);
    const result = await mcp!.callTool(call);
    expect(result.isError).toBe(true);
    expect(runtime.actions).toHaveLength(0);
    const after = await workspace.getState();
    expect(after.operations).toEqual(before.operations);
    expect(after.proposals).toEqual(before.proposals);
  }
});

test('zero idle timeout disables expiry, and restoring a positive timeout expires inactive agent work', async () => {
  let now = new Date('2026-10-03T00:00:00Z');
  const dataDir = await mkdtemp(join(tmpdir(), 'aperture-idle-contract-'));
  cleanups.push(() => rm(dataDir, { recursive: true, force: true }));
  const workspace = new Workspace({ dataDir, runtime: browser(), now: () => now });
  cleanups.push(() => workspace.close());
  await workspace.initialize();
  await workspace.execute({ type: 'settings.update', input: { idleTimeoutMinutes: 0 } }, human);
  const session = (await workspace.execute({ type: 'session.quick' }, agent)).data.session!;
  now = new Date('2026-10-05T00:00:00Z');
  expect((await workspace.getState()).sessions.find(item => item.id === session.id)?.status).toBe('running');
  const result = await workspace.execute({ type: 'settings.update', input: { idleTimeoutMinutes: 1 } }, human);
  expect(result.state.sessions.find(item => item.id === session.id)?.status).toBe('stopped');
});

test('the authenticated UI HTTP interface saves zero idle timeout', async () => {
  const { app } = await connect('http');
  const boot = await app.inject({ url: '/api/bootstrap' });
  const cookie = String(boot.headers['set-cookie']).split(';')[0];
  const result = await app.inject({ method: 'POST', url: '/api/command', headers: { cookie, origin: 'http://localhost' }, payload: { type: 'settings.update', input: { idleTimeoutMinutes: 0 } } });
  expect(result.statusCode).toBe(200);
  expect(result.json().state.settings.idleTimeoutMinutes).toBe(0);
});
