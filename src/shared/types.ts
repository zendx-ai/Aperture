export type * from "./wave2.types";
export type * from "./wave3.types";
import type {
  ArtifactOwner,
  BulkOperation,
  CookieExportResult,
  CookieImportResult,
  GeolocationPolicy,
  Group,
  IdentityProvenance,
  IdentityReport,
  ItemOutcome,
  Proxy,
  ProxyPage,
  RetentionSettings,
  Route,
  Template,
} from "./wave3.types";
import type {
  ResumeNote,
  ExternalAttachment,
  ExternalControl,
  ObservationMetadata,
  EvaluationResult,
  DiagnosticPage,
  Download,
  AttentionPage,
  AttentionSummary,
  Reconciliation,
  Dialog,
  DialogPolicy,
  DialogEvent,
} from "./wave2.types";
export type DisplayMode = "window" | "background" | "headless";
export interface DisplayConfiguration {
  physical: { width: number; height: number };
  scaleFactor: number;
  workArea: { width: number; height: number };
  left: number;
  top: number;
  source: "host" | "default" | "xvfb" | "same-class";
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

export type EngineKind = "chromium" | "fingerprint" | "persona-chromium" | "android-device";
export type EngineProtocol = "cdp";
export type CapabilityState =
  | "supported"
  | "limited"
  | "unsupported"
  | "unverified"
  | "unavailable";
export interface CapabilityEntry {
  id: string;
  declared: CapabilityState;
  available: CapabilityState;
  qualified: CapabilityState;
  effective: CapabilityState;
  reason?: string;
}
export type PersonaClass =
  | "host-native"
  | "host-same-class"
  | "cross-os"
  | "mobile-emulated"
  | "mobile-device";
export type NoiseScope = "off" | "profile" | "site";
export type GPUPolicy = "host" | "persona-string" | "bridge";
export interface PersonaRef {
  id: string;
  revision: number;
  digest: string;
}
export interface PersonaPolicy {
  class: PersonaClass;
  noise: NoiseScope;
  noiseSurfaces?: string[];
  gpu: GPUPolicy;
  ref?: PersonaRef;
  bridgeUrl?: string;
}
export interface PersonaSummary {
  id: string;
  revision: number;
  name: string;
  digest: string;
  provenance: string;
  platform: string;
  arch: string;
  browserMajor: number;
  webglRenderer: string;
  fontCount: number;
  updatedAt: string;
  usedByProfiles: number;
}
export interface PersonaLintFinding {
  code: string;
  severity: "error" | "warn" | "info";
  field?: string;
  message: string;
}
export type InteractionMode = "instant" | "natural";
export type HardwareMode = "native" | "same-class";
export type BehaviorMode = "standard" | "human";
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
export type ControlState = "agent" | "human" | "attention" | "external";

export interface Viewport {
  width: number;
  height: number;
}
export interface Profile {
  pageLoading?: import("./loading.types").PageLoading;
  id: string;
  name: string;
  notes: string;
  tags: string[];
  color: string;
  engine: EngineKind;
  disposable?: boolean;
  locale: string;
  timezone: string;
  viewport: Viewport;
  seed: number;
  interaction: InteractionMode;
  hardwareMode?: HardwareMode;
  behaviorMode?: BehaviorMode;
  persona?: PersonaPolicy;
  deviceId?: string;
  extensionPins?: ExtensionPin[];
  proxyId: string | null;
  groupId: string | null;
  trashedAt: string | null;
  purging: boolean;
  strictProxy: boolean;
  proxyPolicy?: "optional" | "required";
  expectedProxyIp?: string;
  matchProxyTimezone?: boolean;
  matchProxyLocale?: boolean;
  geolocation?: GeolocationPolicy;
  identitySources?: IdentityProvenance;
  startUrl: string;
  allowUnattendedWrites: boolean;
  createdAt: string;
  updatedAt: string;
  lastUsedAt: string | null;
}

export interface PageInfo {
  documentRevision?: number;
  revision?: number;
  id: string;
  url: string;
  title: string;
}
export interface SessionMetrics {
  activeOverrides?: number;
  blockedRequests?: number;
  placeholderImages?: number;
  directStaticRequests?: number;
  directStaticBytes?: number;
  directStaticErrors?: number;
  loadingErrors?: number;
  memoryMb: number | null;
  physicalFootprintMb?: number;
  memorySource: string;
  responseBytes: number;
  requests: number;
  failedRequests: number;
  actions: number;
}
export interface IdentityCoverage {
  coverage: "complete" | "partial";
  gaps: { context: string; field: string; reason: string; at: string }[];
}
export type ChallengePhase = "detected" | "solving" | "solved" | "unresolved" | "manual_attention";
export interface ChallengeState {
  kind: string;
  label?: string;
  provider: "built-in" | "byok-llm";
  model?: string;
  phase: ChallengePhase;
  attempts: number;
  pageOrigin?: string;
  frameOrigin?: string;
  updatedAt: string;
  solvedAt?: string;
  detail?: string;
}
export interface Session extends EngineIdentity {
  proxyPolicy?: "optional" | "required";
  proxyEnforced?: boolean;
  capture?: import("./capture.types").CapturePolicy;
  runtimeEnabled: boolean;
  runtimeEnabledReason?: "console_capture" | "page_evaluation";
  consoleCapture: boolean;
  effectiveLocale?: string;
  effectiveTimezone?: string;
  attentionStartedAt?: string;
  dialog?: Dialog;
  dialogs?: DialogPolicy;
  agentResumeAvailable?: boolean;
  allowedOrigins?: string[];
  resumeNotes?: ResumeNote[];
  external?: ExternalControl;
  display: DisplayMode;
  purpose?: "interactive" | "run" | "maintenance";
  proxyId?: string;
  proxyRevision?: number;
  route?: Route;
  identity: IdentityCoverage;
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
  launchFailed?: boolean;
  failureReason?: string | null;
  attentionReason: string | null;
  challenge?: ChallengeState;
  metrics: SessionMetrics;
  recording: boolean;
  inputMode: InputMode;
  pacing: InputPacing;
}

export interface ElementReference {
  sensitive?: boolean;
  frame: { path: string[]; origin: string };
  ref: string;
  role: string;
  name: string;
  tag: string;
  type?: string;
  value?: string;
}
export interface Observation extends ObservationMetadata {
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
  truncated?: boolean;
  id: string;
  text: string;
  href: string | null;
  sourceUrl: string;
  capturedAt: string;
  parentId?: string | null;
}
export interface RowPage {
  generation: number;
  pageId: string;
  revision: number;
  sourceUrl: string;
  capturedAt: string;
  matched: number;
  scanned: number;
  nextOffset?: number;
  omittedByReadLimit: boolean;
  items: Pick<ResearchRecord, "text" | "href" | "truncated">[];
}

export interface CollectionRecord extends ResearchRecord {
  /** Query at first capture; null means the legacy record's query was not recorded. */
  query: string | null;
}
export interface CollectionSummary {
  id: string;
  name: string;
  profileId: string;
  omittedByReadLimit?: boolean;
  textClipped?: boolean;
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
  externalControl?: {
    owner: string;
    since: string;
    until?: string;
    endReason?: string;
  };
  dialog?: Dialog;
  dialogEvents?: DialogEvent[];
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
  captureSessionId?: string;
  capturedBodyBytes?: number;
  skippedFrames?: number;
  sha256?: string;
  id: string;
  name: string;
  kind:
    | "screenshot"
    | "recording"
    | "json"
    | "csv"
    | "markdown"
    | "run-result"
    | "download"
    | "observation"
    | "response-evidence"
    | "checkpoint"
    | "cookie-export"
    | "cookie-rollback"
    | "portable-archive";
  profileId: string | null;
  owner?: ArtifactOwner;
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
  protocol?: EngineProtocol;
  id: EngineKind;
  name: string;
  available: boolean;
  version: string | null;
  description: string;
  reason?: string;
  capabilities: string[];
  capabilityMatrix?: CapabilityEntry[];
}
export type ProfileEngineStatus = Pick<EngineStatus, "available" | "version" | "reason">;

export interface WorkspaceSettings {
  downloadMaxBytes?: number;
  maxSessions: number;
  sessionLimitVersion?: number;
  defaultEngine: EngineKind;
  defaultInteraction: InteractionMode;
  defaultHardwareMode?: HardwareMode;
  defaultBehaviorMode?: BehaviorMode;
  defaultMatchProxyTimezone?: boolean;
  defaultMatchProxyLocale?: boolean;
  idleTimeoutMinutes: number;
  inputRules: InputRule[];
  echoUrl?: string;
  echoIpField?: string;
  echoCountryField?: string;
  echoTimezoneField?: string;
  retention?: RetentionSettings;
  gpuBridge?: GPUBridgeConfig | null;
}
export interface WorkspaceCapacity {
  unavailable?: boolean;
  unlimited?: boolean;
  max: number;
  active: number;
  reserved: number;
  available: number;
  holders: Array<{
    sessionId: string;
    profileId: string;
    status: string;
    control: string;
    reason: string;
    mine: boolean;
  }>;
}

export interface ProfileCleanupStage {
  status:
    | "available"
    | "blocked"
    | "unavailable"
    | "already_trashed"
    | "purge_pending"
    | "requires_process_check";
  blockers: Array<{ kind: string; id: string; reason: string; action: string }>;
}

export interface ProfileCleanupPlan {
  profileId: string;
  profileState: "active" | "stopped" | "trashed" | "purging" | "disposable";
  browserProcessCheck: "not_checked";
  authorizesChange: false;
  trash: ProfileCleanupStage;
  restore: ProfileCleanupStage;
  purge: ProfileCleanupStage;
}

export interface WorkspaceState {
  capacity?: WorkspaceCapacity;
  workspaceId?: string;
  reconciliationCount: number;
  reconciliations: Reconciliation[];
  attention?: AttentionSummary;
  tasks: TaskSummary[];
  runs: RunSummary[];
  taskCount: number;
  runCount: number;
  proxyCount: number;
  proxiesTruncated?: boolean;
  tasksOmitted: number;
  runsOmitted: number;
  unresolvedRunCount: number;
  proxies: Proxy[];
  groups: Group[];
  templates: Template[];
  bulkOperations: BulkOperation[];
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

export interface BatchResult {
  completed: number;
  total: number;
}

export interface RotationOutcome {
  method: string;
  dispatched: boolean;
  statusCode?: number;
  routesMarkedStale: number;
  historicalCheckUnavailable?: boolean;
  error?: string;
}

export interface IdentitySuggestions {
  country: string;
  timezones: string[];
  locale?: string;
}

export interface WebsiteAccount {
  id: string;
  revision: number;
  platform: string;
  username?: string;
  email?: string;
}

export interface AccountMatch {
  profileId: string;
  profileName: string;
  platform: string;
}

export interface WebsiteAccountList {
  profileId: string;
  items: WebsiteAccount[];
  expectedProxyIp?: string;
  lastVerifiedExit?: { exitIp: string; country?: string; checkedAt: string };
}

export interface ExtensionPin {
  id: string;
  version: string;
  sha256: string;
  name?: string;
  enabled: boolean;
  warWarning?: boolean;
}

export interface ManagedExtension {
  id: string;
  version: string;
  name: string;
  sha256: string;
  source: string;
  warResources?: string[];
  warWarning?: boolean;
  manifestVersion: number;
  createdAt: string;
  profileCount: number;
}

export interface SyncGroup {
  id: string;
  name: string;
  leaderSessionId: string;
  followerSessionIds: string[];
  minDelayMs: number;
  maxDelayMs: number;
  allowCrossOrigin?: boolean;
  status: "active" | "paused";
  lastPauseReason?: string;
  sequence: number;
  createdAt: string;
  updatedAt: string;
}

export interface SyncDispatchResult {
  groupId: string;
  sequence: number;
  status: string;
  pauseReason?: string;
  outcomes: Array<{
    sessionId: string;
    role: string;
    delayMs: number;
    status: string;
    operationId?: string;
    completed: number;
    total: number;
    code?: string;
    message?: string;
  }>;
}

export interface Schedule {
  id: string;
  name: string;
  taskId: string;
  taskRevision: number;
  expectedProfile?: import("./commands.js").ExpectedProfile;
  rrule: string;
  timezone: string;
  jitterSeconds: number;
  missedRunPolicy: "skip" | "run-once" | "catch-up-latest";
  enabled: boolean;
  nextRunAt?: string | null;
  lastRunAt?: string | null;
  lastRunId?: string;
  lastStatus?: string;
  lastSkipReason?: string;
  runCount?: number;
  createdAt: string;
  updatedAt: string;
}

export interface Device {
  id: string;
  serial: string;
  model?: string;
  androidVersion?: string;
  chromeVersion?: string;
  transport?: string;
  status: string;
  proxyMode?: string;
  verifiedExitIp?: string;
  boundProfileId?: string;
  lastSeenAt: string;
  createdAt: string;
  updatedAt: string;
}

export interface GPUBridgeConfig {
  url: string;
  mode?: string;
  allowList?: string[];
  denyList?: string[];
  fallback?: "block" | "local";
  hasToken?: boolean;
  clientCertPath?: string;
  clientKeyPath?: string;
  caPath?: string;
}

export interface CommandData extends TaskCommandData {
  personas?: PersonaSummary[];
  personaPresets?: PersonaSummary[];
  personaSummary?: PersonaSummary;
  lintFindings?: PersonaLintFinding[];
  managedExtensions?: ManagedExtension[];
  managedExtension?: ManagedExtension;
  syncGroup?: SyncGroup;
  syncGroups?: SyncGroup[];
  syncDispatch?: SyncDispatchResult;
  warmupRecipe?: { config: unknown; steps: string[]; warnings?: string[] };
  schedule?: Schedule;
  schedules?: Schedule[];
  device?: Device;
  devices?: Device[];
  cacheStats?: import("./runtime-read.types").PublicCacheStats;
  health?: import("./runtime-read.types").SessionHealth;
  captureStats?: import("./capture.types").CaptureStats;
  captureSummary?: import("./capture.types").CaptureSummary;
  captureReplay?: import("./capture.types").CaptureReplay;
  capturedResponse?: import("./capture.types").CapturedResponse;
  cleanupPlan?: ProfileCleanupPlan;
  accounts?: WebsiteAccountList;
  accountMatches?: { items: AccountMatch[]; total: number; truncated: boolean };
  decision?: import("./loading.types").LoadingDecision;
  overrides?: import("./loading.types").PageOverrides;
  files?: import("./loading.types").PageFiles;
  pick?: import("./wave4.types").PickResult;
  retention?: RetentionSettings;
  retentionPreview?: import("./wave4.types").RetentionPreview;
  retentionPrune?: import("./wave4.types").RetentionPrune;
  recoveryNotices?: string[];
  image?: { data: string; mimeType: "image/jpeg"; width: number; height: number };
  evaluation?: EvaluationResult;
  console?: DiagnosticPage;
  network?: DiagnosticPage;
  downloads?: Download[];
  dialogHistory?: DialogEvent[];
  attention?: AttentionPage;
  reconciliation?: Reconciliation;
  attachment?: ExternalAttachment;
  resumeNotes?: ResumeNote[];
  profile?: Profile;
  profiles?: Profile[];
  proxy?: Proxy;
  proxies?: ProxyPage;
  pasteOutcomes?: ItemOutcome[];
  importOutcomes?: ItemOutcome[];
  rotation?: RotationOutcome;
  suggestions?: IdentitySuggestions;
  group?: Group;
  groups?: Group[];
  template?: Template;
  templates?: Template[];
  bulk?: BulkOperation;
  cookieExport?: CookieExportResult;
  cookieImport?: CookieImportResult;
  identity?: IdentityReport;
  session?: Session;
  observation?: Observation;
  batch?: BatchResult;
  collection?: CollectionSummary;
  rows?: RowPage;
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
  state?: WorkspaceState;
}
