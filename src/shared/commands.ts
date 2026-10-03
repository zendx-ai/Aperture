import { z } from 'zod';
import { COMMAND_LIMITS as limits, PROFILE_NAME_MAX_LENGTH } from './limits.js';

// Structural input rules belong to the workspace domain. Authorization, URL and
// proxy policy, lifecycle checks and configuration defaults remain in Workspace.
export const idSchema = z.string().min(1).max(limits.idLength);
export const requestIdSchema = z.string().min(1).max(limits.requestIdLength);
export const engineSchema = z.enum(['chromium', 'fingerprint']);
export const interactionSchema = z.enum(['instant', 'natural']);
export const profileNameSchema = z.string().trim().min(1).max(PROFILE_NAME_MAX_LENGTH);
export const proposalTitleSchema = z.string().trim().min(1).max(200);
const url = z.string().max(limits.urlLength);
const target = {
  ref: z.string().min(1).max(500).optional(),
  selector: z.string().min(1).max(limits.selectorLength).optional(),
  revision: z.number().int().nonnegative().optional(),
};
export const actionSchema = z.discriminatedUnion('type', [
  z.strictObject({ type: z.literal('navigate'), url: url.min(1) }),
  z.strictObject({ type: z.literal('click'), ...target }),
  z.strictObject({ type: z.literal('fill'), ...target, text: z.string().max(limits.textLength) }),
  z.strictObject({ type: z.literal('type'), ...target, text: z.string().max(limits.textLength) }),
  z.strictObject({ type: z.literal('press'), key: z.string().min(1).max(100) }),
  z.strictObject({ type: z.literal('scroll'), x: z.number().min(-50000).max(50000).optional(), y: z.number().min(-50000).max(50000) }),
  z.strictObject({ type: z.literal('back') }),
  z.strictObject({ type: z.literal('forward') }),
  z.strictObject({ type: z.literal('reload') }),
  z.strictObject({ type: z.literal('newPage'), url: url.optional() }),
  z.strictObject({ type: z.literal('switchPage'), pageId: z.string().min(1).max(200) }),
  z.strictObject({ type: z.literal('closePage'), pageId: z.string().min(1).max(200) }),
  z.strictObject({ type: z.literal('pointer'), x: z.number().min(0).max(100000), y: z.number().min(0).max(100000), button: z.enum(['left', 'right']).optional() }),
  z.strictObject({ type: z.literal('upload'), ...target, fileId: z.uuid() }),
]).refine(action => !['click', 'fill', 'type', 'upload'].includes(action.type) || ('ref' in action && !!action.ref) || ('selector' in action && !!action.selector), 'Provide an observed reference or selector.');

