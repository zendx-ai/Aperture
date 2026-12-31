import assert from "node:assert/strict";
import { test } from "node:test";
import type { EngineStatus, Profile, Proxy } from "../shared/types.ts";
import {
  buildProfileSubmission,
  formatProxyServer,
  resetProxySources,
  type ProfileDraftState,
} from "./profile-draft.ts";

const engines: EngineStatus[] = [
  {
    id: "chromium",
    name: "Chromium",
    available: true,
    version: "150",
    description: "",
    displayModes: ["window", "background", "headless"],
    capabilities: ["same-class-hardware"],
  },
  {
    id: "fingerprint",
    name: "Fingerprint Worker",
    available: true,
    version: "1",
    description: "",
    displayModes: ["window"],
    capabilities: ["linux-worker"],
  },
];

const proxy: Proxy = {
  id: "px-1",
  scheme: "http",
  host: "203.0.113.10",
  port: 8080,
  name: "Primary",
  hasUsername: true,
  hasPassword: true,
  changeIpUrlSet: false,
  tags: [],
  revision: 3,
  lastCheck: null,
  acceptedProxyCountry: null,
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
};

function baseDraft(overrides: Partial<ProfileDraftState> = {}): ProfileDraftState {
  return {
    name: "Research Profile",
    notes: "",
    tags: "ops, main, ops",
    groupId: "",
    engine: "chromium",
    locale: "en-US",
    timezone: "UTC",
    localeSource: "manual",
    timezoneSource: "manual",
    width: 1440,
    height: 900,
    seed: 1234,
    interaction: "instant",
    behaviorMode: "standard",
    hardwareMode: "same-class",
    persona: undefined,
    confirmIdentityChange: false,
    startUrl: "about:blank",
    allowUnattendedWrites: false,
    proxyEnabled: false,
    selectedProxyId: "__new__",
    proxyServer: "",
    proxyServerChanged: false,
    proxyCredentials: "clear",
    proxyUsername: "",
    proxyPassword: "",
    proxyConfigChanged: false,
    proxyRequired: false,
    strictProxy: false,
    requireExitIp: false,
    expectedProxyIp: "",
    matchProxyTimezone: false,
    matchProxyLocale: false,
    geoMode: "auto",
    geoLat: "",
    geoLon: "",
    geoAcc: "100",
    ...overrides,
  };
}

const cleanLoadingStub = (
  input: Parameters<typeof buildProfileSubmission>[1]["cleanLoading"] extends (
    x: infer T,
  ) => unknown
    ? T
    : never,
) => input;

test("formatProxyServer formats IPv4, IPv6, and undefined", () => {
  assert.equal(formatProxyServer(proxy), "http://203.0.113.10:8080");
  assert.equal(formatProxyServer({ ...proxy, host: "2001:db8::1" }), "http://[2001:db8::1]:8080");
  assert.equal(formatProxyServer(undefined), "");
});

test("buildProfileSubmission clamps hardwareMode and deduplicates tags", () => {
  const res = buildProfileSubmission(baseDraft({ engine: "fingerprint" }), {
    profile: null,
    engineOptions: engines,
    availableProxies: [proxy],
    addingGroup: false,
    creationBlocked: false,
    unavailableNotice: "unavailable",
    proxyChanged: false,
    proxyUnresolved: false,
    staleSuggestion: false,
    cleanLoading: cleanLoadingStub,
  });
  assert.equal(res.ok, true);
  if (!res.ok) return;
  assert.equal(res.input.hardwareMode, "native");
  assert.deepEqual(res.input.tags, ["ops", "main"]);
  assert.equal(res.input.persona, null);
});

