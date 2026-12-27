// Freefall's named language set, plus locally installed recognition codes.
// Regional tags are preserved until the request reaches the recognizer.
export const voiceLanguages = [
  ["auto", "Detect automatically", ""],
  ["en", "English", "en-US"],
  ["zh", "中文 · Mandarin", "zh-CN"],
  ["es", "Español · Spanish", "es-ES"],
  ["fr", "Français · French", "fr-FR"],
  ["de", "Deutsch · German", "de-DE"],
  ["pt", "Português · Portuguese (Brazil)", "pt-BR"],
  ["ar", "العربية · Arabic", "ar-SA"],
  ["hi", "हिन्दी · Hindi", "hi-IN"],
  ["ja", "日本語 · Japanese", "ja-JP"],
  ["ko", "한국어 · Korean", "ko-KR"],
  ["ru", "Русский · Russian", "ru-RU"],
  ["it", "Italiano · Italian", "it-IT"],
  ["nl", "Nederlands · Dutch", "nl-NL"],
  ["pl", "Polski · Polish", "pl-PL"],
  ["tr", "Türkçe · Turkish", "tr-TR"],
  ["uk", "Українська · Ukrainian", "uk-UA"],
] as const;

export function voiceLanguage(value: unknown): string | null {
  if (typeof value !== "string" || value.trim() !== value) return null;
  const tag = value.toLowerCase().replaceAll("_", "-");
  if (tag === "auto" || tag === "detect") return "auto";
  const match = /^([a-z]{2,3})(?:-([a-z]{4}))?(?:-([a-z]{2}|[0-9]{3}))?$/.exec(tag);
  if (!match) return null;
  const [, base, script, region] = match;
  return [base, script && script[0].toUpperCase() + script.slice(1), region?.toUpperCase()]
    .filter(Boolean)
    .join("-");
}

export function speechLocale(language: string, browserDefault: string) {
  if (language === "auto") return browserDefault;
  return voiceLanguages.find(([code]) => code === language)?.[2] || language;
}

export function localSpeechPath(language: string, translate: boolean) {
  const value = voiceLanguage(language);
  if (!value) throw new Error("Choose a valid speech language.");
  const params = new URLSearchParams({ language: value });
  if (translate) params.set("translate", "true");
  return "/api/voice/transcribe?" + params;
}

export function quickTranslation(language: string) {
  return !["en", "zh"].includes(language.split("-")[0]);
}
