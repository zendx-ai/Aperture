const labels: Record<string, string> = {
  "persistent-profile": "Persistent profile",
  "native-host-identity": "Host identity",
  "seeded-identity": "Seeded identity",
  "linux-worker": "Linux worker",
  "software-webgl": "Software WebGL",
  "canvas-spoofing-disabled": "Canvas spoofing disabled",
  "canvas-text-variation": "Canvas text variation",
  "native-webgl": "Native WebGL",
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
