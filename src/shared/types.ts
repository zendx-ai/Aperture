export type DisplayMode = "window" | "background" | "headless";
export interface DisplayConfiguration {
  physical: { width: number; height: number };
  scaleFactor: number;
  workArea: { width: number; height: number };
  left: number;
  top: number;
  source: "host" | "default" | "xvfb";
}
export interface SessionGeometry {
  requested: { width: number; height: number };
  observed: {
    innerWidth: number;
    innerHeight: number;
    outerWidth: number;
    outerHeight: number;
    screenWidth: number;
    screenHeight: number;
    devicePixelRatio: number;
    availWidth: number;
    availHeight: number;
  };
  verified: boolean;
  reason?: string;
  virtualDisplay: DisplayConfiguration | null;
}
export interface EngineIdentity {
  engineFamily?: string;
  qualification?: string;
  keychainMode?: string;
}

import type { BrowserAction, Verification } from "./commands.js";
import type { TaskCommandData, TaskSummary, RunSummary } from "./task.types";
export type {
  BrowserAction,
  Command,
  ExtractInput,
  ProfileInput,
  Verification,
} from "./commands.js";

export type EngineKind = "chromium" | "fingerprint" | "native-fingerprint";
export type InteractionMode = "instant" | "natural";
export type InputMode = "rules" | InteractionMode;
export interface InputRule {
  hostname: string;
  includeSubdomains: boolean;
  mode: InteractionMode;
}
export interface InputPacing {
  mode: InteractionMode;
  source: "task" | "website" | "profile";
  hostname?: string;
  rule?: InputRule;
}
export type ControlState = "agent" | "human" | "attention";

export interface Profile {
  id: string;
  name: string;
  notes: string;
  tags: string[];
  color: string;
  engine: EngineKind;
  disposable?: boolean;
  locale: string;
  timezone: string;
  viewport: { width: number; height: number };
  seed: number;
  interaction: InteractionMode;
  proxy: { server: string; hasUsername: boolean; hasPassword: boolean } | null;
  startUrl: string;
  allowUnattendedWrites: boolean;
  createdAt: string;
  updatedAt: string;
  lastUsedAt: string | null;
}

export interface PageInfo {
  id: string;
  url: string;
  title: string;
}
export interface SessionMetrics {
  memoryMb: number | null;
  memorySource: string;
  responseBytes: number;
  requests: number;
  failedRequests: number;
  actions: number;
}
export interface Session extends EngineIdentity {
  display: DisplayMode;
  identity: {
    coverage: "complete" | "partial";
    gaps: { context: string; field: string; reason: string; at: string }[];
  };
  geometry?: SessionGeometry;
  id: string;
  profileId: string;
  engine: EngineKind;
  engineVersion: string;
  status: "starting" | "running" | "stopped" | "crashed";
  control: ControlState;
  owner: string | null;
  generation: number;
  activePageId: string | null;
  pages: PageInfo[];
  startedAt: string;
  stoppedAt: string | null;
  /** The browser or its private quick-session data still needs acknowledged cleanup. */
  cleanupPending?: boolean;
  failureReason?: string | null;
  attentionReason: string | null;
  metrics: SessionMetrics;
  recording: boolean;
  inputMode: InputMode;
  pacing: InputPacing;
}

export interface ElementReference {
  ref: string;
  role: string;
  name: string;
  tag: string;
  type?: string;
  value?: string;
}
export interface Observation {
  sessionId: string;
  pageId: string;
  revision: number;
  url: string;
  title: string;
  capturedAt: string;
  text: string;
  elements: ElementReference[];
}

export interface ResearchRecord {
  id: string;
  text: string;
  href: string | null;
  sourceUrl: string;
  capturedAt: string;
  parentId?: string | null;
}
export interface CollectionRecord extends ResearchRecord {
  /** Query at first capture; null means the legacy record's query was not recorded. */
  query: string | null;
}
export interface CollectionSummary {
  id: string;
  name: string;
  profileId: string;
  /** Initial collection query; each record retains its own first-capture query. */
  query: string;
  recordCount: number;
  completeness: "partial" | "complete" | "unknown";
  terminationReason: string;
  expectedCount: number | null;
  createdAt: string;
  updatedAt: string;
}
export interface CollectionRecordPage {
  items: CollectionRecord[];
  nextCursor: string;
  total: number;
}
export interface OperationPage {
  items: Operation[];
  nextCursor: string;
}
export interface Proposal {
  id: string;
  sessionId: string;
  profileId: string;
  title: string;
  destination: string;
  action: BrowserAction;
  verification: Verification;
  status: "pending" | "executing" | "confirmed" | "uncertain" | "rejected" | "failed";
  evidence: string | null;
  error: string | null;
  createdAt: string;
  updatedAt: string;
}
export interface Operation {
  id: string;
  sessionId: string | null;
  profileId: string | null;
  actor: string;
  type: string;
  summary: string;
  status: "running" | "succeeded" | "failed" | "uncertain" | "waiting";
  detail: string | null;
  createdAt: string;
  completedAt: string | null;
}
export interface Artifact {
  skippedFrames?: number;
  sha256?: string;
  id: string;
  name: string;
  kind: "screenshot" | "recording" | "json" | "csv" | "markdown" | "run-result";
  profileId: string | null;
  mimeType: string;
  bytes: number;
  createdAt: string;
}
export interface Checkpoint {
  id: string;
  profileId: string;
  profileName: string;
  engine: EngineKind;
  createdAt: string;
  bytes: number;
  integrity: string;
  coverage: string[];
  exclusions: string[];
}
export interface EngineStatus extends EngineIdentity {
  displayModes: DisplayMode[];
  id: EngineKind;
  name: string;
  available: boolean;
  version: string | null;
  description: string;
  reason?: string;
  capabilities: string[];
}
export type ProfileEngineStatus = Pick<EngineStatus, "available" | "version" | "reason">;

export interface WorkspaceSettings {
  maxSessions: number;
  defaultEngine: EngineKind;
  defaultInteraction: InteractionMode;
  idleTimeoutMinutes: number;
  inputRules: InputRule[];
}
export interface WorkspaceState {
  tasks: TaskSummary[];
  runs: RunSummary[];
  taskCount: number;
  runCount: number;
  tasksOmitted: number;
  runsOmitted: number;
  unresolvedRunCount: number;
  profiles: Profile[];
  sessions: Session[];
  collections: CollectionSummary[];
  proposals: Proposal[];
  operations: Operation[];
  operationCount: number;
  operationsOmitted: number;
  artifacts: Artifact[];
  checkpoints: Checkpoint[];
  engines: EngineStatus[];
  profileEngines?: Record<string, ProfileEngineStatus>;
  settings: WorkspaceSettings;
  version: string;
}

export interface CommandData extends TaskCommandData {
  profile?: Profile;
  session?: Session;
  observation?: Observation;
  collection?: CollectionSummary;
  collectionRecords?: CollectionRecordPage;
  operations?: OperationPage;
  added?: number;
  duplicates?: number;
  operationId?: string;
  proposal?: Proposal;
  artifact?: Artifact;
  checkpoint?: Checkpoint;
}
export interface CommandResult {
  data: CommandData;
  state: WorkspaceState;
}
