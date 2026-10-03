// React's compile-time view of the Go command contract. Validation and policy
// live in internal/workspace; keep the wire shapes aligned through E2E tests.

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
  engine?: "chromium" | "fingerprint";
  mode?: "quick" | "persistent" | "inspect";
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

interface Lease {
  sessionId: string;
  owner: string;
  generation: number;
  token: string;
}

export type Command =
  | { type: "profile.create"; input: ProfileInput }
  | { type: "profile.update"; profileId: string; input: Partial<ProfileInput> }
  | { type: "profile.duplicate" | "profile.delete"; profileId: string }
  | { type: "session.start"; profileId: string; headless?: boolean }
  | { type: "session.quick"; url?: string; engine?: "chromium" | "fingerprint" }
  | { type: "session.takeover" | "session.resume" | "session.screenshot"; sessionId: string }
  | { type: "session.stop" | "session.release"; sessionId: string; lease?: Lease }
  | { type: "session.acquire"; sessionId: string; owner: string }
  | { type: "session.attention"; sessionId: string; reason: string; lease?: Lease }
  | { type: "session.observe"; sessionId: string; pageId?: string }
  | {
      type: "session.act";
      sessionId: string;
      action: BrowserAction;
      lease?: Lease;
      requestId?: string;
    }
  | { type: "session.extract"; sessionId: string; input: ExtractInput; lease?: Lease }
  | { type: "session.record"; sessionId: string; enabled: boolean }
  | {
      type: "proposal.create";
      sessionId: string;
      title: string;
      action: BrowserAction;
      verification: Verification;
      lease?: Lease;
      requestId?: string;
    }
  | { type: "proposal.approve" | "proposal.reject" | "proposal.verify"; proposalId: string }
  | { type: "collection.export"; collectionId: string; format: "json" | "csv" | "markdown" }
  | { type: "collection.delete"; collectionId: string }
  | { type: "checkpoint.create"; profileId: string }
  | { type: "checkpoint.restore"; checkpointId: string; name?: string }
  | {
      type: "settings.update";
      input: {
        maxSessions?: number;
        defaultEngine?: "chromium" | "fingerprint";
        defaultInteraction?: "instant" | "natural";
        idleTimeoutMinutes?: number;
      };
    };
