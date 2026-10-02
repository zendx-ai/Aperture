import { _electron as electron } from 'playwright-core';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import assert from 'node:assert/strict';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport } from '@modelcontextprotocol/sdk/client/stdio.js';

const dataDir = await mkdtemp(join(tmpdir(), 'aperture-desktop-test-'));
let app: Awaited<ReturnType<typeof electron.launch>> | undefined;
let agent: Client | undefined;
try {
  app = await electron.launch({
    ...(process.env.APERTURE_APP_EXECUTABLE ? { executablePath: process.env.APERTURE_APP_EXECUTABLE } : {}),
    args: process.env.APERTURE_APP_EXECUTABLE ? [] : [resolve('.')],
    env: { ...process.env, APERTURE_DATA_DIR: dataDir, APERTURE_PORT: '0' },
    timeout: 60000,
  });
  const page = await app.firstWindow();
  await page.getByText('Local service connected', { exact: true }).waitFor({ timeout: 30000 });
  assert.match(await page.title(), /Aperture/);
  await page.getByRole('button', { name: 'New profile', exact: true }).click();
  await page.getByLabel('Profile name', { exact: true }).fill('Desktop continuity');
  await page.getByLabel('Start page', { exact: true }).fill(new URL('/lab', page.url()).href);
  await page.getByRole('button', { name: 'Create profile', exact: true }).last().click();
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: 'Start Desktop continuity', exact: true }).waitFor();
  await page.reload();
  await page.getByText('Local service connected', { exact: true }).waitFor({ timeout: 30000 });
  await page.getByRole('button', { name: 'Start Desktop continuity', exact: true }).waitFor();
  await page.getByRole('button', { name: 'Start Desktop continuity', exact: true }).click();
  await page.getByText('You have control', { exact: true }).waitFor({ timeout: 30000 });
  await page.getByRole('button', { name: 'Record', exact: true }).click();
  await page.getByRole('button', { name: 'Stop recording', exact: true }).waitFor();
  await page.getByRole('button', { name: 'Capture', exact: true }).click();
  await page.getByText('Screenshot saved to Artifacts.', { exact: true }).waitFor();
  await page.getByRole('button', { name: 'Stop recording', exact: true }).click();
  await page.getByText('Recording saved to Artifacts.', { exact: true }).waitFor();
  const videoId = await page.evaluate(async () => {
    const state = await (await fetch('/api/state')).json();
    return state.artifacts.find((item: { mimeType: string }) => item.mimeType === 'video/webm')?.id as string | undefined;
  });
  assert(videoId, 'The desktop package must retain a real recording');
  const video = await page.request.get(new URL(`/api/artifacts/${videoId}/file`, page.url()).href);
  assert(video.ok());
  assert.equal((await video.body()).subarray(0, 4).toString('hex'), '1a45dfa3', 'The recording must be WebM');
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  const connection = await page.evaluate(async () => {
    const response = await fetch('/api/connection');
    if (!response.ok) throw new Error('The desktop connection configuration is unavailable.');
    return response.json() as Promise<{ mcp: { command: string; args: string[]; env: Record<string, string> } }>;
  });
  agent = new Client({ name: 'aperture-desktop-smoke', version: '1.0.0' });
  await agent.connect(new StdioClientTransport({ ...connection.mcp, stderr: 'pipe' }));
  const response = await agent.callTool({ name: 'aperture_workspace', arguments: {} });
  assert.equal(response.isError, undefined);
  assert.match(JSON.stringify(response.content), /Desktop continuity/);
  console.log('Desktop smoke passed: real window/browser, durable profile, PNG/WebM capture and generated MCP connection.');
} finally {
  await agent?.close();
  await app?.close();
  await rm(dataDir, { recursive: true, force: true });
}
