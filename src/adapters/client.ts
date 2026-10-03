import { randomUUID } from 'node:crypto';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import type { Command, CommandResult, Lease, WorkspaceState } from '../shared/types.js';
import { retainOperationHistory, retainProposalHistory } from '../shared/history.js';

export class ApertureClient {
  readonly endpoint: string;
  readonly owner: string;
  private readonly dataDir: string;
  private leases = new Map<string, Lease>();
  private loaded = false;
  constructor(options: { endpoint?: string; owner?: string; dataDir?: string; persistLeases?: boolean } = {}) {
    this.endpoint = (options.endpoint ?? process.env.APERTURE_URL ?? 'http://127.0.0.1:4318').replace(/\/$/, '');
    const url = new URL(this.endpoint);
    if (!['127.0.0.1','localhost','[::1]'].includes(url.hostname) || !['http:','https:'].includes(url.protocol)) throw new Error('Aperture currently connects only to your local workspace.');
    this.owner = options.owner ?? process.env.APERTURE_CLIENT ?? 'cli';
    if (!/^[\w .:@-]{1,100}$/.test(this.owner)) throw new Error('Use a simple client name of up to 100 characters.');
    this.dataDir = resolve(options.dataDir ?? process.env.APERTURE_DATA_DIR ?? '.data');
    this.persistLeases = options.persistLeases ?? false;
  }
  private readonly persistLeases: boolean;
  private leaseFile() { return join(this.dataDir, 'clients', Buffer.from(this.owner).toString('hex') + '.json'); }
  private async load() {
    if (this.loaded) return; this.loaded = true;
    if (this.persistLeases) { try { this.leases = new Map(JSON.parse(await readFile(this.leaseFile(), 'utf8')) as Array<[string,Lease]>); } catch (error) { if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error; } }
  }
  private async save() { if (!this.persistLeases) return; await mkdir(join(this.dataDir,'clients'),{recursive:true,mode:0o700}); await writeFile(this.leaseFile(),JSON.stringify([...this.leases]),{mode:0o600}); }
  private async request<T>(path: string, body?: unknown): Promise<T> {
    let token = process.env.APERTURE_TOKEN;
    if (!token) { try { token = (await readFile(join(this.dataDir,'agent-token'),'utf8')).trim(); } catch { throw new Error('Open Aperture first, or set APERTURE_DATA_DIR to its private workspace directory.'); } }
    let response: Response;
    try { response = await fetch(this.endpoint + path, { method: body ? 'POST' : 'GET', headers: { Authorization: 'Bearer ' + token, 'X-Aperture-Client': this.owner, ...(body ? { 'Content-Type': 'application/json' } : {}) }, body: body ? JSON.stringify(body) : undefined, signal: AbortSignal.timeout(120000) }); }
    catch { throw new Error('The local workspace did not return a response. Open Aperture and inspect the operation before retrying a write.'); }
    const result = await response.json() as T & { error?: { code: string; message: string } };
    if (!response.ok) throw new Error((result.error?.code ?? String(response.status)) + ': ' + (result.error?.message ?? 'Request failed.'));
    return result;
  }
  state() { return this.request<WorkspaceState>('/api/state'); }
  async send(command: Command): Promise<CommandResult> {
    await this.load();
    if (command.type === 'session.acquire') command = { ...command, owner: this.owner };
    if (command.type === 'session.act' || command.type === 'session.extract' || command.type === 'proposal.create' || command.type === 'session.stop' || command.type === 'session.release' || command.type === 'session.attention') command = { ...command, lease: command.lease ?? this.leases.get(command.sessionId) };
    if ((command.type === 'session.act' || command.type === 'proposal.create') && !command.requestId) command = { ...command, requestId: randomUUID() };
    let response: CommandResult;
    try { response = await this.request<CommandResult>('/api/command', command); }
    catch (error) { const suffix = 'requestId' in command ? ' Request ID: ' + command.requestId + '. Reuse this ID only with the identical command.' : ''; throw new Error((error instanceof Error ? error.message : String(error)) + suffix); }
    if (response.data.lease) { this.leases.set(response.data.lease.sessionId,response.data.lease); await this.save(); }
    if (command.type === 'session.release' || command.type === 'session.stop') { this.leases.delete(command.sessionId); await this.save(); }
    return response;
  }
}

export function compactState(state: WorkspaceState) {
  const operations = retainOperationHistory(state.operations, 15, 15);
  const total = state.operations.filter(operation => operation.status === 'uncertain').length;
  const shown = operations.filter(operation => operation.status === 'uncertain').length;
  return { version: state.version, profiles: state.profiles, sessions: state.sessions, engines: state.engines, settings: state.settings,
    collections: state.collections.map(({records,...collection})=>({...collection,recordCount:records.length})),
    proposals: retainProposalHistory(state.proposals,20), operations,
    uncertainOperations: { total, shown, ...(total > shown ? { note: 'Additional uncertain operations are available in Activity or GET /api/state.' } : {}) },
    artifacts: state.artifacts, checkpoints: state.checkpoints };
}

export function publicCommandResult(response: CommandResult) {
  const { lease, ...data } = response.data;
  return { ...data, ...(lease ? { control: { sessionId: lease.sessionId, owner: lease.owner, generation: lease.generation } } : {}) };
}
