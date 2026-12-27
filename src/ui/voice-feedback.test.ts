import test from "node:test";
import assert from "node:assert/strict";
import { selectLocalVoice, statusText } from "./voice-feedback.ts";
import { voiceLanguages } from "./voice-language.ts";

test("spoken status chooses a local voice and never requires text from a site or a model", () => {
  const voices = [
    { lang: "en-GB", localService: false },
    { lang: "en_US", localService: true },
    { lang: "es-MX", localService: true },
    { lang: "en-GB", localService: true },
  ];
  assert.equal(selectLocalVoice(voices, "en-GB"), voices[3]);
  assert.equal(selectLocalVoice(voices, "es-ES"), voices[2]);
  assert.equal(selectLocalVoice(voices.slice(0, 1), "en"), undefined);
  assert.equal(selectLocalVoice(voices, "fr"), undefined);
  for (const [locale] of voiceLanguages) {
    if (locale === "auto") continue;
    for (const stage of ["review", "complete", "attention", "cancelled"] as const) {
      assert.ok(statusText(locale, stage));
      if (locale !== "en") assert.notEqual(statusText(locale, stage), statusText("en", stage));
    }
  }
  assert.equal(statusText("es-MX", "review"), statusText("es", "review"));
  assert.equal(statusText("xx", "review"), undefined);
});
