export interface PublicCacheStats {
  requests: number;
  hits: number;
  misses: number;
  revalidated: number;
  stale: number;
  coalesced: number;
  bypassed: number;
  errors: number;
  evictions: number;
  hitRate: number;
  savedBytes: number;
  unknownSavings: number;
  entries: number;
  storedBytes: number;
  inFlight: number;
}

export interface SessionHealth {
  sessionId: string;
  profileId?: string;
  status: string;
  healthy: boolean;
  runtimeReachable: boolean;
  recommendation: string;
  recoverable: boolean;
  targetOrigin?: string;
  lastGoodPage?: { pageId?: string; url?: string; title?: string };
  reason?: string;
  checkedAt: string;
}
