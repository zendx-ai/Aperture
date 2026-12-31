import type { ExpectedProfile } from "../shared/commands.ts";
import type { PageLoading } from "../shared/loading.types.ts";
import type {
  BehaviorMode,
  EngineKind,
  EngineStatus,
  GeolocationPolicy,
  HardwareMode,
  IdentityProvenance,
  InteractionMode,
  PersonaPolicy,
  Profile,
  ProfileInput,
  Proxy,
} from "../shared/types.ts";
import { engineSupportsSameClassHardware } from "./engine-capabilities.ts";

export type ProxyCredentials = "keep" | "replace" | "clear";

export function formatProxyServer(proxy: Proxy | undefined): string {
  if (!proxy) return "";
  const host =
    proxy.host.includes(":") && !proxy.host.startsWith("[") ? `[${proxy.host}]` : proxy.host;
  return `${proxy.scheme}://${host}:${proxy.port}`;
}

export interface ProfileDraftState {
  name: string;
  notes: string;
  tags: string;
  groupId: string;
  engine: EngineKind;
  locale: string;
  timezone: string;
  localeSource: "proxy" | "manual" | "unknown";
  timezoneSource: "proxy" | "manual" | "unknown";
  width: number;
  height: number;
  seed: number;
  interaction: InteractionMode;
  behaviorMode: BehaviorMode;
  hardwareMode: HardwareMode;
  persona: PersonaPolicy | undefined;
  confirmIdentityChange: boolean;
  startUrl: string;
  allowUnattendedWrites: boolean;
  proxyEnabled: boolean;
  selectedProxyId: string;
  proxyServer: string;
  proxyServerChanged: boolean;
  proxyCredentials: ProxyCredentials;
  proxyUsername: string;
  proxyPassword: string;
  proxyConfigChanged: boolean;
  proxyRequired: boolean;
  strictProxy: boolean;
  requireExitIp: boolean;
  expectedProxyIp: string;
  matchProxyTimezone: boolean;
  matchProxyLocale: boolean;
  geoMode: "auto" | "deny" | "manual";
  geoLat: string;
  geoLon: string;
  geoAcc: string;
  loadingDraft?: PageLoading;
}

export interface ProfileSubmissionContext {
  profile: Profile | null;
  engineOptions: EngineStatus[];
  availableProxies: Proxy[];
  activeProxy?: Proxy;
  connection?: Proxy;
  appliedFrom?: Proxy;
  addingGroup: boolean;
  creationBlocked: boolean;
  unavailableNotice: string;
  proxyChanged: boolean;
  proxyUnresolved: boolean;
  staleSuggestion: boolean;
  cleanLoading: (input: PageLoading) => PageLoading | null;
}

export type ProfileSubmissionResult =
  | { ok: true; input: ProfileInput; expected?: ExpectedProfile }
  | { ok: false; field?: "ip"; message: string };

export function resetProxySources(
  localeSource: "proxy" | "manual" | "unknown",
  timezoneSource: "proxy" | "manual" | "unknown",
): {
  localeSource: "proxy" | "manual" | "unknown";
  timezoneSource: "proxy" | "manual" | "unknown";
} {
  return {
    localeSource: localeSource === "proxy" ? "unknown" : localeSource,
    timezoneSource: timezoneSource === "proxy" ? "unknown" : timezoneSource,
  };
}

