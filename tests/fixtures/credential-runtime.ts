import { createHash } from 'node:crypto';
import type { BrowserAction, BrowserRuntime, Observation, RuntimeLaunch, RuntimeSessionInfo, Verification } from '../../src/shared/types';

export const privateUrl = 'https://synthetic-user:synthetic-password@research.test/records?query=one%2Ftwo&repeat=1&repeat=2#section';
export const safeUrl = 'https://research.test/records?query=one%2Ftwo&repeat=1&repeat=2#section';
export const documentText = 'A page quoting https://document-author:literal-text@reference.test/ unchanged.';

/** Deliberately returns unprojected browser data to exercise public workspace boundaries. */
export class CredentialRuntime implements BrowserRuntime {
  pageUrl = privateUrl;
  inputs: BrowserAction[] = [];
  verifications: Verification[] = [];
  observeFailure: Error | null = null;
  extractFailure: Error | null = null;
  async engines() {
    return [{ id: 'chromium' as const, name: 'Fixture Chromium', available: true, version: 'fixture', description: 'Controlled browser boundary', capabilities: [] }];
  }
  async launch(_input: RuntimeLaunch) { return this.info(); }
  async stop() { return []; }
  async info(): Promise<RuntimeSessionInfo> {
    return { version: 'fixture', pages: [{ id: 'page-1', url: this.pageUrl, title: 'Research' }], activePageId: 'page-1', recording: false,
      metrics: { memoryMb: null, memorySource: 'unavailable', responseBytes: 0, requests: 0, failedRequests: 0, actions: this.inputs.length } };
  }
  async observe(sessionId: string): Promise<Observation> {
    if (this.observeFailure) throw this.observeFailure;
    return { sessionId, pageId: 'page-1', revision: 1, url: this.pageUrl, title: 'Research', capturedAt: '2026-10-03T00:00:00.000Z', text: documentText, elements: [] };
  }
  async draftDigest() { return createHash('sha256').update(this.pageUrl).digest('hex'); }
  async act(_sessionId: string, action: BrowserAction) { this.inputs.push(structuredClone(action)); }
  async verify(_sessionId: string, verification: Verification) {
    this.verifications.push(structuredClone(verification));
    return { confirmed: this.inputs.length > 0, evidence: `Observed receipt at ${this.pageUrl}` };
  }
  async extract() {
    if (this.extractFailure) throw this.extractFailure;
    return [{ id: 'record-1', text: documentText, sourceUrl: this.pageUrl, href: this.pageUrl, capturedAt: '2026-10-03T00:00:00.000Z' }];
  }
  async screenshot() { return Buffer.from('fixture image'); }
  async record() { return null; }
  async close() {}
}
