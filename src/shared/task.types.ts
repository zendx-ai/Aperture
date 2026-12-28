import type { Locator } from "./wave2.types";
import type { TaskLocator } from "./wave4.types";
import type { EngineIdentity } from "./types";
import type { InputMode } from "./types";
import type { ExpectedProfile, Lease } from "./commands";
import type { CapturePolicy } from "./capture.types";

export interface RunLimits {
  activeSeconds: number;
  stepSeconds: number;
  attentionSeconds: number;
  authorizationSeconds: number;
  maxPages: number;
  maxRecords: number;
  maxDetails: number;
  maxBytes: number;
}
export interface TaskDefaults {
  maxConfigBytes: number;
  limits: RunLimits;
  maximumLimits: RunLimits;
  maxQueued: number;
  maxFields: number;
  maxBindings: number;
}
export type PageCondition = Locator & {
  state: "visible" | "absent";
  textIncludes?: string;
  timeoutMs?: number;
};
export interface FieldSource {
  frames?: string[];
  shadow?: "open";
  selector?: string;
  read: "text" | "value" | "attribute";
  attribute?: string;
}
export interface FieldSpec {
  name: string;
  label?: string;
  type: "string" | "url" | "decimal" | "date" | "boolean";
  source: FieldSource;
  required: boolean;
  normalize: "none" | "trim";
}
export type ValueRef =
  | { kind: "parameter"; name: string }
  | { kind: "text"; text: string }
  | { kind: "record"; runId: string; recordId: string; field: string; digest: string }
  | { kind: "file"; fileId: string; digest: string; sizeBytes: number };
export type FieldBinding = Locator & {
  value: ValueRef;
};
export interface SourceSpec {
  expectedPathPrefix?: string;
  url: string;
  queryBindings?: Record<string, string>;
  ready?: PageCondition;
  authAttention?: PageCondition;
  bindings?: FieldBinding[];
  applyFilter?: { frames?: string[]; shadow?: "open"; selector: string; ready?: PageCondition };
}
export type PaginationSpec =
  | { kind: "none" }
  | { kind: "next-link"; frames?: string[]; shadow?: "open"; selector: string }
  | {
      kind: "next-button" | "load-more";
      frames?: string[];
      shadow?: "open";
      selector: string;
      ready?: PageCondition;
    };
export interface DetailSpec {
  link: FieldSource;
  fields: FieldSpec[];
  ready?: PageCondition;
}
export type CollectionRows = string | TaskLocator;
export interface CollectionSpec {
  rows: CollectionRows;
  identity: string[];
  fields: FieldSpec[];
  next: PaginationSpec;
  detail?: DetailSpec;
  empty?: PageCondition;
}
export interface TaskConfig {
  recipe: { kind: "portal-collect"; version: 1 };
  profileId: string;
  parameters: Record<string, string>;
  source: SourceSpec;
  collection: CollectionSpec;
  limits: RunLimits;
  allowedOrigins: string[];
  capture?: CapturePolicy;
  inputMode: InputMode;
  formats: ("json" | "csv" | "markdown")[];
}
export interface TaskSummary {
  id: string;
  name: string;
  description: string;
  profileId: string;
  revision: number;
  archived: boolean;
  acceptedRunId?: string;
  createdAt: string;
  updatedAt: string;
}
export interface Task {
  id: string;
  name: string;
  description: string;
  revision: number;
  config: TaskConfig;
  archived: boolean;
  acceptedRunId?: string;
  createdAt: string;
  updatedAt: string;
}
export interface RunProgress {
  stage: string;
  pages: number;
  records: number;
  duplicates: number;
  conflicts: number;
  missing: number;
  details: number;
  failedDetails: number;
  bytes: number;
}
export interface RunClocks {
  activeMs: number;
  humanWaitMs: number;
  authorizationExpiresAt: string;
  activeStartedAt?: string;
}
export interface RunAttention {
  id: string;
  code: string;
  message: string;
  createdAt: string;
  deadline: string;
  resolvedAt?: string;
  resolvedBy?: string;
  note?: string;
}
export interface RunCursor {
  collectionStop?: string;
  url: string;
  nextUrl?: string;
  pageSequence: number;
  restartRequired: boolean;
  visited: string[];
  pageDigests: string[];
}
export interface RunResult {
  completeness: "unknown" | "partial" | "complete-within-scope";
  stopReason: string;
  revision: number;
  artifactIds: string[];
  acceptedAt?: string;
  issues: string[];
  archive?: {
    status: "pending" | "saved" | "skipped" | "failed";
    reason?: string;
    artifactId?: string;
    operationId?: string;
    records?: number;
    complete?: number;
    storedBytes?: number;
    truncated?: boolean;
    reasons?: Record<string, number>;
  };
}
export interface RunIdentity extends EngineIdentity {
  pageLoadingDigest?: string;
  profileId: string;
  engine: string;
  engineVersion: string;
  location: string;
  locale: string;
  timezone: string;
  identityPinned?: boolean;
  viewport: { width: number; height: number };
  seed: number;
}
export type RunStatus =
  | "queued"
  | "running"
  | "waiting-human"
  | "pausing"
  | "paused"
  | "cancelling"
  | "cancelled"
  | "completed"
  | "failed"
  | "uncertain";
