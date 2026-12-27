import { useEffect, useState } from "react";
import { Mic, AudioLines } from "lucide-react";
import { shortcutExamples } from "./voice-shortcuts";
import { useStatusVoice } from "./voice-feedback";
import { requestJson } from "./request";
import { voiceLanguages, voiceLanguage, quickTranslation } from "./voice-language";
import type { SpeechLanguage, SpeechProvider } from "./voice-capture";
import { browserSpeechSupported, localCaptureSupported } from "./voice-capture";

type VoiceOptions = {
  provider: SpeechProvider;
  language: SpeechLanguage;
  translate: boolean;
  announce: boolean;
  rate: "normal" | "economy";
};
const key = "aperture.windows.preferences.v1";
function preferences(): VoiceOptions {
  const defaults: VoiceOptions = {
    provider: "local",
    language: "en",
    translate: false,
    announce: false,
    rate: "normal",
  };
  try {
    const value = JSON.parse(localStorage.getItem(key) ?? "{}");
    return {
      provider: value.provider === "browser" ? "browser" : "local",
      language: voiceLanguage(value.language) ?? "en",
      translate: value.translate === true,
      announce: value.announce === true,
      rate: value.rate === "economy" ? "economy" : "normal",
    };
  } catch {
    return defaults;
  }
}
type VoiceService = {
  largeModel?: boolean;
  largeUnavailable?: boolean;
  available: boolean;
  reason?: string;
  languages?: string[];
  planner?: { available: boolean; hosted?: boolean; model?: string; reason?: string };
};
export function useVoiceOptions() {
  const [options, setOptions] = useState(preferences);
  const [saveError, setError] = useState(false);
  const [service, setService] = useState<VoiceService | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    void requestJson<VoiceService>(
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
  const voice = useStatusVoice(options.language);
  const local = !!service?.available && localCaptureSupported();
  const browser = browserSpeechSupported();
  const supported =
    !service?.languages || service.languages.includes(options.language.split("-")[0]);
  return { options, update, service, local, browser, supported, saveError, voice };
}
export type VoiceConfiguration = ReturnType<typeof useVoiceOptions>;
// The assistant always receives the original language. Use the same
// decision for the microphone, the controls and the outgoing request.
export function speechMode(config: VoiceConfiguration, assistant: boolean) {
  const { options, service, local, supported, browser } = config;
  const additional = options.provider === "local" && quickTranslation(options.language);
  const translate = additional && options.translate && !assistant;
  const missingLarge = additional && !translate && !!service?.largeUnavailable;
  const large = additional && !translate && !!service?.largeModel;
  const available = options.provider === "local" ? local && supported && !missingLarge : browser;
  return { translate, large, missingLarge, available };
}
export function VoiceFields({
  config,
  compact = false,
  assistant = false,
}: {
  assistant?: boolean;
  config: VoiceConfiguration;
  compact?: boolean;
}) {
  const { options, update, local, browser, service, supported, saveError } = config;
  const mode = speechMode(config, assistant);
  const [tag, setTag] = useState("");
  const example = shortcutExamples(options.language)?.allArticles;
  const code = voiceLanguage(tag);
  const named = voiceLanguages.some(([id]) => id === options.language);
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
            {voiceLanguages.map(([id, label]) => (
              <option key={id} value={id}>
                {id === "auto" && options.provider === "browser" ? "Browser default" : label}
              </option>
            ))}
            {!named && <option value={options.language}>{options.language}</option>}
          </select>
        </label>
      </div>
      {example && (
        <p className="field-help">
          Try saying “<bdi>{example}</bdi>”.
        </p>
      )}
      <details>
        <summary>Other languages and regions</summary>
        <div className="button-row">
          <label className="field">
            Language code
            <input
              type="text"
              maxLength={16}
              value={tag}
              onChange={(event) => setTag(event.target.value)}
              autoComplete="off"
              spellCheck={false}
              placeholder="es-MX or fr-CA"
            />
          </label>
          <button
            type="button"
            className="button secondary small"
            disabled={!code}
            onClick={() => {
              if (code) update({ language: code });
            }}
          >
            Use code
          </button>
        </div>
        <p className="field-help">
          Local speech uses the base language. Browser speech keeps the region. Availability depends
          on the recognizer and model.
        </p>
      </details>
      {options.provider === "local" && !supported && (
        <p className="inline-error" role="alert">
          The local recognizer does not offer this language. Choose another code or use browser
          speech.
        </p>
      )}
      {mode.large && (
        <p className="field-help">
          The larger local model is active for this language. Transcription can take longer.
        </p>
      )}
      {mode.missingLarge && (
        <p className="inline-error" role="alert">
          The additional language model is unavailable. Check its setup or select browser speech.
        </p>
      )}
      {options.provider === "local" && quickTranslation(options.language) && (
        <label className="checkbox-field align-start">
          <input
            type="checkbox"
            checked={mode.translate}
            disabled={assistant}
            onChange={(e) => update({ translate: e.target.checked })}
          />
          <span>
            Translate local speech to English
            <small>
              {assistant
                ? "Assistant uses the original language. Turn off Assistant to translate quick commands."
                : "Translation can change names, addresses and the meaning of a command."}
            </small>
          </span>
        </label>
      )}
      {options.provider === "local" ? (
        <p className="field-help" role="status">
          {!service
            ? "Checking local speech…"
            : mode.missingLarge
              ? "Choose an available speech model before recording."
              : local
                ? "Local speech is configured. Audio goes to the local recognizer. Languages beyond English require a multilingual model."
                : (service.reason?.startsWith("Local speech recognition is not configured")
                    ? "Local speech is not installed. See setup below or choose browser speech."
                    : service.reason) ||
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
      <label className="checkbox-field align-start">
        <input
          type="checkbox"
          checked={options.announce}
          disabled={!config.voice && !options.announce}
          onChange={(e) => update({ announce: e.target.checked })}
        />
        <span>
          Speak status on this device
          <small>
            {config.voice
              ? "Short notifications only · " +
                config.voice.name +
                " (" +
                config.voice.lang +
                "). Site content and names stay silent."
              : "No matching on-device voice is available. Status is shown as text."}
          </small>
        </span>
      </label>
      {!compact && (
        <div className="planner-info">
          <h4>Planning assistant</h4>
          <p className="field-help">
            {service?.planner?.available
              ? "Configured · " +
                service.planner.model +
                ". Choose Assistant to review a plan from a natural-language request. Quick commands stay available."
              : (service?.planner?.reason ?? "The planning service has not been configured.")}
          </p>
          {service?.planner?.available ? (
            <p className="field-help">
              The planner receives your request, language and window numbers. Sharing selected
              control names requires an extra review.{" "}
              {service.planner.hosted
                ? "This hosted provider receives data outside your computer. Review each request before sending."
                : "A local server can forward requests to another provider."}
            </p>
          ) : (
            <details>
              <summary>Set up the assistant</summary>
              <p className="field-help voice-instructions">
                From a source checkout on macOS or Linux, run <code>npm run setup:assistant</code>{" "}
                and <code>npm run start:assistant</code>. This optional setup installs a local
                model. For your own server, configure <code>APERTURE_VOICE_PLANNER_URL</code> and{" "}
                <code>APERTURE_VOICE_PLANNER_MODEL</code> before startup.
              </p>
            </details>
          )}
        </div>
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
export function VoiceSettings({ onOpenWindows }: { onOpenWindows: () => void }) {
  const config = useVoiceOptions();
  return (
    <section className="settings-section">
      <div className="settings-description">
        <h3 id="settings-voice" className="section-jump-target" tabIndex={-1}>
          <Mic size={16} /> Windows and voice
        </h3>
        <p>
          Speak or type a command for one browser or a group. Your microphone stays off until you
          start recording.
        </p>
        <button type="button" className="button secondary small voice-open" onClick={onOpenWindows}>
          Open Windows
        </button>
      </div>
      <div className="settings-controls">
        <VoiceFields config={config} />
      </div>
    </section>
  );
}
