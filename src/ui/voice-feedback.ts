import { useEffect, useState } from "react";
import { speechLocale } from "./voice-language.ts";

const status = { review: 0, complete: 1, attention: 2, cancelled: 3 };
export type VoiceStatus = keyof typeof status;
// Only fixed, locally authored status phrases are spoken. Never dictate
// page content, profile names, addresses, field values or a model's answer.
const phrases: Record<string, [string, string, string, string]> = {
  en: ["Ready for review.", "Finished.", "Check the result.", "Stopped."],
  zh: ["请检查并确认。", "操作完成。", "请检查结果。", "已停止。"],
  es: ["Revisa la propuesta.", "Listo.", "Revisa el resultado.", "Se ha detenido."],
  fr: ["Vérifiez la proposition.", "Terminé.", "Vérifiez le résultat.", "Arrêté."],
  de: ["Bitte den Vorschlag prüfen.", "Fertig.", "Bitte das Ergebnis prüfen.", "Gestoppt."],
  pt: ["Revise a proposta.", "Concluído.", "Confira o resultado.", "Interrompido."],
  ar: ["راجع الاقتراح.", "تم التنفيذ.", "تحقق من النتيجة.", "توقف التنفيذ."],
  hi: ["कृपया प्रस्ताव जाँचें।", "पूरा हुआ।", "परिणाम जाँचें।", "रोक दिया गया।"],
  ja: ["内容を確認してください。", "完了しました。", "結果を確認してください。", "停止しました。"],
  ko: ["제안을 확인하세요.", "완료했습니다.", "결과를 확인하세요.", "중지했습니다."],
  ru: ["Проверьте предложение.", "Готово.", "Проверьте результат.", "Остановлено."],
  it: ["Verifica la proposta.", "Completato.", "Controlla il risultato.", "Interrotto."],
  nl: ["Controleer het voorstel.", "Klaar.", "Controleer het resultaat.", "Gestopt."],
  pl: ["Sprawdź propozycję.", "Gotowe.", "Sprawdź wynik.", "Zatrzymano."],
  tr: ["Öneriyi inceleyin.", "Tamamlandı.", "Sonucu kontrol edin.", "Durduruldu."],
  uk: ["Перевірте пропозицію.", "Готово.", "Перевірте результат.", "Зупинено."],
};
const tag = (language: string) => language.toLowerCase().replaceAll("_", "-");
export function statusText(language: string, stage: VoiceStatus) {
  return phrases[tag(language).split("-")[0]]?.[status[stage]];
}

export function selectLocalVoice<T extends Pick<SpeechSynthesisVoice, "lang" | "localService">>(
  voices: T[],
  locale: string,
) {
  const local = voices.filter((voice) => voice.localService);
  return (
    local.find((voice) => tag(voice.lang) === tag(locale)) ??
    local.find((voice) => tag(voice.lang).split("-")[0] === tag(locale).split("-")[0])
  );
}

export function useStatusVoice(language: string) {
  const locale = speechLocale(language, navigator.language);
  const [voices, setVoices] = useState<SpeechSynthesisVoice[]>([]);
  useEffect(() => {
    const synth = window.speechSynthesis;
    if (!synth || !window.SpeechSynthesisUtterance) return;
    const update = () => setVoices(synth.getVoices());
    update();
    synth.addEventListener("voiceschanged", update);
    return () => synth.removeEventListener("voiceschanged", update);
  }, []);
  return statusText(locale, "complete") ? selectLocalVoice(voices, locale) : undefined;
}

export function useVoiceFeedback(
  voice: SpeechSynthesisVoice | undefined,
  stage: VoiceStatus | undefined,
) {
  useEffect(() => {
    if (!stage || !voice?.localService || document.hidden || !document.hasFocus()) return;
    const text = statusText(voice.lang, stage);
    if (!text) return;
    const synth = window.speechSynthesis;
    const speech = new SpeechSynthesisUtterance(text);
    speech.voice = voice;
    speech.lang = voice.lang;
    let playing = true;
    speech.onend = speech.onerror = () => {
      playing = false;
    };
    const stop = () => {
      if (playing) synth.cancel();
    };
    window.addEventListener("blur", stop);
    synth.speak(speech);
    return () => {
      window.removeEventListener("blur", stop);
      stop();
    };
  }, [voice, stage]);
}
