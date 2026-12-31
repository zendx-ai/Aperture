// React's compile-time view of the Go command contract. Validation and policy
// live in internal/workspace; keep the wire shapes aligned through E2E tests.
import type {
  BehaviorMode,
  DisplayMode,
  EngineKind,
  HardwareMode,
  InputMode,
  InputRule,
  RetentionSettings,
} from "./types.js";
import type { ResourceType, PageLoading, OverrideRequest } from "./loading.types";
import type { TaskCommand } from "./task.types";
import type { PickPoint } from "./wave4.types";
import type {
  BulkInput,
  GeolocationPolicy,
  GroupInput,
  IdentityProvenance,
  ProxyInput,
  ProxyCheck,
  TemplateInput,
} from "./wave3.types";

import type {
  Locator,
  ObserveOptions,
  WaitCondition,
  DialogPolicy,
  EvaluationWorld,
  ReconciliationOutcome,
  EvaluationMember,
} from "./wave2.types";

type Target = Locator & { revision?: number };

export interface ExpectedProfile {
  id: string;
  updatedAt: string;
  proxyId?: string;
  proxyRevision?: number;
}

export interface ExpectedTarget {
  generation: number;
  pageId: string;
  revision: number;
  reviewedSnapshotId?: string;
}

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
  | ({ type: "upload"; fileId: string } & Target)
  | { type: "wait"; condition: WaitCondition; timeoutMs: number }
  | ({ type: "hover" } & Target)
  | ({ type: "select" } & Target &
      ({ values: string[]; labels?: never } | { labels: string[]; values?: never }))
  | { type: "dialog"; policy: DialogPolicy };

