import test from "node:test";
import assert from "node:assert/strict";
import { voiceLanguages, voiceLanguage, speechLocale, localSpeechPath } from "./voice-language.ts";

test("voice recognition keeps the region for browser speech and normalizes local input", () => {
  const named = [
    "en",
    "es",
    "fr",
    "de",
    "pt",
    "ar",
    "hi",
    "zh",
    "ja",
    "ko",
    "ru",
    "it",
    "nl",
    "pl",
    "tr",
    "uk",
  ];
  assert.deepEqual(new Set(voiceLanguages.map(([code]) => code)), new Set(["auto", ...named]));
  for (const code of named) assert.equal(voiceLanguage(code), code);
  assert.equal(voiceLanguage("detect"), "auto");
  assert.equal(voiceLanguage("PT_br"), "pt-BR");
  assert.equal(voiceLanguage("zh-Hant-TW"), "zh-Hant-TW");
  assert.equal(speechLocale("auto", "fr-CA"), "fr-CA");
  assert.equal(speechLocale("pt", "en-US"), "pt-BR");
  assert.equal(speechLocale("es-MX", "en-US"), "es-MX");
  assert.equal(
    localSpeechPath("fr-CA", true),
    "/api/voice/transcribe?language=fr-CA&translate=true",
  );
  assert.equal(localSpeechPath("zh", false), "/api/voice/transcribe?language=zh");
  for (const value of [
    "",
    null,
    [],
    "--model",
    "pt@BR",
    "fr&&x=y",
    "zh\n",
    "fr-FR/word",
    "foo.toolong",
  ])
    assert.equal(voiceLanguage(value), null);
});
