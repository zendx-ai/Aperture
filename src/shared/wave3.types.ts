import type {
  BehaviorMode,
  EngineKind,
  HardwareMode,
  IdentityCoverage,
  InteractionMode,
  SessionGeometry,
  Viewport,
  Artifact,
} from "./types.js";

export interface Blocker {
  kind: string;
  id: string;
  label: string;
  reason: string;
}

export interface ProxyEndpoint {
  scheme: "http" | "https" | "socks5";
  host: string;
  port: number;
}

export interface ProxyCheck {
  revision: number;
  exitIp: string;
  country: string;
  timezone?: string;
  checkedAt: string;
  latencyMs: number;
  error?: string;
}

export interface ProxyCountryAcceptance {
  country: string;
  revision: number;
  acceptedAt: string;
  acceptedBy: string;
}

export interface Proxy extends ProxyEndpoint {
  id: string;
  name: string;
  hasUsername: boolean;
  hasPassword: boolean;
  changeIpUrlSet: boolean;
  tags: string[];
  revision: number;
  legacy?: boolean;
  lastCheck: ProxyCheck | null;
  acceptedProxyCountry: ProxyCountryAcceptance | null;
  createdAt: string;
  updatedAt: string;
}

export interface ProxyInput {
  expectedRevision?: number;
  name?: string;
  line?: string | null;
  server?: string | null;
  scheme?: "http" | "https" | "socks5";
  host?: string;
  port?: number;
  username?: string | null;
  password?: string | null;
  changeIpUrl?: string | null;
  clearCredentials?: boolean;
  tags?: string[];
}

export interface ProxyPage {
  items: Proxy[];
  nextCursor: string;
  total: number;
}

export interface Route {
  proxyId: string;
  revision: number;
  exitIp: string;
  country: string;
  timezone?: string;
  checkedAt: string;
  stale: boolean;
}

export interface Group {
  id: string;
  name: string;
  color: string;
  order: number;
}

export interface GroupInput {
  name?: string;
  color?: string;
  order?: number;
}

export interface GeolocationPolicy {
  mode: "auto" | "deny" | "manual";
  latitude?: number;
  longitude?: number;
  accuracy?: number;
}

export interface IdentityProvenance {
  locale: "proxy" | "manual" | "unknown";
  timezone: "proxy" | "manual" | "unknown";
  proxyId?: string;
  revision?: number;
}

export interface TemplateSettings {
  pageLoading?: import("./loading.types").PageLoading | null;
  engine?: EngineKind;
  viewport?: Viewport;
  locale?: string;
  timezone?: string;
  interaction?: InteractionMode;
  hardwareMode?: HardwareMode;
  behaviorMode?: BehaviorMode;
  persona?: import("./types.js").PersonaPolicy;
  startUrl?: string;
  groupId?: string | null;
  tags?: string[];
  geolocation?: GeolocationPolicy | null;
  strictProxy?: boolean;
}

export interface Template {
  id: string;
  name: string;
  settings: TemplateSettings;
  createdAt: string;
  updatedAt: string;
}

export interface TemplateInput {
  name?: string;
  fromProfileId?: string;
  settings?: TemplateSettings;
}

export type ItemOutcomeStatus =
  | "pending"
  | "succeeded"
  | "applied"
  | "created"
  | "reused"
  | "duplicate"
  | "invalid"
  | "skipped"
  | "failed";

export interface ItemOutcome {
  index: number;
  key: string;
  status: ItemOutcomeStatus;
  id?: string;
  duplicateOf?: string;
  code?: string;
  message?: string;
}

export interface BulkCounts {
  total: number;
  succeeded: number;
  failed: number;
  skipped: number;
  pending: number;
}

export type BulkActionKind =
  | "addTags"
  | "removeTags"
  | "setGroup"
  | "assignProxies"
  | "start"
  | "stop"
  | "trash"
  | "cookieExport"
  | "cookieImport";

