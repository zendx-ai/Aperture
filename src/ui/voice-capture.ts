import workletURL from "./voice-meter.ts?worker&url";
import { requestJson } from "./request";
import { voiceWav } from "./voice-audio";

import { localSpeechPath, speechLocale } from "./voice-language";
export type SpeechLanguage = string;
export type SpeechProvider = "local" | "browser";
export type SpeechPhase = "starting" | "listening" | "processing";
type CaptureUpdates = { phase: (value: SpeechPhase) => void; preview: (value: string) => void };
export type Capture = { stop: () => void; cancel: () => void; result: Promise<string> };

type Recognition = {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  onresult:
    | ((event: {
        results: ArrayLike<{ isFinal: boolean; [n: number]: { transcript: string } }>;
      }) => void)
    | null;
  onerror: ((event: { error: string }) => void) | null;
  onend: (() => void) | null;
  onstart: (() => void) | null;
  abort: () => void;
  start: () => void;
  stop: () => void;
};
type RecognitionClass = new () => Recognition;
function recognitionClass() {
  const host = window as Window & {
    SpeechRecognition?: RecognitionClass;
    webkitSpeechRecognition?: RecognitionClass;
  };
  return host.SpeechRecognition ?? host.webkitSpeechRecognition;
}
export function browserSpeechSupported() {
  return !!recognitionClass();
}
export function localCaptureSupported() {
  return (
    window.isSecureContext && !!navigator.mediaDevices?.getUserMedia && "AudioWorkletNode" in window
  );
}
function deferredTranscript() {
  let resolve!: (value: string) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<string>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}
function inForeground() {
  return !document.hidden && document.hasFocus() && !document.querySelector("dialog[open]");
}
const focusError = "Voice command cancelled. Return to Aperture and start again.";
const noSpeech = "No speech recognized. Try again or type a command.";
function speechError(code: string) {
  switch (code) {
    case "NotAllowedError":
    case "SecurityError":
    case "not-allowed":
    case "service-not-allowed":
      return new Error(
        "Microphone or speech access was denied. Review permissions or type a command.",
      );
    case "audio-capture":
    case "NotFoundError":
    case "NotReadableError":
      return new Error("Microphone unavailable. Check the input device or type a command.");
    case "no-speech":
      return new Error(noSpeech);
    case "network":
      return new Error("Browser speech service unavailable. Use local speech or type a command.");
    default:
      return new Error(
        "Could not start speech recognition. Check Voice settings or type a command.",
      );
  }
}
function browserCapture(language: SpeechLanguage, events: CaptureUpdates): Capture {
  const Recognizer = recognitionClass();
  if (!Recognizer) throw speechError("unsupported");
  const mic = new Recognizer();
  mic.lang = speechLocale(language, navigator.language);
  mic.continuous = false;
  mic.interimResults = true;
  const { promise, resolve, reject } = deferredTranscript();
  let done = false,
    finalText = "";
  let timer = window.setTimeout(() => end(new Error("Speech timed out. Try again.")), 30000);
  function end(error?: Error) {
    if (done) return;
    done = true;
    clearTimeout(timer);
    mic.onresult = mic.onerror = mic.onstart = mic.onend = null;
    if (error) {
      try {
        mic.abort();
      } catch {
        // A provider that failed before starting may have already stopped.
      }
      reject(error);
    } else if (finalText.trim()) resolve(finalText.trim());
    else reject(new Error(noSpeech));
  }
  function stop() {
    if (done) return;
    events.phase("processing");
    try {
      mic.stop();
    } catch {
      end(new Error(noSpeech));
    }
  }
  mic.onstart = () => {
    if (done) return;
    if (!inForeground()) return end(new Error(focusError));
    clearTimeout(timer);
    timer = window.setTimeout(
      () => end(new Error("Speech timed out. Use a shorter command.")),
      20000,
    );
    events.phase("listening");
  };
  mic.onresult = (event) => {
    if (done) return;
    if (!inForeground()) return end(new Error(focusError));
    const results = Array.from(event.results);
    // A finalized prefix plus an unfinished suffix is still a partial
    // command. For instance, the omitted suffix may specify a destination.
    const final = results.length > 0 && results.every((r) => r.isFinal);
    finalText = final ? results.map((r) => r[0].transcript).join(" ") : "";
    events.preview(
      results
        .map((r) => r[0].transcript)
        .join(" ")
        .slice(0, 1400),
    );
    if (final) stop();
  };
  mic.onerror = (e) => end(speechError(e.error));
  mic.onend = () => end();
  try {
    mic.start();
  } catch {
    end(speechError("unsupported"));
  }
  return { stop, cancel: () => end(new Error("Cancelled")), result: promise };
}

