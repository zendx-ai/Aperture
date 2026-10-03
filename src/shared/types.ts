import type { BrowserAction, Verification } from "./commands.js";
export type {
  BrowserAction,
  Command,
  ExtractInput,
  ProfileInput,
  Verification,
} from "./commands.js";

export type EngineKind = "chromium" | "fingerprint";
export type ProfileMode = "quick" | "persistent" | "inspect";
export type InteractionMode = "instant" | "natural";
export type ControlState = "agent" | "human" | "attention";

export interface Profile {
  id: string;
  name: string;
  notes: string;
  tags: string[];
  color: string;
  engine: EngineKind;
  mode: ProfileMode;
  locale: string;
  timezone: string;
  viewport: { width: number; height: number };
  seed: number;
  interaction: InteractionMode;
  proxy: { server: string; username?: string; hasPassword: boolean } | null;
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
export interface Session {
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
  attentionReason: string | null;
  metrics: SessionMetrics;
  recording: boolean;
}

export interface Lease {
  sessionId: string;
  owner: string;
  generation: number;
  token: string;
}
export interface Principal {
  kind: "human" | "agent";
  id: string;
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
export interface Collection {
  id: string;
  name: string;
  profileId: string;
  /** Initial collection query; each record retains its own first-capture query. */
  query: string;
  records: CollectionRecord[];
  completeness: "partial" | "complete" | "unknown";
  terminationReason: string;
  expectedCount: number | null;
  createdAt: string;
  updatedAt: string;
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
  id: string;
  name: string;
  kind: "screenshot" | "recording" | "json" | "csv" | "markdown";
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
export interface EngineStatus {
  id: EngineKind;
  name: string;
  available: boolean;
  version: string | null;
  description: string;
  reason?: string;
  capabilities: string[];
}
export interface WorkspaceSettings {
  maxSessions: number;
  defaultEngine: EngineKind;
  defaultInteraction: InteractionMode;
  idleTimeoutMinutes: number;
}
export interface WorkspaceState {
  profiles: Profile[];
  sessions: Session[];
  collections: Collection[];
  proposals: Proposal[];
  operations: Operation[];
  artifacts: Artifact[];
  checkpoints: Checkpoint[];
  engines: EngineStatus[];
  settings: WorkspaceSettings;
  version: string;
}

export interface CommandData {
  profile?: Profile;
  session?: Session;
  lease?: Lease;
  observation?: Observation;
  collection?: Collection;
  proposal?: Proposal;
  artifact?: Artifact;
  checkpoint?: Checkpoint;
}
export interface CommandResult {
  data: CommandData;
  state: WorkspaceState;
}
export interface ApiError {
  code: string;
  message: string;
  details?: string;
}