export interface BulkInput {
  action: BulkActionKind;
  profileIds: string[];
  params?: Record<string, unknown>;
}

export type BulkOperationStatus =
  | "pending"
  | "running"
  | "succeeded"
  | "partial"
  | "failed"
  | "interrupted";

export interface BulkOperation {
  id: string;
  action: BulkActionKind;
  profileIds: string[];
  params?: Record<string, unknown>;
  assignments?: Record<string, string>;
  status: BulkOperationStatus;
  counts: BulkCounts;
  items: ItemOutcome[];
  createdAt: string;
  updatedAt: string;
}

export interface PartitionKey {
  topLevelSite?: string;
  hasCrossSiteAncestor?: boolean;
  opaque?: boolean;
}

export interface Cookie {
  name: string;
  value: string;
  domain: string;
  path: string;
  expires: number | null;
  httpOnly: boolean;
  secure: boolean;
  sameSite?: string;
  priority?: string;
  sourceScheme?: string;
  sourcePort?: number;
  partitionKey?: PartitionKey;
}

export interface CookieLossCounts {
  sameSite: number;
  priority: number;
  partition: number;
}

export interface CookieExportResult {
  format: "json" | "netscape";
  artifact?: Artifact;
  count: number;
  loss?: CookieLossCounts;
}

export interface CookieImportResult {
  format: "json" | "netscape";
  mode: "merge" | "replace";
  applied: number;
  skipped: number;
  failed: number;
  items: ItemOutcome[];
  backupArtifactId?: string;
}

export interface ObservedValue<T> {
  value: T;
  source: "observed" | "configured" | "unknown";
  observedAt?: string;
  context?: string;
  coverage?: string;
}

export interface WebRTCIdentity {
  mode: ObservedValue<string>;
  leakObserved?: ObservedValue<boolean>;
}

export type StealthCheckStatus = "pass" | "warn" | "fail" | "info";

export interface StealthCheck {
  id: string;
  label: string;
  status: StealthCheckStatus;
  observed: string;
  detail?: string;
}

export interface StealthAudit {
  summary: string;
  checks: StealthCheck[];
}

export interface ExtensionInfo {
  id: string;
  name: string;
  version: string;
  enabled: boolean | null;
  source: string;
}

export interface ClientHintsInfo {
  brands: string[];
  fullVersionList?: string[];
  platform?: string;
  architecture?: string;
  model?: string;
  mobile: boolean;
}

export interface IdentityReport {
  profileId: string;
  sessionId?: string;
  actualEngine?: string;
  userAgent: ObservedValue<string>;
  clientHints?: ObservedValue<ClientHintsInfo>;
  webglVendor?: ObservedValue<string>;
  webglRenderer: ObservedValue<string>;
  canvasMode: ObservedValue<string>;
  language: ObservedValue<string>;
  languages?: ObservedValue<string[]>;
  acceptLanguage?: ObservedValue<string>;
  timezone: ObservedValue<string>;
  geolocation: ObservedValue<string>;
  screen?: ObservedValue<string>;
  geometry?: SessionGeometry;
  webdriver?: ObservedValue<boolean>;
  hardwareMode?: ObservedValue<string>;
  hardwareConcurrency?: ObservedValue<number>;
  deviceMemory?: ObservedValue<number>;
  hardwareCoherence?: ObservedValue<string>;
  stealthAudit?: StealthAudit;
  coverage?: IdentityCoverage;
  webrtc: WebRTCIdentity;
  proxy?: ObservedValue<string>;
  route?: Route;
  extensions: ExtensionInfo[];
  extensionsNote: string;
}

export interface RetentionSettings {
  enabled: boolean;
  operationsDays: number;
  runsDays: number;
  artifactsDays: number;
}

export interface ArtifactOwner {
  kind: "run" | "collection" | "session" | "profile";
  id: string;
}