function localCapture(
  language: SpeechLanguage,
  events: CaptureUpdates,
  translate: boolean,
  pushToTalk: boolean,
): Capture {
  const path = localSpeechPath(language, translate);
  if (!localCaptureSupported())
    throw new Error(
      "This interface can’t capture a microphone. Type a command or change Voice settings.",
    );
  const { promise, resolve, reject } = deferredTranscript();
  const request = new AbortController();
  let stream: MediaStream | undefined;
  let audio: AudioContext | undefined;
  let node: AudioWorkletNode | undefined;
  let closed = false;
  let heard = false,
    total = 0,
    lastSound = 0;
  const samples: Float32Array[] = [];
  const timeout = window.setTimeout(
    () => cancel(new Error("Microphone timed out. Try again.")),
    25000,
  );
  function release() {
    clearTimeout(timeout);
    if (node) {
      node.port.onmessage = null;
      node.port.close();
      node.disconnect();
    }
    stream?.getTracks().forEach((t) => t.stop());
    if (audio && audio.state !== "closed") void audio.close().catch(() => {});
    samples.length = 0;
  }
  function cancel(error = new Error("Cancelled")) {
    request.abort();
    if (!closed) {
      closed = true;
      release();
    }
    reject(error);
  }
  function stop() {
    if (closed) return;
    if (!heard || !audio) {
      cancel(new Error(noSpeech));
      return;
    }
    closed = true;
    let wav: ArrayBuffer;
    try {
      wav = voiceWav(samples, audio.sampleRate);
    } catch (error) {
      reject(error);
      return;
    } finally {
      release();
    }
    events.phase("processing");
    void requestJson<{ text: string }>(
      path,
      {
        method: "POST",
        body: wav,
        headers: { "Content-Type": "audio/wav" },
        signal: request.signal,
      },
      { timeoutMs: 48000, timeoutMessage: "Local speech timed out. Try a shorter command." },
    ).then(
      ({ text }) => (text?.trim() ? resolve(text.trim()) : reject(new Error(noSpeech))),
      reject,
    );
  }
  async function start() {
    try {
      audio = new AudioContext();
      // Do not start collecting audio before the worklet has loaded.
      // Under disk pressure the first words can otherwise arrive too soon.
      await Promise.all([audio.resume(), audio.audioWorklet.addModule(workletURL)]);
      if (closed) return;
      if (!inForeground()) return cancel(new Error(focusError));
      await navigator.mediaDevices
        .getUserMedia({ audio: { channelCount: 1 }, video: false })
        .then((s) => {
          if (closed) {
            s.getTracks().forEach((t) => t.stop());
            return;
          }
          stream = s;
          if (!inForeground()) return cancel(new Error(focusError));
          for (const track of stream.getTracks())
            track.onended = () => cancel(speechError("audio-capture"));
        });
      if (closed || !stream) return;
      if (!inForeground()) return cancel(new Error(focusError));
      node = new AudioWorkletNode(audio, "aperture-microphone");
      const rate = audio.sampleRate;
      node.port.onmessage = ({ data }: MessageEvent<Float32Array>) => {
        if (closed) return;
        if (!inForeground()) return cancel(new Error(focusError));
        if (total + data.length > rate * 20) {
          cancel(new Error("The recording reached 20 seconds. Try a shorter request."));
          return;
        }
        total += data.length;
        samples.push(data);
        let energy = 0;
        for (const value of data) energy += value * value;
        if (Math.sqrt(energy / data.length) > 0.009) {
          heard = true;
          lastSound = total;
        }
        if (
          !pushToTalk &&
          ((heard && total - lastSound > rate * 1.1) || (!heard && total > rate * 7))
        )
          stop();
      };
      audio.createMediaStreamSource(stream).connect(node).connect(audio.destination);
      events.phase("listening");
    } catch (error) {
      if (!closed) cancel(speechError(error instanceof Error ? error.name : "unknown"));
    }
  }
  void start();
  return { result: promise, stop, cancel: () => cancel() };
}

export function listen(
  provider: SpeechProvider,
  language: SpeechLanguage,
  events: CaptureUpdates,
  translate = false,
  pushToTalk = false,
): Capture {
  return provider === "local"
    ? localCapture(language, events, translate, pushToTalk)
    : browserCapture(language, events);
}
