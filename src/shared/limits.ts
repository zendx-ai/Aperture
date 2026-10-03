/** Profile labels use the same bound in the workspace, transports, and UI. */
export const PROFILE_NAME_MAX_LENGTH = 100;

/** User-facing input bounds shared by the domain, transports, runtime and UI. */
export const COMMAND_LIMITS = {
  idLength: 120,
  requestIdLength: 200,
  urlLength: 8000,
  selectorLength: 4000,
  textLength: 16000,
  tagLength: 50,
  tags: 30,
  localeLength: 60,
  timezoneLength: 100,
  viewportMinWidth: 320,
  viewportMaxWidth: 3840,
  viewportMinHeight: 240,
  viewportMaxHeight: 2160,
  seedMax: 2147483647,
  extractionMaxRecords: 500,
  extractionMaxExpectedCount: 10000000,
  verificationMaxTimeoutMs: 30000,
  maxSessions: 10,
  idleMaxMinutes: 1440,
} as const;