export function buildProfileSubmission(
  draft: ProfileDraftState,
  ctx: ProfileSubmissionContext,
): ProfileSubmissionResult {
  if (ctx.addingGroup) {
    return { ok: false, message: "" };
  }
  if (ctx.creationBlocked) {
    return { ok: false, message: ctx.unavailableNotice };
  }
  if (!draft.name.trim()) {
    return { ok: false, message: "Give this profile a name." };
  }
  if (!draft.locale.trim() || !draft.timezone.trim()) {
    return { ok: false, message: "Set a locale and timezone for this profile." };
  }
  if (ctx.proxyChanged || ctx.staleSuggestion) {
    return { ok: false, message: "" };
  }
  if (ctx.proxyUnresolved) {
    return { ok: false, message: "Wait for the saved proxy to load, or choose another proxy." };
  }
  if (draft.requireExitIp && !draft.proxyEnabled) {
    return {
      ok: false,
      message: "Keep the proxy enabled or turn off the fixed exit IP requirement first.",
    };
  }
  if (draft.requireExitIp && !draft.expectedProxyIp.trim()) {
    return {
      ok: false,
      field: "ip",
      message: "Enter the fixed exit IP assigned by your provider.",
    };
  }
  if (draft.proxyEnabled && !draft.proxyServer.trim()) {
    return { ok: false, message: "Enter the proxy server, or turn the proxy off." };
  }
  if (draft.proxyEnabled && draft.proxyServerChanged && draft.proxyCredentials === "keep") {
    return {
      ok: false,
      message: "Choose replacement credentials or no credentials for the new proxy server.",
    };
  }
  if (
    draft.proxyEnabled &&
    draft.proxyCredentials === "replace" &&
    (!draft.proxyUsername.trim() || !draft.proxyPassword)
  ) {
    return { ok: false, message: "Enter both a proxy username and password." };
  }

  let geolocation: GeolocationPolicy | null = null;
  if (draft.geoMode === "manual") {
    const latitude = Number(draft.geoLat);
    const longitude = Number(draft.geoLon);
    const accuracy = draft.geoAcc.trim() ? Number(draft.geoAcc) : undefined;
    if (
      !Number.isFinite(latitude) ||
      !Number.isFinite(longitude) ||
      latitude < -90 ||
      latitude > 90 ||
      longitude < -180 ||
      longitude > 180
    ) {
      return {
        ok: false,
        message: "Manual geolocation requires valid latitude and longitude.",
      };
    }
    if (
      accuracy !== undefined &&
      (!Number.isFinite(accuracy) || accuracy <= 0 || accuracy > 100000)
    ) {
      return {
        ok: false,
        message: "Geolocation accuracy must be between 1 and 100000 meters.",
      };
    }
    geolocation = {
      mode: "manual",
      latitude,
      longitude,
      ...(accuracy !== undefined ? { accuracy } : {}),
    };
  } else if (draft.geoMode === "deny") {
    geolocation = { mode: "deny" };
  } else if (ctx.profile?.geolocation) {
    geolocation = { mode: "auto" };
  }

  const usesSuggestion = draft.localeSource === "proxy" || draft.timezoneSource === "proxy";
  const identitySources: IdentityProvenance = {
    locale: draft.localeSource,
    timezone: draft.timezoneSource,
  };
  const input: ProfileInput = {
    name: draft.name.trim(),
    notes: draft.notes,
    tags: [
      ...new Set(
        draft.tags
          .split(",")
          .map((tag) => tag.trim())
          .filter(Boolean),
      ),
    ],
    engine: draft.engine,
    locale: draft.locale.trim(),
    timezone: draft.timezone.trim(),
    viewport: { width: draft.width, height: draft.height },
    seed: draft.seed,
    interaction: draft.interaction,
    hardwareMode: engineSupportsSameClassHardware(ctx.engineOptions, draft.engine)
      ? draft.hardwareMode
      : "native",
    behaviorMode: draft.behaviorMode,
    persona: draft.persona ?? null,
    confirmIdentityChange: draft.confirmIdentityChange || undefined,
    startUrl: draft.startUrl.trim() || "about:blank",
    allowUnattendedWrites: draft.allowUnattendedWrites,
    identitySources,
    proxyGuard: {
      assignedId: ctx.profile?.proxyId ?? undefined,
      expectedProxyIp: ctx.profile?.expectedProxyIp,
      selectedId: draft.proxyEnabled ? ctx.connection?.id : undefined,
      revision: draft.proxyEnabled ? ctx.connection?.revision : undefined,
      check:
        draft.proxyEnabled && usesSuggestion
          ? (ctx.appliedFrom?.lastCheck ?? undefined)
          : undefined,
    },
  };

  if (!ctx.profile || (ctx.profile.groupId ?? "") !== draft.groupId) {
    input.groupId = draft.groupId || null;
  }
  if (!draft.proxyEnabled) {
    if (draft.strictProxy) {
      return {
        ok: false,
        message: "Disable strict proxy country verification before removing the proxy.",
      };
    }
    if (draft.localeSource === "proxy") identitySources.locale = "unknown";
    if (draft.timezoneSource === "proxy") identitySources.timezone = "unknown";
  }
  if (!ctx.profile || draft.strictProxy !== ctx.profile.strictProxy) {
    input.strictProxy = draft.strictProxy;
  }
  if (!ctx.profile || draft.proxyRequired !== (ctx.profile.proxyPolicy === "required")) {
    input.proxyPolicy = draft.proxyRequired ? "required" : "optional";
  }
  const exitIp = draft.requireExitIp ? draft.expectedProxyIp.trim() : null;
  if (exitIp !== (ctx.profile?.expectedProxyIp ?? null)) {
    input.expectedProxyIp = exitIp;
  }
  if (draft.proxyEnabled) {
    if (!ctx.profile || draft.matchProxyTimezone !== Boolean(ctx.profile.matchProxyTimezone)) {
      input.matchProxyTimezone = draft.matchProxyTimezone;
    }
    if (!ctx.profile || draft.matchProxyLocale !== Boolean(ctx.profile.matchProxyLocale)) {
      input.matchProxyLocale = draft.matchProxyLocale;
    }
  } else if (ctx.profile?.matchProxyTimezone || ctx.profile?.matchProxyLocale) {
    input.matchProxyTimezone = false;
    input.matchProxyLocale = false;
  }
  if (geolocation !== null) {
    input.geolocation = geolocation;
  } else if (ctx.profile?.geolocation) {
    input.geolocation = null;
  }
  if (!draft.proxyEnabled) {
    if (ctx.profile?.proxyId) input.proxyId = null;
  } else if (draft.selectedProxyId !== "__new__" && ctx.activeProxy && !draft.proxyConfigChanged) {
    if (!ctx.profile || ctx.profile.proxyId !== draft.selectedProxyId) {
      input.proxyId = draft.selectedProxyId;
    }
  } else if (draft.proxyCredentials === "replace") {
    const rawServer = draft.proxyServer.trim();
    const schemeMatch = rawServer.match(/^([a-zA-Z][a-zA-Z0-9+.-]*:\/\/)(.*)$/);
    const creds = `${encodeURIComponent(draft.proxyUsername.trim())}:${encodeURIComponent(draft.proxyPassword)}@`;
    input.proxyLine = schemeMatch
      ? `${schemeMatch[1]}${creds}${schemeMatch[2]}`
      : `http://${creds}${rawServer}`;
  } else {
    input.proxyLine = draft.proxyServer.trim();
  }

  let expected: ExpectedProfile | undefined;
  if (draft.loadingDraft) {
    input.pageLoading = ctx.cleanLoading(draft.loadingDraft);
    if (ctx.profile) {
      const original = ctx.availableProxies.find((item) => item.id === ctx.profile!.proxyId);
      if (ctx.profile.proxyId && !original) {
        return { ok: false, message: "Load the saved connection before changing page loading." };
      }
      expected = {
        id: ctx.profile.id,
        updatedAt: ctx.profile.updatedAt,
        proxyId: ctx.profile.proxyId ?? undefined,
        proxyRevision: original?.revision,
      };
    }
  }

  return { ok: true, input, expected };
}
