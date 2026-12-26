import { useRef, useState } from "react";
import type { WorkspaceSettings } from "../shared/types";

export type SettingsField =
  | "maxSessions"
  | "defaultEngine"
  | "defaultInteraction"
  | "defaultHardwareMode"
  | "defaultBehaviorMode"
  | "defaultMatchProxyTimezone"
  | "defaultMatchProxyLocale"
  | "idleTimeoutMinutes"
  | "echoUrl"
  | "echoIpField"
  | "echoCountryField"
  | "echoTimezoneField";
type DirtySettings = Partial<Record<SettingsField, number>>;

// Keep unsaved defaults in memory across page changes, without mounting the settings page in the background.
export function useSettingsDraft() {
  const [draft, setDraft] = useState<Partial<WorkspaceSettings>>({});
  // An edit during a pending save stays dirty even if it restores the submitted value.
  const edits = useRef<DirtySettings>({});
  return { draft, setDraft, edits };
}
