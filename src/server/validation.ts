import { z } from 'zod';
import type { Command } from '../shared/types.js';
import { PROFILE_NAME_MAX_LENGTH } from '../shared/limits.js';

const id = z.string().min(1).max(120);
const text = z.string().max(16000);
const target = { ref: id.optional(), selector: z.string().min(1).max(2000).optional(), revision: z.number().int().nonnegative().optional() };
export const actionSchema = z.discriminatedUnion('type', [
  z.object({ type: z.literal('navigate'), url: z.string().min(1).max(8192) }),
  z.object({ type: z.literal('click'), ...target }),
  z.object({ type: z.literal('fill'), ...target, text }),
  z.object({ type: z.literal('type'), ...target, text }),
  z.object({ type: z.literal('press'), key: z.string().min(1).max(100) }),
  z.object({ type: z.literal('scroll'), x: z.number().finite().optional(), y: z.number().finite() }),
  ...(['back', 'forward', 'reload'] as const).map(type => z.object({ type: z.literal(type) })),
  z.object({ type: z.literal('newPage'), url: z.string().max(8192).optional() }),
  z.object({ type: z.literal('switchPage'), pageId: id }),
  z.object({ type: z.literal('closePage'), pageId: id }),
  z.object({ type: z.literal('pointer'), x: z.number().finite().nonnegative(), y: z.number().finite().nonnegative(), button: z.enum(['left', 'right']).optional() }),
  z.object({ type: z.literal('upload'), ...target, fileId: z.uuid() }),
]);
export const verificationSchema = z.object({ selector: z.string().max(2000).optional(), text: text.optional(), urlIncludes: z.string().max(8192).optional(), timeoutMs: z.number().int().min(100).max(30000).optional() });
export const profileSchema = z.object({
  name: z.string().trim().min(1).max(PROFILE_NAME_MAX_LENGTH), notes: z.string().max(4000).optional(),
  tags: z.array(z.string().trim().min(1).max(40)).max(20).optional(), color: z.string().regex(/^#[0-9a-fA-F]{6}$/).optional(),
  engine: z.enum(['chromium', 'fingerprint']).optional(), mode: z.enum(['quick', 'persistent', 'inspect']).optional(),
  locale: z.string().min(2).max(50).optional(), timezone: z.string().min(1).max(100).optional(),
  viewport: z.object({ width: z.number().int().min(320).max(3840), height: z.number().int().min(240).max(2160) }).optional(),
  seed: z.number().int().min(1).max(2147483647).optional(), interaction: z.enum(['instant', 'natural']).optional(),
  proxy: z.object({ server: z.string().max(2000), username: z.string().max(500).optional(), password: z.string().max(2000).optional() }).nullable().optional(),
  startUrl: z.string().max(8192).optional(), allowUnattendedWrites: z.boolean().optional(),
});
const lease = z.object({ sessionId: id, owner: id, generation: z.number().int().nonnegative(), token: z.string().min(1).max(500) }).optional();
const commands = z.discriminatedUnion('type', [
  z.object({ type: z.literal('profile.create'), input: profileSchema }),
  z.object({ type: z.literal('profile.update'), profileId: id, input: profileSchema.partial() }),
  ...(['profile.duplicate', 'profile.delete', 'checkpoint.create'] as const).map(type => z.object({ type: z.literal(type), profileId: id })),
  z.object({ type: z.literal('session.start'), profileId: id, headless: z.boolean().optional() }),
  z.object({ type: z.literal('session.quick'), url: z.string().max(8192).optional(), engine: z.enum(['chromium', 'fingerprint']).optional() }),
  ...(['session.takeover', 'session.resume', 'session.screenshot'] as const).map(type => z.object({ type: z.literal(type), sessionId: id })),
  ...(['session.stop', 'session.release'] as const).map(type => z.object({ type: z.literal(type), sessionId: id, lease })),
  z.object({ type: z.literal('session.acquire'), sessionId: id, owner: id }),
  z.object({ type: z.literal('session.attention'), sessionId: id, reason: z.string().min(1).max(2000), lease }),
  z.object({ type: z.literal('session.observe'), sessionId: id, pageId: id.optional() }),
  z.object({ type: z.literal('session.act'), sessionId: id, action: actionSchema, lease, requestId: id.optional() }),
  z.object({ type: z.literal('session.extract'), sessionId: id, input: z.object({ selector: z.string().max(2000).optional(), limit: z.number().int().min(1).max(500).optional(), name: z.string().max(200).optional(), query: z.string().max(2000).optional(), collectionId: id.optional(), expectedCount: z.number().int().nonnegative().max(1000000).optional() }), lease }),
  z.object({ type: z.literal('session.record'), sessionId: id, enabled: z.boolean() }),
  z.object({ type: z.literal('proposal.create'), sessionId: id, title: z.string().min(1).max(200), action: actionSchema, verification: verificationSchema, lease, requestId: id.optional() }),
  ...(['proposal.approve', 'proposal.reject', 'proposal.verify'] as const).map(type => z.object({ type: z.literal(type), proposalId: id })),
  z.object({ type: z.literal('collection.export'), collectionId: id, format: z.enum(['json', 'csv', 'markdown']) }),
  z.object({ type: z.literal('collection.delete'), collectionId: id }),
  z.object({ type: z.literal('checkpoint.restore'), checkpointId: id, name: z.string().min(1).max(PROFILE_NAME_MAX_LENGTH).optional() }),
  z.object({ type: z.literal('settings.update'), input: z.object({ maxSessions: z.number().int().min(1).max(10).optional(), defaultEngine: z.enum(['chromium', 'fingerprint']).optional(), defaultInteraction: z.enum(['instant', 'natural']).optional(), idleTimeoutMinutes: z.number().int().min(0).max(1440).optional() }) }),
]);

export function parseCommand(value: unknown): Command { return commands.parse(value); }
