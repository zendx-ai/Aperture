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
import type { BrowserRuntime, WorkspaceState } from '../src/shared/types.js';

const cleanup: Array<() => Promise<void>> = [];
afterEach(async () => { for (const run of cleanup.splice(0).reverse()) await run(); });
function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>(done => { resolve = done; });
  return { promise, resolve };
}

test('CLI and stdio MCP compact history retain pending, executing, and uncertain work', async () => {
  const dataDir = await mkdtemp(join(tmpdir(), 'aperture-history-adapters-'));
  cleanup.push(() => rm(dataDir, { recursive: true, force: true }));
  const gate = deferred();
  const dispatched = deferred();
  let holdInput = false;
  const info = () => ({ version: 'controlled', pages: [{ id: 'page', url: 'https://example.test/research', title: 'Research' }],
    activePageId: 'page', recording: false, metrics: { memoryMb: null, memorySource: 'unavailable', responseBytes: 0, requests: 0, failedRequests: 0, actions: 0 } });
  const runtime: BrowserRuntime = {
    engines: async () => [{ id: 'chromium', name: 'Controlled adapter', available: true, version: 'controlled', description: 'No external page', capabilities: [] }],
    launch: async () => info(), stop: async () => [], info: async () => info(),
    observe: async sessionId => ({ sessionId, pageId: 'page', revision: 1, url: 'https://example.test/research', title: 'Research', capturedAt: new Date().toISOString(), text: '', elements: [] }),
    draftDigest: async () => 'controlled-draft',
    act: async () => { if (holdInput) { dispatched.resolve(); await gate.promise; } },
    extract: async () => [], verify: async () => ({ confirmed: false, evidence: 'No receipt observed' }),
    screenshot: async () => Buffer.alloc(0), record: async () => null, close: async () => {},
  };
  const token = 'controlled-history-test-token-123456789';
  const { app, workspace } = await createServer({ dataDir, runtime, token });
  cleanup.push(() => app.close());
  const endpoint = await app.listen({ host: '127.0.0.1', port: 0 });
  const human = { kind: 'human', id: 'local-user' } as const;
  const profile = (await workspace.execute({ type: 'profile.create', input: { name: 'Adapter history' } }, human)).data.profile!;
  const session = (await workspace.execute({ type: 'session.start', profileId: profile.id }, human)).data.session!;
  const propose = async (title: string) => (await workspace.execute({ type: 'proposal.create', sessionId: session.id, title,
    action: { type: 'click', selector: 'button' }, verification: { text: 'new receipt' } }, human)).data.proposal!;
  const uncertain = await propose('Earlier unconfirmed write');
  await workspace.execute({ type: 'proposal.approve', proposalId: uncertain.id }, human);
  const pending = await propose('Earlier pending review');
  const executing = await propose('Earlier running write');
  holdInput = true;
  const approval = workspace.execute({ type: 'proposal.approve', proposalId: executing.id }, human);
  await dispatched.promise;
  try {
    for (let index = 0; index < 22; index++) {
      const proposal = await propose(`Completed review ${index}`);
      await workspace.execute({ type: 'proposal.reject', proposalId: proposal.id }, human);
    }
    const env = { APERTURE_URL: endpoint, APERTURE_DATA_DIR: dataDir, APERTURE_TOKEN: token };
    const tsx = fileURLToPath(import.meta.resolve('tsx'));
    const transport = new StdioClientTransport({ command: process.execPath,
      args: ['--import', tsx, resolve('src/adapters/mcp.ts')], env, stderr: 'pipe' });
    const client = new Client({ name: 'history-regression', version: '1.0.0' });
    cleanup.push(() => client.close());
    await client.connect(transport);
    async function adapterStates() {
      const [cli, reply] = await Promise.all([
        promisify(execFile)(process.execPath, ['--import', tsx, resolve('src/adapters/cli.ts'), 'state'], { env: { ...process.env, ...env } }),
        client.callTool({ name: 'aperture_workspace', arguments: {} }),
      ]);
      expect(reply.isError).not.toBe(true);
      const text = (reply.content as Array<{ type: string; text?: string }>).find(item => item.type === 'text')!.text!;
      return [JSON.parse(cli.stdout), JSON.parse(text)] as Array<Pick<WorkspaceState, 'proposals' | 'operations'> & {
        uncertainOperations: { total: number; shown: number; note?: string };
      }>;
    }
    for (const state of await adapterStates()) {
      for (const [id, proposalStatus, operationStatus] of [
        [pending.id, 'pending', 'waiting'], [executing.id, 'executing', 'running'], [uncertain.id, 'uncertain', 'uncertain'],
      ]) {
        expect(state.proposals.find(proposal => proposal.id === id)).toMatchObject({ status: proposalStatus });
        expect(state.operations.find(operation => operation.id === id)).toMatchObject({ status: operationStatus });
      }
      expect(state.proposals.filter(proposal => proposal.status === 'rejected')).toHaveLength(20);
      expect(state.operations.filter(operation => operation.status === 'failed')).toHaveLength(15);
      expect(state.uncertainOperations).toMatchObject({ total: 1, shown: 1 });
    }
    gate.resolve();
    await approval;
    holdInput = false;
    const laterUncertain: string[] = [];
    for (let index = 0; index < 16; index++) {
      const proposal = await propose(`Later unconfirmed write ${index}`);
      await workspace.execute({ type: 'proposal.approve', proposalId: proposal.id }, human);
      laterUncertain.push(proposal.id);
    }
    for (const state of await adapterStates()) {
      expect(state.proposals.filter(proposal => proposal.status === 'uncertain')).toHaveLength(18);
      expect(state.operations.filter(operation => operation.status === 'uncertain').map(operation => operation.id))
        .toEqual(laterUncertain.slice(-15).reverse());
      expect(state.operations.find(operation => operation.id === pending.id)).toMatchObject({ status: 'waiting' });
      expect(state.uncertainOperations).toMatchObject({ total: 18, shown: 15 });
      expect(state.uncertainOperations.note).toContain('GET /api/state');
      expect(state.uncertainOperations.note).toContain('Activity');
      expect(state.operations.filter(operation => operation.status === 'failed')).toHaveLength(15);
    }
    expect((await workspace.getState()).operations.filter(operation => operation.status === 'uncertain')).toHaveLength(18);
  } finally {
    gate.resolve();
    await approval;
  }
});
