// React's compile-time view of the Go command contract. Validation and policy
// live in internal/workspace; keep the wire shapes aligned through E2E tests.
import type { DisplayMode, EngineKind, InputMode, InputRule } from "./types.js";
import type { TaskCommand } from "./task.types";

type Target = { ref?: string; selector?: string; revision?: number };

export type BrowserAction =
  | { type: "navigate"; url: string }
  | ({ type: "click" } & Target)
  | ({ type: "fill" | "type"; text: string } & Target)
  | { type: "press"; key: string }
  | { type: "scroll"; x?: number; y: number }
  | { type: "back" | "forward" | "reload" }
  | { type: "newPage"; url?: string }
  | { type: "switchPage" | "closePage"; pageId: string }
  | { type: "pointer"; x: number; y: number; button?: "left" | "right" }
  | ({ type: "upload"; fileId: string } & Target);

export interface ProfileInput {
  name: string;
  notes?: string;
  tags?: string[];
  color?: string;
  engine?: EngineKind;
  locale?: string;
  timezone?: string;
  viewport?: { width: number; height: number };
  seed?: number;
  interaction?: "instant" | "natural";
  proxy?: { server: string; username?: string; password?: string } | null;
  startUrl?: string;
  allowUnattendedWrites?: boolean;
}

export interface ExtractInput {
  selector?: string;
  limit?: number;
  name?: string;
  query?: string;
  collectionId?: string;
  expectedCount?: number;
}

export interface Verification {
  selector?: string;
  text?: string;
  urlIncludes?: string;
  timeoutMs?: number;
}

export interface Lease {
  sessionId: string;
  owner: string;
  generation: number;
  token: string;
}

export type Command =
  | TaskCommand
  | {
      type: "profile.enginePolicy";
      profileId: string;
      input: {
        family: "regular" | "testing";
        keychain: "system" | "legacy-mock";
        acknowledged: true;
      };
      requestId: string;
    }
  | { type: "profile.keep"; profileId: string; name: string; requestId: string }
  | { type: "profile.create"; input: ProfileInput }
  | { type: "profile.update"; profileId: string; input: Partial<ProfileInput> }
  | { type: "profile.duplicate" | "profile.delete"; profileId: string }
  | { type: "session.start"; profileId: string; display?: DisplayMode; inputMode?: InputMode }
  | {
      type: "session.quick";
      url?: string;
      engine?: EngineKind;
      display?: DisplayMode;
      inputMode?: InputMode;
    }
  | { type: "session.takeover" | "session.resume" | "session.screenshot"; sessionId: string }
  | { type: "session.show"; sessionId: string }
  | { type: "session.reopen"; sessionId: string; display: "window" | "background" }
  | { type: "session.stop" | "session.release"; sessionId: string }
  | { type: "session.pacing"; sessionId: string; inputMode: InputMode }
  | { type: "session.attention"; sessionId: string; reason: string }
  | { type: "session.observe"; sessionId: string; pageId?: string }
  | {
      type: "session.act";
      sessionId: string;
      action: BrowserAction;
      requestId?: string;
    }
  | { type: "session.extract"; sessionId: string; input: ExtractInput }
  | { type: "session.record"; sessionId: string; enabled: boolean }
  | {
      type: "proposal.create";
      sessionId: string;
      title: string;
      action: BrowserAction;
      verification: Verification;
      requestId?: string;
    }
  | { type: "proposal.approve" | "proposal.reject" | "proposal.verify"; proposalId: string }
  | { type: "collection.export"; collectionId: string; format: "json" | "csv" | "markdown" }
  | { type: "collection.delete"; collectionId: string }
  | {
      type: "collection.records";
      collectionId: string;
      input?: { cursor?: string; limit?: number };
    }
  | {
      type: "operation.list";
      input?: {
        cursor?: string;
        limit?: number;
        status?: "running" | "succeeded" | "failed" | "uncertain" | "waiting";
        sessionId?: string;
      };
    }
  | { type: "checkpoint.create"; profileId: string }
  | { type: "checkpoint.restore"; checkpointId: string; name: string }
  | {
      type: "settings.update";
      input: {
        maxSessions?: number;
        defaultEngine?: EngineKind;
        defaultInteraction?: "instant" | "natural";
        idleTimeoutMinutes?: number;
        inputRules?: InputRule[];
        // Rejects the update with settings_conflict if the saved rules changed.
        expectedInputRules?: InputRule[];
      };
    };
