export type ResourceType =
  | "image"
  | "media"
  | "script"
  | "stylesheet"
  | "font"
  | "fetch"
  | "xhr"
  | "other";
export type DirectStaticResource = "image" | "media" | "font" | "stylesheet" | "script";
export type DirectStaticPolicy = {
  enabled: boolean;
  resources?: DirectStaticResource[];
  hosts?: string[];
};
export type ResourceRule = {
  site?: string;
  action: "block" | "allow";
  resource: ResourceType | "any";
  pattern: string;
};
export type ContentEncoding = "br" | "gzip" | "deflate" | "zstd" | "identity" | "unknown";
export type PageFile = {
  contentEncoding?: ContentEncoding;
  contentKind?: string;
  id: number;
  url: string;
  method: string;
  resource: string;
  status?: number;
  rule?: number;
  outcome:
    | "loaded"
    | "direct"
    | "blocked"
    | "placeholder"
    | "cached"
    | "service-worker"
    | "pending"
    | "unconfirmed"
    | "failed"
    | "redirect"
    | "http-error";
  transferBytes: number | null;
  bodyBytes: number | null;
  directBytes?: number;
  declaredBytes?: number;
  blockRule?: ResourceRule;
};
export type TransferTotals = {
  encoded: {
    knownBytes: number;
    knownCount: number;
    pendingCount: number;
    unknownFinishedCount: number;
    complete: boolean;
  };
  decoded: { measuredBytes: number; measuredCount: number; unknownCount: number };
  blockedCount: number;
  placeholderCount: number;
  directStaticCount?: number;
  directStaticBytes?: number;
  cacheCount: number;
  failedCount: number;
};
export type PageFiles = {
  pageId: string;
  revision: number;
  url: string;
  site: string;
  total: number;
  matched: number;
  knownTransferBytes: number;
  unknownTransfers: number;
  droppedBefore: number;
  droppedEvents?: number;
  totalEncodedBytes?: {
    known: number;
    lowerBound: number;
    pending: number;
    unknown: number;
    complete: boolean;
  };
  totals: TransferTotals;
  byResource: Record<string, TransferTotals>;
  byContentEncoding?: Record<string, TransferTotals>;
  byContentKind?: Record<string, TransferTotals>;
  byHttpStatus?: Record<string, TransferTotals>;
  truncated: boolean;
  wait?: { settled: boolean; timedOut: boolean };
  redaction?: "degraded";
  items: PageFile[];
};
export type PageLoading = {
  images?: "load" | "placeholder" | "block";
  blockMedia?: boolean;
  blockAnalytics?: boolean;
  directStatic?: DirectStaticPolicy;
  rules?: ResourceRule[];
  hide?: string[];
  overrideOrigin?: string;
};
export type LoadingDecision = {
  action: "allow" | "block" | "placeholder" | "direct";
  rule?: number;
};
export type OverrideRequest =
  | { operation: "list" | "discard" | "clear" }
  | { operation: "source" | "disable"; sourceId: string }
  | { operation: "preview"; mode: "map"; sourceId: string; content: string }
  | { operation: "preview"; mode: "replace"; sourceId: string; find: string; content: string }
  | { operation: "enable"; previewId: string };
export type OverrideResource = {
  id: string;
  url: string;
  resource: "script" | "document";
  state: "ready" | "enabled" | "changed";
  bytes: number;
  enabled: boolean;
  applied: number;
};
export type OverridePreview = {
  id: string;
  sourceId: string;
  mode: "map" | "replace";
  matches: number;
  before: string;
  after: string;
  expiresAt: string;
};
export type PageOverrides = {
  origin: string;
  resources: OverrideResource[];
  preview?: OverridePreview;
  original?: string;
  active?: string;
  full?: boolean;
};
