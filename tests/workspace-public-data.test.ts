import { afterEach, expect, test } from 'vitest';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { Workspace } from '../src/core/workspace';
import type { Collection, Operation, Profile, Proposal, Session } from '../src/shared/types';
import { CredentialRuntime, documentText, privateUrl, safeUrl } from './fixtures/credential-runtime';

const human = { kind: 'human', id: 'local-user' } as const;
const cleanup: Array<() => Promise<void>> = [];
afterEach(async () => { for (const close of cleanup.splice(0).reverse()) await close(); });

async function setup() {
  const dataDir = await mkdtemp(join(tmpdir(), 'aperture-public-data-'));
  cleanup.push(() => rm(dataDir, { recursive: true, force: true }));
  const runtime = new CredentialRuntime();
  const workspace = new Workspace({ dataDir, runtime });
  cleanup.push(() => workspace.close());
  await workspace.initialize();
  const profile = (await workspace.execute({ type: 'profile.create', input: { name: 'Privacy fixture' } }, human)).data.profile!;
  const started = await workspace.execute({ type: 'session.start', profileId: profile.id }, human);
  return { dataDir, runtime, workspace, profile, started, sessionId: started.data.session!.id };
}

test('command data and state redact browser URL userinfo without altering private approval inputs', async () => {
  const { workspace, runtime, started, sessionId } = await setup();
  expect(started.data.session!.pages[0].url).toBe(safeUrl);
  expect(started.state.sessions[0].pages[0].url).toBe(safeUrl);
  const observed = await workspace.execute({ type: 'session.observe', sessionId }, human);
  expect(observed.data.observation).toMatchObject({ url: safeUrl, text: documentText });
  const captureQuery = 'Literal query https://query-author:literal-query@reference.test/?a=1&b=2';
  const captured = await workspace.execute({ type: 'session.extract', sessionId, input: { query: captureQuery } }, human);
  expect(captured.data.collection!.records[0]).toMatchObject({ href: safeUrl, sourceUrl: safeUrl, text: documentText, query: captureQuery });

  const command = { type: 'proposal.create', sessionId, title: 'Publish fixture receipt', requestId: 'private-verification', action: { type: 'click', selector: '#publish' }, verification: { text: 'Published', urlIncludes: privateUrl } } as const;
  const proposal = (await workspace.execute(command, human)).data.proposal!;
  expect(proposal).toMatchObject({ destination: safeUrl, verification: { urlIncludes: safeUrl }, status: 'pending' });
  const approved = await workspace.execute({ type: 'proposal.approve', proposalId: proposal.id }, human);
  expect(approved.data.proposal).toMatchObject({ destination: safeUrl, status: 'confirmed', evidence: `Observed receipt at ${safeUrl}` });
  expect(runtime.inputs).toEqual([{ type: 'click', selector: '#publish' }]);
  expect(runtime.verifications).toHaveLength(2);
  expect(runtime.verifications.every(verification => verification.urlIncludes === privateUrl)).toBe(true);
  expect(runtime.pageUrl).toBe(privateUrl);
  expect((await workspace.execute(command, human)).data.proposal!.status).toBe('confirmed');
  expect(runtime.inputs).toHaveLength(1);
  const stopped = await workspace.execute({ type: 'session.stop', sessionId }, human);
  expect(stopped.data.session!.pages[0].url).toBe(safeUrl);
  expect(JSON.stringify({ started, observed, captured, proposal, approved, stopped })).not.toMatch(/synthetic-user|synthetic-password/);
});

