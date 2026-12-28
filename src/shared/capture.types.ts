import type { TransferTotals } from "./loading.types";

type CaptureResource = "document" | "xhr" | "fetch";

export type CapturePolicy = {
  enabled: true;
  captureBodies?: "none" | "documents" | "all";
  includeResourceTypes?: CaptureResource[];
  excludeResourceTypes?: CaptureResource[];
  includeMimeTypes?: string[];
  maxBodyBytesPerResponse?: number;
  maxTotalBytes?: number;
  variant?: string;
};

export type CaptureLookup = {
  method: "GET";
  url: string;
  resource: CaptureResource;
  variant?: string;
};

export type CaptureStats = {
  sessionId: string;
  enabled: boolean;
  requests: number;
  droppedBefore: number;
  totals: TransferTotals;
  byPage: Record<string, TransferTotals>;
  byResource: Record<string, TransferTotals>;
};

export type CaptureSummary = {
  stats: CaptureStats;
  records: number;
  complete: number;
  uniqueBodies: number;
  storedBytes: number;
  truncated: boolean;
  reasons: Record<string, number>;
};

export type CapturedResponse = {
  record: {
    requestId: string;
    pageId: string;
    url: string;
    method: "GET";
    resource: CaptureResource;
    status: 200;
    mimeType: string;
    contentEncoding?: string;
    fromCache: boolean;
    startedAt: string;
    finishedAt: string;
    encodedBytes: number;
    decodedBytes: number;
    state: "complete";
    representation: "bytes" | "decoded_text";
    sha256: string;
    storedBytes?: number;
  };
  bodyBase64: string;
};

export type CaptureReplay = {
  artifactId: string;
  cacheOnly: true;
  variant?: string;
  entries: {
    url: string;
    resource: CaptureResource;
    mimeType: string;
    bytes: number;
    ambiguous: boolean;
  }[];
  document?: {
    record: CapturedResponse["record"];
    blocks: {
      kind: "heading" | "paragraph" | "list" | "pre" | "link";
      text: string;
      target?: CaptureLookup;
    }[];
    truncated: boolean;
  };
};