export interface RunSummary {
  id: string;
  taskId: string;
  name: string;
  status: RunStatus;
  epoch: number;
  sessionId?: string;
  progress: RunProgress;
  result: RunResult;
  createdAt: string;
  attention?: RunAttention;
}
export interface Run extends RunSummary {
  taskRevision: number;
  config: TaskConfig;
  configDigest: string;
  principalId: string;
  sessionHistory: string[];
  identity: RunIdentity;
  startedAt?: string;
  finishedAt?: string;
  clocks: RunClocks;
  cursor?: RunCursor;
  repeatOfRunId?: string;
  archivedSource?: boolean;
  cleanupPending: boolean;
  lastError?: string;
}
export interface CapturedField {
  sourceUrl?: string;
  capturedAt?: string;
  value: string | null;
  missingReason?: string;
  truncated: boolean;
  source: FieldSource;
}
export interface CapturedRecord {
  id: string;
  sourceKey: string;
  keyStatus: string;
  fields: Record<string, CapturedField>;
  sourceUrl: string;
  capturedAt: string;
  pageId: string;
  revision: number;
  pageSequence: number;
  contentDigest: string;
  detailUrl?: string;
  conflict: boolean;
}
export interface PageCapture {
  url: string;
  pageId: string;
  revision: number;
  capturedAt: string;
  records: CapturedRecord[];
  nextUrl?: string;
  nextAvailable: boolean;
  emptyVerified: boolean;
  schemaMatched: boolean;
  truncated: boolean;
  issues: string[];
}
export interface RunEvent {
  sequence: number;
  runId: string;
  at: string;
  kind: string;
  message: string;
  operationId?: string;
}
export interface Page<T> {
  items: T[];
  nextCursor?: string;
  total: number;
}
export interface RecordPage extends Page<CapturedRecord> {
  snapshot: number;
}
export interface RunChange {
  key: string;
  kind: "added" | "changed" | "unchanged" | "ambiguous" | "not-observed" | "removed";
  before?: CapturedRecord;
  after?: CapturedRecord;
}
export interface RunComparison {
  runId: string;
  baselineRunId: string;
  compatible: boolean;
  reason?: string;
  counts: Record<string, number>;
  changes: RunChange[];
  nextCursor?: string;
}
export interface BindingReceipt {
  operationId: string;
  verified: boolean;
  coverage: string;
}
export interface ListInput {
  cursor?: string;
  limit?: number;
  query?: string;
  taskId?: string;
  status?: RunStatus;
}
export type TaskCommand =
  | { type: "task.defaults" }
  | { type: "task.list" | "run.list"; input?: ListInput }
  | { type: "task.get"; taskId: string }
  | {
      type: "task.save";
      input: {
        id?: string;
        expectedRevision?: number;
        name: string;
        description?: string;
        config: TaskConfig;
      };
      requestId: string;
    }
  | {
      type: "task.archive";
      taskId: string;
      input: { expectedRevision: number; archived: boolean };
      requestId: string;
    }
  | {
      type: "task.preview";
      taskId?: string;
      sessionId: string;
      lease?: Lease;
      input?: { config: TaskConfig };
    }
  | {
      type: "run.start";
      taskId: string;
      expectedProfile?: ExpectedProfile;
      captureRevision?: number;
      input?: { taskRevision?: number };
      requestId: string;
    }
  | { type: "run.repeat"; runId: string; captureRevision?: number; requestId: string }
  | { type: "run.pause" | "run.cancel"; runId: string; requestId: string }
  | { type: "run.get"; runId: string }
  | {
      type: "run.records" | "run.events";
      runId: string;
      input?: { cursor?: string; limit?: number };
    }
  | {
      type: "run.compare";
      runId: string;
      input?: { baselineRunId?: string; cursor?: string; limit?: number };
    }
  | {
      type: "run.resume";
      runId: string;
      input: { expectedEpoch: number; attentionId?: string; note?: string };
      requestId: string;
    }
  | {
      type: "run.accept";
      runId: string;
      input: { expectedResultRevision: number; acknowledgePartial?: boolean };
      requestId: string;
    }
  | { type: "run.export"; runId: string; format: "json" | "csv" | "markdown"; requestId: string }
  | {
      type: "session.bind";
      sessionId: string;
      lease?: Lease;
      input: FieldBinding;
      requestId: string;
    };
export interface TaskCommandData {
  task?: Task;
  run?: Run;
  tasks?: Page<TaskSummary>;
  runs?: Page<RunSummary>;
  records?: RecordPage;
  events?: Page<RunEvent>;
  comparison?: RunComparison;
  preview?: PageCapture;
  binding?: BindingReceipt;
  taskDefaults?: TaskDefaults;
}
