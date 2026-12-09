import type { Artifact, ElementReference } from "./types";

export type Authority = "read" | "run" | "admin" | "human";
export type TokenScope = Exclude<Authority, "human">;
export type Locator =
  | { ref: string; selector?: never; frames?: never; shadow?: never }
  | { selector: string; ref?: never; frames?: string[]; shadow?: "open" };
export type ObservationScope =
  | { ref: string; selector?: never }
  | { selector: string; ref?: never };
export interface ObserveOptions {
  find?: string;
  scope?: ObservationScope;
  interactiveOnly?: boolean;
  maxElements?: number;
  diff?: boolean;
  toFile?: boolean;
}
export type WaitCondition =
  | { urlIncludes: string; state?: never }
  | { text: string; state: "visible" | "hidden" }
  | (Locator & { state: "visible" | "hidden" | "attached" | "detached" | "enabled" });
export type DialogPolicy = "auto" | "attention";
export type EvaluationWorld = "isolated" | "page";
export type EvaluationResult = { scopeVerification?: "unverified" } & (
  | { type: "undefined" }
  | { type: "bigint"; value: string; truncated: false; bytes: number }
  | { type: "json"; value: unknown; truncated: false; bytes: number }
  | { type: "json" | "bigint"; preview: string; truncated: true; bytes: number }
);
export interface DiagnosticEntry {
  id: number;
  requestId?: string;
  pageId: string;
  frame?: string;
  docKey?: string;
  at?: string;
  level?: string;
  text?: string;
  url?: string;
  method?: string;
  status?: number;
  line?: number;
  type?: string;
  failed?: boolean;
  errorText?: string;
  bytes?: number;
  startedAt?: string;
  finishedAt?: string;
}
export interface DiagnosticPage {
  enabled: boolean;
  redaction?: "degraded";
  items: DiagnosticEntry[];
  nextCursor: string;
  droppedBefore: number;
}
export interface Download {
  updatedAt?: string;
  id: string;
  pageId: string;
  suggestedName: string;
  status: "in_progress" | "completed" | "interrupted";
  bytes: number;
  sha256?: string;
  artifactId?: string;
  reason?: string;
}
export interface Dialog {
  dialogId: string;
  pageId: string;
  docKey: string;
  type: "alert" | "beforeunload" | "confirm" | "prompt";
  message: string;
  defaultPrompt?: string;
}
export interface DialogEvent {
  type: Dialog["type"];
  message: string;
  origin: string;
  action: "accept" | "dismiss";
  at: string;
}
export type ReconciliationOutcome = "applied" | "not_applied" | "partial" | "unresolved";
export interface Reconciliation {
  records?: Reconciliation[];
  targetId: string;
  itemId: string;
  id: string;
  kind: "operation" | "proposal" | "run";
  outcome: ReconciliationOutcome;
  reason: string;
  revision: number;
  actor: string;
  at: string;
}
export interface ResumeNote {
  id: string;
  note: string;
  generation: number;
  at: string;
  expiresAt: string;
}
export interface EvaluationMember {
  id: string;
  expectedRevision: number;
}
interface AttentionItemBase {
  runEpoch?: number;
  attentionId?: string;
  title: string;
  createdAt: string;
  actions: string[];
  id: string;
  sessionId?: string;
  runId?: string;
  operationId?: string;
  proposalId?: string;
  reason: string;
  revision: number;
}
export type AttentionItem = AttentionItemBase &
  (
    | { kind: "session" | "run" | "proposal" | "outcome" }
    | { kind: "evaluations"; count: number; members: EvaluationMember[] }
  );
export interface AttentionPage {
  items: AttentionItem[];
  nextCursor: string;
  total: number;
}
export interface CredentialInfo {
  credentialId: string;
  name: string;
  scope: TokenScope;
  client: string;
  clientNote: string;
}
export interface ExternalAttachment {
  sessionId: string;
  generation: number;
  ticket: string;
  wsUrl: string;
  httpUrl: string;
  expiresAt: string;
}
export interface ObservationCoverage {
  frames: number;
  excludedOrigins: string[];
  limitedBy: string[];
  unavailableFrames: { path: string[]; origin: string; reason: string }[];
}
export interface ObservationDiff {
  added: ElementReference[];
  changed: ElementReference[];
  removed: string[];
}
export interface ObservationMetadata {
  dialogHistoryTotal?: number;
  downloadsTotal?: number;
  dialogHistory?: DialogEvent[];
  downloads?: Download[];
  baseline?: "missing" | "incompatible" | "compatible";
  snapshotId?: string;
  baseId?: string;
  truncated?: boolean;
  coverage?: ObservationCoverage;
  diff?: ObservationDiff;
  dialog?: Dialog;
  artifact?: Artifact;
  cacheStatus?: "cached" | "full_uncached" | "diff_uncached" | "full" | "dialog";
}

export interface ExternalControl {
  attentionReason?: string;
  owner: string;
  since: string;
  connected: boolean;
}

export interface AttentionSummary {
  count: number;
  items: AttentionItem[];
}
