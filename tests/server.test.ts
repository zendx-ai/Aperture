import { afterEach, expect, test } from 'vitest';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from '../src/server/app.js';
import type { BrowserRuntime } from '../src/shared/types.js';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';

const cleanup: Array<() => Promise<void>> = [];
afterEach(async () => { for (const fn of cleanup.splice(0).reverse()) await fn(); });

function noBrowser(): BrowserRuntime {
  const unsupported = async (): Promise<never> => { throw new Error('No browser in HTTP auth test'); };
  return { engines: async () => [], launch: unsupported, stop: async () => [], info: unsupported,
    observe: unsupported, draftDigest: unsupported, act: unsupported, extract: unsupported, verify: unsupported,
    screenshot: unsupported, record: unsupported, close: async () => {} };
}

test('a local UI can create a profile, while an unrelated origin cannot read or mutate its workspace', async () => {
  const dataDir = await mkdtemp(join(tmpdir(), 'aperture-http-'));
  cleanup.push(() => rm(dataDir, { recursive: true, force: true }));
  const { app } = await createServer({ dataDir, runtime: noBrowser(), token: 'test-agent-token-1234567890' });
  cleanup.push(() => app.close());
  expect((await app.inject({ url: '/api/state' })).statusCode).toBe(401);
  expect((await app.inject({ url: '/api/bootstrap', headers: { origin: 'https://unrelated.example' } })).statusCode).toBe(403);
  const boot = await app.inject({ url: '/api/bootstrap' });
  const cookie = String(boot.headers['set-cookie']).split(';')[0];
  expect(boot.statusCode).toBe(200);
  const created = await app.inject({ method: 'POST', url: '/api/command', headers: { cookie, origin: 'http://localhost' }, payload: { type: 'profile.create', input: { name: 'Research' } } });
  expect(created.statusCode).toBe(200);
  expect(created.json().data.profile.name).toBe('Research');
  const forbidden = await app.inject({ method: 'POST', url: '/api/command', headers: { cookie, origin: 'https://unrelated.example' }, payload: { type: 'profile.create', input: { name: 'Injected' } } });
  expect(forbidden.statusCode).toBe(403);
  expect((await app.inject({ url: '/api/state', headers: { cookie } })).json().profiles.map((p: { name: string }) => p.name)).toEqual(['Research']);
});

test('a second process cannot reopen and mutate an already owned workspace', async () => {
  const dataDir=await mkdtemp(join(tmpdir(),'aperture-lock-'));
  cleanup.push(()=>rm(dataDir,{recursive:true,force:true}));
  const first=await createServer({dataDir,runtime:noBrowser(),token:'test-agent-token-1234567890'});
  cleanup.push(()=>first.app.close());
  await expect(createServer({dataDir,runtime:noBrowser(),token:'test-agent-token-1234567890'})).rejects.toThrow('already open');
  const result=await first.workspace.execute({type:'profile.create',input:{name:'Still writable'}},{kind:'human',id:'local-user'});
  expect(result.state.profiles.map(profile=>profile.name)).toEqual(['Still writable']);
});

test('the real stdio MCP adapter creates a profile through the authenticated HTTP interface', async () => {
  const dataDir=await mkdtemp(join(tmpdir(),'aperture-mcp-'));
  cleanup.push(()=>rm(dataDir,{recursive:true,force:true}));
  const token='test-mcp-token-123456789012345';
  const {app,workspace}=await createServer({dataDir,runtime:noBrowser(),token});
  cleanup.push(()=>app.close());
  const endpoint=await app.listen({host:'127.0.0.1',port:0});
  const transport=new StdioClientTransport({command:process.execPath,args:['--import',fileURLToPath(import.meta.resolve('tsx')),resolve('src/adapters/mcp.ts')],env:{APERTURE_URL:endpoint,APERTURE_DATA_DIR:dataDir,APERTURE_TOKEN:token},stderr:'pipe'});
  const client=new Client({name:'aperture-integration-test',version:'1.0.0'});
  cleanup.push(()=>client.close());
  await client.connect(transport);
  const tools=await client.listTools();
  expect(tools.tools.some(tool=>tool.name==='aperture_propose_write')).toBe(true);
  const created=await client.callTool({name:'aperture_create_profile',arguments:{name:'From a real MCP client',locale:'zh-CN',timezone:'Asia/Shanghai'}});
  expect(created.isError).not.toBe(true);
  expect((await workspace.getState()).profiles[0].name).toBe('From a real MCP client');
  const denied=await app.inject({method:'POST',url:'/api/connection/reveal-token',headers:{authorization:'Bearer '+token}});
  expect(denied.statusCode).toBe(403);
});
