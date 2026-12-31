import type { DisplayMode, EngineKind, EngineStatus } from "../shared/types.ts";

const labels: Record<string, string> = {
  "persistent-profile": "Persistent profile",
  "native-host-identity": "Host identity",
  "seeded-identity": "Seeded identity",
  "linux-worker": "Linux worker",
  "software-webgl": "Software WebGL",
  "canvas-spoofing-disabled": "Canvas spoofing disabled",
  "native-webgl": "Native WebGL",
  "engine-native-persona": "Engine-native persona",
  "draw-time-canvas-invariant": "Draw-time Canvas invariant",
  "input-coalescing": "Input coalescing",
  "real-mobile-device": "Real mobile device",
  "adb-cdp": "ADB & CDP control",
  "native-touch": "Native touch input",
  proxy: "Proxy connection",
  locale: "Language and locale",
  timezone: "Timezone",
  screenshots: "Screenshots",
  recording: "Screen recording",
};

const qualifications: Record<string, string> = {
  maintained: "Maintained",
  "testing-only": "Testing only",
  legacy: "Legacy",
  unqualified: "Unqualified",
  experimental: "Experimental",
  "experimental-no-sandbox": "Experimental, no sandbox",
};

export function capabilityLabel(capability: string) {
  return labels[capability] ?? "Additional capability";
}

// An unknown qualification keeps its ID: hiding an engine's trust level is worse than a raw label.
export function qualificationName(qualification: string) {
  return qualifications[qualification] ?? qualification;
}

export function qualificationLabel(qualification: string) {
  return `Qualification: ${qualificationName(qualification)}`;
}

export function engineSupportsDisplay(
  engines: readonly EngineStatus[] | undefined,
  engineId: EngineKind | undefined,
  mode: DisplayMode,
): boolean {
  if (!engineId) return false;
  const spec = engines?.find((e) => e.id === engineId);
  if (spec) return spec.displayModes.includes(mode);
  if (mode === "headless" || mode === "background") {
    return engineId !== "fingerprint" && engineId !== "android-device";
  }
  return true;
}

export function engineSupportsSameClassHardware(
  engines: readonly EngineStatus[] | undefined,
  engineId: EngineKind,
): boolean {
  const spec = engines?.find((e) => e.id === engineId);
  if (spec)
    return (
      !spec.capabilities.includes("linux-worker") &&
      !spec.capabilities.includes("real-mobile-device")
    );
  return engineId !== "fingerprint" && engineId !== "android-device";
}