test('legacy URLs are safe in state and regenerated exports without rewriting stored rows', async () => {
  const { workspace, runtime, dataDir, profile, sessionId } = await setup();
  const collection = (await workspace.execute({ type: 'session.extract', sessionId, input: { query: 'Legacy query' } }, human)).data.collection!;
  const proposal = (await workspace.execute({ type: 'proposal.create', sessionId, title: 'Legacy receipt', action: { type: 'click', selector: '#publish' }, verification: { urlIncludes: privateUrl } }, human)).data.proposal!;
  await workspace.execute({ type: 'proposal.reject', proposalId: proposal.id }, human);
  await workspace.execute({ type: 'session.stop', sessionId }, human);
  await workspace.close();
  const dbPath = join(dataDir, 'workspace.sqlite');
  const db = new DatabaseSync(dbPath);
  try {
    const storedProfile = JSON.parse(String(db.prepare("SELECT data FROM documents WHERE kind='profile' AND id=?").get(profile.id)!.data)) as Profile;
    storedProfile.startUrl = privateUrl;
    storedProfile.notes = documentText;
    db.prepare("UPDATE documents SET data=? WHERE kind='profile' AND id=?").run(JSON.stringify(storedProfile), profile.id);
    const storedSession = JSON.parse(String(db.prepare('SELECT data FROM sessions WHERE id=?').get(sessionId)!.data)) as Session;
    storedSession.pages[0].url = privateUrl;
    storedSession.attentionReason = `Legacy diagnostic at ${privateUrl}`;
    db.prepare('UPDATE sessions SET data=? WHERE id=?').run(JSON.stringify(storedSession), sessionId);
    const storedProposal = JSON.parse(String(db.prepare("SELECT data FROM documents WHERE kind='proposal' AND id=?").get(proposal.id)!.data)) as Proposal;
    storedProposal.destination = privateUrl;
    storedProposal.action = { type: 'navigate', url: privateUrl };
    storedProposal.verification.urlIncludes = privateUrl;
    storedProposal.evidence = `Legacy receipt at ${privateUrl}`;
    storedProposal.error = `Legacy failure at ${privateUrl}`;
    db.prepare("UPDATE documents SET data=? WHERE kind='proposal' AND id=?").run(JSON.stringify(storedProposal), proposal.id);
    const operation = JSON.parse(String(db.prepare("SELECT data FROM documents WHERE kind='operation' AND id=?").get(proposal.id)!.data)) as Operation;
    operation.summary = `Legacy operation at ${privateUrl}`;
    operation.detail = `Legacy detail at ${privateUrl}`;
    db.prepare("UPDATE documents SET data=? WHERE kind='operation' AND id=?").run(JSON.stringify(operation), proposal.id);
    const storedCollection = JSON.parse(String(db.prepare("SELECT data FROM documents WHERE kind='collection' AND id=?").get(collection.id)!.data)) as Collection;
    storedCollection.records[0].sourceUrl = privateUrl;
    storedCollection.records[0].href = privateUrl;
    db.prepare("UPDATE documents SET data=? WHERE kind='collection' AND id=?").run(JSON.stringify(storedCollection), collection.id);
  } finally { db.close(); }
  const readStored = () => {
    const readOnly = new DatabaseSync(dbPath, { readOnly: true });
    try {
      return {
        documents: readOnly.prepare("SELECT kind,id,data,secret FROM documents WHERE (kind='profile' AND id=?) OR (kind IN ('proposal','operation') AND id=?) ORDER BY kind").all(profile.id, proposal.id),
        session: readOnly.prepare('SELECT data FROM sessions WHERE id=?').get(sessionId),
        collection: readOnly.prepare("SELECT data FROM documents WHERE kind='collection' AND id=?").get(collection.id),
      };
    } finally { readOnly.close(); }
  };
  const before = readStored();
  expect(JSON.stringify(before)).toContain('synthetic-password');
  const reopened = new Workspace({ dataDir, runtime });
  cleanup.push(() => reopened.close());
  await reopened.initialize();
  const state = await reopened.getState();
  expect(state.profiles[0]).toMatchObject({ startUrl: safeUrl, notes: documentText });
  expect(state.sessions[0]).toMatchObject({ status: 'stopped', pages: [{ url: safeUrl }], attentionReason: `Legacy diagnostic at ${safeUrl}` });
  expect(state.proposals[0]).toMatchObject({ destination: safeUrl, action: { type: 'navigate', url: safeUrl }, verification: { urlIncludes: safeUrl }, evidence: `Legacy receipt at ${safeUrl}`, error: `Legacy failure at ${safeUrl}` });
  expect(state.operations.find(operation => operation.id === proposal.id)).toMatchObject({ summary: `Legacy operation at ${safeUrl}`, detail: `Legacy detail at ${safeUrl}` });
  expect(JSON.stringify(state)).not.toMatch(/synthetic-user|synthetic-password/);
  expect(readStored()).toEqual(before);
  expect(await reopened.getState()).toEqual(state);
  expect(readStored()).toEqual(before);
  for (const format of ['json', 'csv', 'markdown'] as const) {
    const exported = await reopened.execute({ type: 'collection.export', collectionId: collection.id, format }, human);
    const content = await readFile(reopened.artifactFile(exported.data.artifact!.id).path, 'utf8');
    expect(content).not.toMatch(/synthetic-user|synthetic-password/);
    expect(content).toContain('query=one%2Ftwo&repeat=1&repeat=2');
    expect(content).toContain('document-author:literal-text');
    if (format === 'json') expect(JSON.parse(content).records[0]).toMatchObject({ sourceUrl: safeUrl, href: safeUrl });
  }
  expect(readStored()).toEqual(before);
});
