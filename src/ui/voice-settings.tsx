import { useEffect, useState } from "react";
import { Mic, AudioLines } from "lucide-react";
import { requestJson } from "./request";
import type { SpeechLanguage, SpeechProvider } from "./voice-capture";
import { browserSpeechSupported, localCaptureSupported } from "./voice-capture";

type VoiceOptions = {
  provider: SpeechProvider;
  language: SpeechLanguage;
  rate: "normal" | "economy";
};
const key = "aperture.windows.preferences.v1";
function preferences(): VoiceOptions {
  const defaults: VoiceOptions = { provider: "local", language: "en", rate: "normal" };
  try {
    const value = JSON.parse(localStorage.getItem(key) ?? "{}");
    return {
      provider: value.provider === "browser" ? "browser" : "local",
      language: value.language === "zh" ? "zh" : "en",
      rate: value.rate === "economy" ? "economy" : "normal",
    };
  } catch {
    return defaults;
  }
}
export function useVoiceOptions() {
  const [options, setOptions] = useState(preferences);
  const [saveError, setError] = useState(false);
  const [service, setService] = useState<{ available: boolean; reason?: string } | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    void requestJson<{ available: boolean; reason?: string }>(
      "/api/voice",
      { signal: controller.signal },
      { kind: "read", timeoutMs: 5000 },
    )
      .then(setService)
      .catch(() => {
        if (!controller.signal.aborted)
          setService({
            available: false,
            reason: "Could not check local speech. Reconnect and try again.",
          });
      });
    return () => controller.abort();
  }, []);
  function update(next: Partial<VoiceOptions>) {
    const value = { ...options, ...next };
    setOptions(value);
    try {
      localStorage.setItem(key, JSON.stringify(value));
      setError(false);
    } catch {
      setError(true);
    }
  }
  const local = !!service?.available && localCaptureSupported();
  const browser = browserSpeechSupported();
  const available = options.provider === "local" ? local : browser;
  return { options, update, service, local, browser, available, saveError };
}
export type VoiceConfiguration = ReturnType<typeof useVoiceOptions>;
export function VoiceFields({ config }: { config: VoiceConfiguration }) {
  const { options, update, local, browser, service, saveError } = config;
  return (
    <>
      <div className="form-grid">
        <label className="field">
          Speech recognition
          <select
            value={options.provider}
            onChange={(e) => update({ provider: e.target.value as SpeechProvider })}
          >
            <option value="local">Local · whisper.cpp</option>
            <option value="browser">Browser speech</option>
          </select>
        </label>
        <label className="field">
          Command language
          <select
            value={options.language}
            onChange={(e) => update({ language: e.target.value as SpeechLanguage })}
          >
            <option value="en">English</option>
            <option value="zh">中文 · Mandarin</option>
          </select>
        </label>
      </div>
      {options.provider === "local" ? (
        <p className="field-help" role="status">
          {!service
            ? "Checking local speech…"
            : local
              ? "Local speech is configured. Audio goes to the local recognizer. Use a multilingual model for Mandarin."
              : service.reason ||
                "Microphone capture is unavailable here. Open the local interface in a supported browser or type commands."}
        </p>
      ) : (
        <p className="field-help" role="status">
          {browser
            ? "Your browser may send microphone audio to its speech provider. Aperture asks before the first recording in this view."
            : "Browser speech is unavailable here. Choose local speech or type commands."}
        </p>
      )}
      {options.provider === "local" && (
        <details>
          <summary>
            <AudioLines size={15} /> Set up local speech
          </summary>
          <p className="field-help voice-instructions">
            From a source checkout on macOS or Linux, run <code>npm run setup:voice</code>, then{" "}
            <code>npm run start:voice</code>. For a custom install, set{" "}
            <code>APERTURE_VOICE_MODEL</code> to the model’s absolute path. If{" "}
            <code>whisper-cli</code> is outside PATH, set <code>APERTURE_WHISPER_CLI</code> to its
            absolute path. Restart Aperture to apply.
          </p>
        </details>
      )}
      <label className="field">
        Window refresh
        <select
          value={options.rate}
          onChange={(e) => update({ rate: e.target.value === "economy" ? "economy" : "normal" })}
        >
          <option value="normal">Balanced · prioritize the selected window</option>
          <option value="economy">Economy · refresh less often</option>
        </select>
      </label>
      <p className="field-help">
        {saveError
          ? "Preferences are temporary because this interface cannot save locally."
          : "Saved immediately in this browser for this workspace address."}{" "}
        No audio or command history is saved here.
      </p>
    </>
  );
}
export function VoiceSettings() {
  const config = useVoiceOptions();
  return (
    <section className="settings-section">
      <div className="settings-description">
        <h3 id="settings-voice" className="section-jump-target" tabIndex={-1}>
          <Mic size={16} /> Windows and voice
        </h3>
        <p>
          Use Windows to direct one browser or several. The microphone stays off until you start a
          command. You can always type instead.
        </p>
      </div>
      <div className="settings-controls">
        <VoiceFields config={config} />
      </div>
    </section>
  );
}