export const verificationSchema = z.strictObject({
  selector: z.string().min(1).max(limits.selectorLength).optional(),
  text: z.string().min(1).max(4000).optional(),
  urlIncludes: z.string().min(1).max(4000).optional(),
  timeoutMs: z.number().int().min(0).max(limits.verificationMaxTimeoutMs).optional(),
});
export const profileSchema = z.strictObject({
  name: profileNameSchema,
  notes: z.string().max(4000).optional(),
  tags: z.array(z.string().trim().min(1).max(limits.tagLength)).max(limits.tags).optional(),
  color: z.string().regex(/^#[0-9a-fA-F]{6}$/).optional(),
  engine: engineSchema.optional(), mode: z.enum(['quick', 'persistent', 'inspect']).optional(),
  locale: z.string().min(2).max(limits.localeLength).optional(),
  timezone: z.string().min(1).max(limits.timezoneLength).optional(),
  viewport: z.strictObject({ width: z.number().int().min(limits.viewportMinWidth).max(limits.viewportMaxWidth), height: z.number().int().min(limits.viewportMinHeight).max(limits.viewportMaxHeight) }).optional(),
  seed: z.number().int().min(1).max(limits.seedMax).optional(),
  interaction: interactionSchema.optional(),
  proxy: z.strictObject({ server: z.string().max(2000), username: z.string().max(500).optional(), password: z.string().max(2000).optional() }).nullable().optional(),
  startUrl: url.optional(), allowUnattendedWrites: z.boolean().optional(),
});
export const extractInputSchema = z.strictObject({
  selector: z.string().min(1).max(limits.selectorLength).optional(),
  limit: z.number().int().min(1).max(limits.extractionMaxRecords).optional(),
  name: z.string().trim().min(1).max(200).optional(),
  query: z.string().max(4000).optional(),
  collectionId: z.uuid().optional(),
  expectedCount: z.number().int().nonnegative().max(limits.extractionMaxExpectedCount).optional(),
});
export const settingsSchema = z.strictObject({
  maxSessions: z.number().int().min(1).max(limits.maxSessions).optional(),
  defaultEngine: engineSchema.optional(), defaultInteraction: interactionSchema.optional(),
  idleTimeoutMinutes: z.number().int().min(0).max(limits.idleMaxMinutes).optional(),
});
const leaseSchema = z.strictObject({ sessionId: idSchema, owner: idSchema, generation: z.number().int().nonnegative(), token: z.string().min(1).max(500) }).optional();
const sessionId = idSchema;
const profileId = idSchema;
const proposalId = idSchema;
const collectionId = idSchema;

export const commandSchemas = {
  'profile.create': z.strictObject({ type: z.literal('profile.create'), input: profileSchema }),
  'profile.update': z.strictObject({ type: z.literal('profile.update'), profileId, input: profileSchema.partial() }),
  'profile.duplicate': z.strictObject({ type: z.literal('profile.duplicate'), profileId }),
  'profile.delete': z.strictObject({ type: z.literal('profile.delete'), profileId }),
  'session.start': z.strictObject({ type: z.literal('session.start'), profileId, headless: z.boolean().optional() }),
  'session.quick': z.strictObject({ type: z.literal('session.quick'), url: url.optional(), engine: engineSchema.optional() }),
  'session.takeover': z.strictObject({ type: z.literal('session.takeover'), sessionId }),
  'session.resume': z.strictObject({ type: z.literal('session.resume'), sessionId }),
  'session.screenshot': z.strictObject({ type: z.literal('session.screenshot'), sessionId }),
  'session.stop': z.strictObject({ type: z.literal('session.stop'), sessionId, lease: leaseSchema }),
  'session.release': z.strictObject({ type: z.literal('session.release'), sessionId, lease: leaseSchema }),
  'session.acquire': z.strictObject({ type: z.literal('session.acquire'), sessionId, owner: idSchema }),
  'session.attention': z.strictObject({ type: z.literal('session.attention'), sessionId, reason: z.string().min(1).max(2000), lease: leaseSchema }),
  'session.observe': z.strictObject({ type: z.literal('session.observe'), sessionId, pageId: z.string().min(1).max(200).optional() }),
  'session.act': z.strictObject({ type: z.literal('session.act'), sessionId, action: actionSchema, lease: leaseSchema, requestId: requestIdSchema.optional() }),
  'session.extract': z.strictObject({ type: z.literal('session.extract'), sessionId, input: extractInputSchema, lease: leaseSchema }),
  'session.record': z.strictObject({ type: z.literal('session.record'), sessionId, enabled: z.boolean() }),
  'proposal.create': z.strictObject({ type: z.literal('proposal.create'), sessionId, title: proposalTitleSchema, action: actionSchema, verification: verificationSchema, lease: leaseSchema, requestId: requestIdSchema.optional() }),
  'proposal.approve': z.strictObject({ type: z.literal('proposal.approve'), proposalId }),
  'proposal.reject': z.strictObject({ type: z.literal('proposal.reject'), proposalId }),
  'proposal.verify': z.strictObject({ type: z.literal('proposal.verify'), proposalId }),
  'collection.export': z.strictObject({ type: z.literal('collection.export'), collectionId, format: z.enum(['json', 'csv', 'markdown']) }),
  'collection.delete': z.strictObject({ type: z.literal('collection.delete'), collectionId }),
  'checkpoint.create': z.strictObject({ type: z.literal('checkpoint.create'), profileId }),
  'checkpoint.restore': z.strictObject({ type: z.literal('checkpoint.restore'), checkpointId: idSchema, name: profileNameSchema.optional() }),
  'settings.update': z.strictObject({ type: z.literal('settings.update'), input: settingsSchema }),
} as const;
const [firstCommandSchema, ...remainingCommandSchemas] = Object.values(commandSchemas);
export const commandSchema = z.discriminatedUnion('type', [firstCommandSchema, ...remainingCommandSchemas]);
export type Command = z.infer<typeof commandSchema>;
export type BrowserAction = z.infer<typeof actionSchema>;
export type ProfileInput = z.infer<typeof profileSchema>;
export type Verification = z.infer<typeof verificationSchema>;
export type ExtractInput = z.infer<typeof extractInputSchema>;
export function parseCommand(value: unknown): Command { return commandSchema.parse(value); }