export interface ProfileInput {
  pageLoading?: PageLoading | null;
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
  hardwareMode?: HardwareMode;
  behaviorMode?: BehaviorMode;
  persona?: import("./types.js").PersonaPolicy | null;
  deviceId?: string;
  confirmIdentityChange?: boolean;
  proxyId?: string | null;
  proxyLine?: string | null;
  groupId?: string | null;
  strictProxy?: boolean;
  proxyPolicy?: "optional" | "required";
  expectedProxyIp?: string | null;
  proxyGuard?: {
    assignedId?: string;
    expectedProxyIp?: string;
    selectedId?: string;
    revision?: number;
    check?: ProxyCheck;
  };
  matchProxyTimezone?: boolean;
  matchProxyLocale?: boolean;
  geolocation?: GeolocationPolicy | null;
  identitySources?: IdentityProvenance | null;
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

export type Verification = (
  | Locator
  | { ref?: never; selector?: never; frames?: never; shadow?: never }
) & {
  text?: string;
  urlIncludes?: string;
  timeoutMs?: number;
};

export interface Lease {
  sessionId: string;
  owner: string;
  generation: number;
  token: string;
}

export type Command = (
  | TaskCommand
  | { type: "cache.stats" }
  | { type: "persona.list" | "persona.presets" }
  | { type: "persona.get" | "persona.delete"; id: string }
  | {
      type: "persona.lint";
      input: {
        profileId?: string;
        engine?: EngineKind;
        engineMajor?: number;
        policy: import("./types.js").PersonaPolicy;
        personaId?: string;
        proxyVerifiedStatic?: boolean;
      };
    }
  | { type: "persona.import"; input: Record<string, unknown> }
  | {
      type: "persona.createFromPreset";
      input: { presetId: string; id?: string; name?: string };
    }
  | { type: "session.health"; sessionId: string }
  | { type: "session.waitForChallenge"; sessionId: string; timeoutMs?: number }
  | {
      type: "session.fetch";
      sessionId: string;
      input: {
        cache?: "public" | "";
        url: string;
        method?: string;
        headers?: Record<string, string>;
        body?: string;
        timeoutMs?: number;
        maxBytes?: number;
      };
      lease?: Lease;
    }
  | {
      type: "session.pageLoading";
      sessionId: string;
      input: { pageLoading?: PageLoading | null; preset?: "minimal-ssr" | "direct-static" };
      lease?: Lease;
    }
  | {
      type: "pageLoading.preview";
      input: {
        pageLoading?: PageLoading;
        resource: ResourceType | "document";
        url: string;
        site?: string;
      };
    }
  | { type: "session.overrides"; sessionId: string; input: OverrideRequest }
  | {
      type: "session.files";
      sessionId: string;
      pageId?: string;
      find?: string;
      limit?: number;
      timeoutMs?: number;
    }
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
  | { type: "account.list"; profileId: string }
  | {
      type: "account.find";
      input: { query: string } | { platform: string; username?: string; email?: string };
    }
  | {
      type: "account.save";
      profileId: string;
      input: {
        id?: string;
        expectedRevision?: number;
        platform: string;
        username?: string;
        email?: string;
      };
    }
  | { type: "account.remove"; profileId: string; input: { id: string; expectedRevision: number } }
  | { type: "profile.create"; input: ProfileInput }
  | {
      type: "profile.update";
      profileId: string;
      input: Partial<ProfileInput>;
      expectedProfile?: ExpectedProfile;
    }
  | { type: "profile.duplicate" | "profile.delete" | "profile.cloneWarm"; profileId: string }
  | {
      type: "session.start";
      capture?: import("./capture.types").CapturePolicy;
      expectedProfile?: ExpectedProfile;
      pageLoading?: PageLoading;
      preset?: "minimal-ssr" | "direct-static";
      consoleCapture?: boolean;
      dialogs?: DialogPolicy;
      profileId: string;
      allowedOrigins?: string[];
      display?: DisplayMode;
      inputMode?: InputMode;
    }
  | {
      type: "session.quick";
      preset?: "minimal-ssr" | "direct-static";
      capture?: import("./capture.types").CapturePolicy;
      pageLoading?: PageLoading;
      consoleCapture?: boolean;
      dialogs?: DialogPolicy;
      allowedOrigins?: string[];
      url?: string;
      engine?: EngineKind;
      display?: DisplayMode;
      inputMode?: InputMode;
    }
  | { type: "session.capture.stats"; sessionId: string }
  | { type: "session.capture.export"; sessionId: string; requestId: string }
  | { type: "capture.replay"; artifactId: string; input?: import("./capture.types").CaptureLookup }
  | { type: "capture.lookup"; artifactId: string; input: import("./capture.types").CaptureLookup }
  | { type: "session.takeover"; sessionId: string }
  | { type: "session.screenshot"; sessionId: string; image?: boolean }
  | { type: "session.show"; sessionId: string }
  | { type: "session.reopen"; sessionId: string; display: "window" | "background" }
  | { type: "session.restart"; sessionId: string; lease?: Lease; waitMs?: number }
  | { type: "session.stop" | "session.release"; sessionId: string }
  | { type: "session.stopIdle"; input?: { includeAttention?: boolean; idleMinutes?: number } }
  | { type: "session.acquire"; sessionId: string; owner: string; inputMode?: InputMode }
  | { type: "session.pacing"; sessionId: string; inputMode: InputMode }
  | { type: "session.attention"; sessionId: string; reason: string }
  | ({ type: "session.observe"; sessionId: string; pageId?: string } & ObserveOptions)
  | { type: "session.resume"; sessionId: string; to?: "human" | "agent"; note?: string }
  | { type: "session.recover"; sessionId: string; requestId: string }
  | {
      type: "session.dialog";
      sessionId: string;
      dialogId: string;
      accept: boolean;
      promptText?: string;
    }
  | { type: "session.downloads"; sessionId: string }
  | {
      type: "session.pick";
      sessionId: string;
      pageId?: string;
      point?: PickPoint;
      ref?: string;
      within?: import("./wave4.types").TaskLocator;
      revision?: number;
      allowedOrigins?: string[];
      requestId?: string;
    }
  | {
      type: "session.evaluate";
      sessionId: string;
      pageId?: string;
      frame?: string[];
      expression: string;
      world?: EvaluationWorld;
      timeoutMs?: number;
      requestId: string;
      lease?: Lease;
    }
  | {
      type: "session.console" | "session.network";
      sessionId: string;
      pageId?: string;
      cursor?: string;
      limit?: number;
    }
  | { type: "session.attach"; sessionId: string; requestId: string }
  | { type: "session.detach"; sessionId: string }
  | { type: "profile.open"; profileId: string; url: string; requestId: string; lease?: Lease }
  | { type: "attention.list"; cursor?: string; limit?: number }
  | {
      type: "outcome.reconcile";
      kind: "operation" | "proposal" | "run";
      id: string;
      outcome: ReconciliationOutcome;
      reason: string;
      expectedRevision: number;
      requestId: string;
    }
  | {
      type: "outcome.reconcile";
      kind: "evaluations";
      sessionId: string;
      members: EvaluationMember[];
      outcome: ReconciliationOutcome;
      reason: string;
      requestId: string;
    }
  | {
      type: "session.act";
      sessionId: string;
      expectedTarget?: ExpectedTarget;
      action: BrowserAction;
      requestId?: string;
    }
  | {
      type: "session.batch";
      sessionId: string;
      input: {
        actions: BrowserAction[];
        observe?: ObserveOptions & { pageId?: string };
      };
      requestId?: string;
    }
  | {
      type: "session.rows";
      sessionId: string;
      input: { selector: string; limit?: number; offset?: number };
      expectedTarget?: ExpectedTarget;
    }
  | {
      type: "session.extract";
      sessionId: string;
      input: ExtractInput;
      expectedTarget?: ExpectedTarget;
    }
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
        sessionLimitVersion?: number;
        downloadMaxBytes?: number;
        defaultEngine?: EngineKind;
        defaultInteraction?: "instant" | "natural";
        defaultHardwareMode?: HardwareMode;
        defaultBehaviorMode?: BehaviorMode;
        defaultMatchProxyTimezone?: boolean;
        defaultMatchProxyLocale?: boolean;
        enableAllEnhancedDefaults?: boolean;
        idleTimeoutMinutes?: number;
        inputRules?: InputRule[];
        // Rejects the update with settings_conflict if the saved rules changed.
        expectedInputRules?: InputRule[];
        echoUrl?: string | null;
        echoIpField?: string | null;
        echoCountryField?: string | null;
        echoTimezoneField?: string | null;
        gpuBridge?: (import("./types.js").GPUBridgeConfig & { token?: string }) | null;
      };
    }
  | { type: "proxy.list"; cursor?: string; limit?: number }
  | { type: "proxy.check" | "proxy.delete"; proxyId: string }
  | {
      type: "proxy.rotate";
      proxyId: string;
      input?: { method?: "GET" | "POST" };
      requestId: string;
    }
  | { type: "proxy.create"; input: ProxyInput; requestId: string }
  | { type: "proxy.update"; proxyId: string; input: ProxyInput }
  | {
      type: "proxy.paste";
      input: { lines: string[]; duplicates?: "skip" | "create" };
      requestId: string;
    }
  | {
      type: "proxy.acceptCountry";
      proxyId: string;
      input: { revision: number; country: string };
    }
  | { type: "group.create"; input: GroupInput }
  | { type: "group.update"; groupId: string; input: GroupInput }
  | { type: "group.delete"; groupId: string }
  | { type: "profile.bulk"; input: BulkInput; requestId: string }
  | { type: "bulk.get"; operationId: string }
  | { type: "template.create"; input: TemplateInput }
  | { type: "template.update"; templateId: string; input: TemplateInput }
  | { type: "template.delete"; templateId: string }
  | {
      type: "template.instantiate";
      templateId: string;
      input: { count: number };
      requestId: string;
    }
  | { type: "profile.trash" | "profile.restore"; profileId: string }
  | { type: "profile.cleanupPlan"; profileId: string }
  | { type: "profile.purge"; profileId: string; requestId: string }
  | { type: "task.delete"; taskId: string }
  | { type: "run.delete" | "run.unaccept"; runId: string }
  | { type: "checkpoint.delete"; checkpointId: string }
  | { type: "artifact.delete"; artifactId: string }
  | { type: "cookie.export"; profileId: string; format: "json" | "netscape" | "storageState" }
  | {
      type: "cookie.import";
      profileId: string;
      input: {
        format: "json" | "netscape" | "storageState";
        mode: "merge" | "replace";
        fileId: string;
      };
      requestId: string;
    }
  | { type: "extension.list" | "sync.list" | "schedule.list" | "device.list" | "device.discover" }
  | { type: "extension.import"; input: { path: string; id?: string }; requestId: string }
  | {
      type: "extension.pin";
      profileId: string;
      input: { pins: import("./types.js").ExtensionPin[] };
      requestId: string;
    }
  | { type: "extension.delete"; id: string; input: { version: string } }
  | { type: "sync.create"; input: Record<string, unknown>; requestId: string }
  | { type: "sync.pause" | "sync.resume" | "sync.delete" | "schedule.delete"; id: string }
  | { type: "sync.dispatch"; id: string; input: Record<string, unknown>; requestId: string }
  | { type: "warmup.recipe"; input: Record<string, unknown> }
  | { type: "schedule.save"; input: Record<string, unknown>; requestId: string }
  | { type: "schedule.setEnabled"; id: string; enabled: boolean; requestId: string }
  | { type: "schedule.triggerNow"; id: string; requestId: string }
  | { type: "device.bind"; input: { deviceId: string; profileId: string }; requestId: string }
  | { type: "device.unbind"; input: { deviceId: string }; requestId: string }
  | {
      type: "profile.importCsv";
      input: { fileId: string; duplicates?: "reuse" | "create" | "error" };
      requestId: string;
    }
  | { type: "profile.identity"; profileId: string }
  | { type: "retention.update"; input: RetentionSettings }
  | { type: "retention.preview" }
  | { type: "retention.prune"; previewId: string; requestId: string }
) & { omitState?: boolean };
