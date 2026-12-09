import type { EngineKind } from "./types";

export interface ConnectionInfo {
  endpoint: string;
  version: string;
  tokenConfigured: boolean;
  mcp: {
    command: string;
    args: string[];
    env: { APERTURE_URL: string; APERTURE_DATA_DIR: string };
  };
  examples: { curl: string; cli: string };
  setup: Record<EngineKind, string>;
}
export type TokenScope = "read" | "run" | "admin";
export interface TokenMetadata {
  id: string;
  name: string;
  scope: TokenScope;
  createdAt: string;
  lastUsedAt?: string;
  revokedAt?: string;
  default: boolean;
  clientId?: string;
}
export type SetupClient = "claude-code" | "claude-desktop" | "cursor" | "codex" | "vscode";
export interface ClientSetup {
  client: {
    id: string;
    kind: SetupClient;
    projectDir?: string;
    credentialId: string;
    scope: TokenScope;
    tokenFile: string;
  };
  config: { path: string; format: "json" | "toml"; content: string; command?: string };
  warning?: string;
}
export interface CreatedToken {
  token: string;
  metadata: TokenMetadata;
}
export interface UploadResult {
  fileId: string;
}