test("buildProfileSubmission targets ip field when fixed exit IP is missing", () => {
  const res = buildProfileSubmission(
    baseDraft({
      proxyEnabled: true,
      selectedProxyId: proxy.id,
      proxyServer: formatProxyServer(proxy),
      proxyCredentials: "keep",
      requireExitIp: true,
      expectedProxyIp: "",
    }),
    {
      profile: null,
      engineOptions: engines,
      availableProxies: [proxy],
      activeProxy: proxy,
      connection: proxy,
      addingGroup: false,
      creationBlocked: false,
      unavailableNotice: "unavailable",
      proxyChanged: false,
      proxyUnresolved: false,
      staleSuggestion: false,
      cleanLoading: cleanLoadingStub,
    },
  );
  assert.deepEqual(res, {
    ok: false,
    field: "ip",
    message: "Enter the fixed exit IP assigned by your provider.",
  });
});

test("buildProfileSubmission encodes replacement proxy credentials and rejects invalid geolocation", () => {
  const replaced = buildProfileSubmission(
    baseDraft({
      proxyEnabled: true,
      selectedProxyId: proxy.id,
      proxyServer: "socks5://proxy.example:1080",
      proxyServerChanged: true,
      proxyConfigChanged: true,
      proxyCredentials: "replace",
      proxyUsername: "user@one",
      proxyPassword: "p:w",
    }),
    {
      profile: null,
      engineOptions: engines,
      availableProxies: [proxy],
      activeProxy: proxy,
      connection: proxy,
      addingGroup: false,
      creationBlocked: false,
      unavailableNotice: "unavailable",
      proxyChanged: false,
      proxyUnresolved: false,
      staleSuggestion: false,
      cleanLoading: cleanLoadingStub,
    },
  );
  assert.equal(replaced.ok, true);
  if (replaced.ok) {
    assert.equal(replaced.input.proxyLine, "socks5://user%40one:p%3Aw@proxy.example:1080");
  }

  const badGeo = buildProfileSubmission(
    baseDraft({ geoMode: "manual", geoLat: "99", geoLon: "10" }),
    {
      profile: null,
      engineOptions: engines,
      availableProxies: [],
      addingGroup: false,
      creationBlocked: false,
      unavailableNotice: "unavailable",
      proxyChanged: false,
      proxyUnresolved: false,
      staleSuggestion: false,
      cleanLoading: cleanLoadingStub,
    },
  );
  assert.equal(badGeo.ok, false);
});

test("buildProfileSubmission builds expectedProfile guard and resets proxy sources", () => {
  const existing = {
    id: "prof-1",
    name: "Saved",
    notes: "",
    tags: [],
    color: "#000",
    engine: "chromium",
    locale: "en-US",
    timezone: "UTC",
    viewport: { width: 1440, height: 900 },
    seed: 1,
    interaction: "instant",
    proxyId: proxy.id,
    groupId: null,
    trashedAt: null,
    purging: false,
    strictProxy: false,
    startUrl: "about:blank",
    allowUnattendedWrites: false,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-02T00:00:00Z",
    lastUsedAt: null,
  } as Profile;

  const res = buildProfileSubmission(
    baseDraft({
      proxyEnabled: true,
      selectedProxyId: proxy.id,
      proxyServer: formatProxyServer(proxy),
      proxyCredentials: "keep",
      loadingDraft: { images: "block" },
    }),
    {
      profile: existing,
      engineOptions: engines,
      availableProxies: [proxy],
      activeProxy: proxy,
      connection: proxy,
      addingGroup: false,
      creationBlocked: false,
      unavailableNotice: "unavailable",
      proxyChanged: false,
      proxyUnresolved: false,
      staleSuggestion: false,
      cleanLoading: cleanLoadingStub,
    },
  );
  assert.equal(res.ok, true);
  if (!res.ok) return;
  assert.deepEqual(res.expected, {
    id: "prof-1",
    updatedAt: "2026-01-02T00:00:00Z",
    proxyId: "px-1",
    proxyRevision: 3,
  });
  assert.deepEqual(resetProxySources("proxy", "manual"), {
    localeSource: "unknown",
    timezoneSource: "manual",
  });
});
