import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useClient, query } from "./client";
import { ApiError } from "./request";
import { errorMessage } from "./common";
import type { Tile } from "./window-model";
import type { WorkspaceState } from "../shared/types";
import type { CommandSource } from "./window-command";
import type { WindowSnapshot } from "./window-actions";
import {
  stepSummary,
  type StepLog,
  runManagement,
  runWindowSteps,
  type Feedback,
  type Review,
  type Progress,
  type Turn,
} from "./window-runner";
import { managementIntent, reviewManagement } from "./window-management";
import { useVoiceFeedback } from "./voice-feedback";
import { planGoal } from "./voice-planner";
import { parseWorkflow } from "./window-workflow";

import { listen, type Capture, type SpeechPhase } from "./voice-capture";
import { speechMode, type VoiceConfiguration } from "./voice-settings";

export type WindowControllerInput = {
  tiles: Tile[];
  selected: Tile | undefined;
  config: VoiceConfiguration;
  select: (tile: Tile) => void;
  opened: (id: string) => void;
  state: WorkspaceState;
  onRefresh: (id: string) => void;
  onTargets: (ids: string[]) => void;
};
type Panel = "voice" | "examples" | "consent" | "assistant" | "collect" | null;
type CommandScope = WindowSnapshot & { state: WorkspaceState };

export function useWindowCommand({
  state,
  opened,
  tiles,
  selected,
  config,
  select,
  onRefresh,
  onTargets,
}: WindowControllerInput) {
  const { execute, pendingTarget, connectionError } = useClient();
  const [text, setText] = useState("");
  const [assistant, setAssistant] = useState(false);
  const mode = speechMode(config, assistant);
  const [includeLabels, setIncludeLabels] = useState(false);
  const [sharedWindows, setSharedWindows] = useState<string>();
  const windowIds = tiles.map((tile) => tile.id).join("/");
  const allWindows = !!sharedWindows && sharedWindows === windowIds && tiles.length > 1;
  function shareWindows(all: boolean) {
    setSharedWindows(all ? windowIds : undefined);
  }
  function toggleAssistant() {
    if (!config.service?.planner?.available) {
      togglePanel("assistant");
      return;
    }
    setPanel(null);
    setIncludeLabels(false);
    shareWindows(false);
    setAssistant(!assistant);
    setFeedback(null);
  }
  const [panel, setPanel] = useState<Panel>(null);
  const [collectionTargets, setCollectionTargets] = useState<Tile[]>([]);
  const mic = useRef<HTMLButtonElement>(null);
  const lastSource = useRef<CommandSource>("typed");
  const trigger = useRef<HTMLElement | null>(null);
  function togglePanel(next: NonNullable<Panel>) {
    if (panel === next) {
      closePanel();
      return;
    }
    trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (next === "collect") {
      setCollectionTargets(selected ? [selected] : []);
      setAssistant(false);
      shareWindows(false);
      setIncludeLabels(false);
    }
    setPanel(next);
  }
  function closePanel() {
    setPanel(null);
    if (trigger.current?.isConnected) trigger.current.focus({ preventScroll: true });
    else input.current?.focus({ preventScroll: true });
  }
  function chooseExample(value: string) {
    setPanel(null);
    setAssistant(false);
    shareWindows(false);
    setIncludeLabels(false);
    change(value);

    input.current?.focus({ preventScroll: true });
  }
  const ready =
    !connectionError &&
    (!!tiles.length || state.profiles.some((p) => !p.disposable && !p.trashedAt && !p.purging));
  const [response, setFeedback] = useState<Feedback | "draft" | null>(null);
  const feedback: Feedback | null =
    response !== "draft"
      ? response
      : ready || !text.trim()
        ? null
        : {
            advice: true,
            message: connectionError
              ? "Reconnect to the local service to run a command."
              : "Open a practice window or create a profile first. Your command is ready to edit.",
          };
  const [review, setReview] = useState<Review | null>(null);
  const approval = useRef<(() => void) | null>(null);
  const history = useRef<StepLog>({ completed: 0, total: 0, sent: [] });
  const receipts = useRef<Turn["saved"]>([]);
  const [phase, setPhase] = useState<SpeechPhase | null>(null);
  const [partial, setPartial] = useState("");
  const [busy, setBusy] = useState(false);
  const [stopping, setStopping] = useState(false);
  useVoiceFeedback(
    config.options.announce ? config.voice : undefined,
    phase
      ? undefined
      : review
        ? "review"
        : !feedback
          ? undefined
          : feedback.stopped
            ? "cancelled"
            : feedback.failed || feedback.advice
              ? "attention"
              : "complete",
  );
  const input = useRef<HTMLInputElement>(null);
  const capture = useRef<Capture | null>(null);
  const held = useRef<Capture | null>(null);
  const approved = useRef(false);
  const reviewHeading = useRef<HTMLHeadingElement>(null);
  const [recordingTarget, setRecordingTarget] = useState<Tile>();
  const [progress, setProgress] = useState<Progress>();
  const previousReview = useRef(false);
  useLayoutEffect(() => {
    if (review) {
      previousReview.current = true;
      reviewHeading.current?.focus({ preventScroll: true });
      const region = reviewHeading.current?.closest(".window-review-content");
      if (region) region.scrollTop = 0;
    } else if (!busy && previousReview.current) {
      previousReview.current = false;
      (lastSource.current === "voice" ? mic.current : input.current)?.focus({
        preventScroll: true,
      });
    }
  }, [review, busy]);
  useEffect(() => {
    if (tiles.length === 0 && assistant) {
      setAssistant(false);
      setIncludeLabels(false);
      setSharedWindows(undefined);
    }
  }, [tiles.length, assistant]);
  const highlighted = assistant && allWindows ? sharedWindows : undefined;
  useEffect(() => {
    const planned =
      review?.tiles ?? progress?.tiles ?? (panel === "collect" ? collectionTargets : undefined);
    onTargets(
      planned
        ? planned.map((t) => t.id)
        : highlighted
          ? highlighted.split("/")
          : phase && recordingTarget
            ? [recordingTarget.id]
            : [],
    );
  }, [review, progress, phase, recordingTarget, onTargets, highlighted, collectionTargets, panel]);
  const running = useRef<AbortController | null>(null);
  const locked = useRef(false);
  const current = useRef({
    state,
    tiles,
    selected: selected?.number ?? null,
    pendingTarget,
    connectionError,
  });
  useLayoutEffect(() => {
    current.current = {
      state,
      tiles,
      selected: selected?.number ?? null,
      pendingTarget,
      connectionError,
    };
  });
  const disabled = !!phase || busy;
  // When connected, the microphone also opens setup before the first
  // profile exists. Neither the shortcut nor the button runs offline.
  const canUseMic =
    !connectionError && (ready || !mode.available) && !busy && !review && phase !== "processing";
  function resetDraft() {
    setText("");
    setReview(null);
  }
  function cancel() {
    stopTurn("cancel");
  }
  function interrupt() {
    stopTurn("interrupt");
  }
  function stopTurn(reason: "cancel" | "interrupt") {
    running.current?.abort();
    setIncludeLabels(false);
    // execute may already have reached the browser. Keep the lock visible
    // until it settles and skip every remaining destination.
    if (locked.current) {
      setStopping(true);
      return;
    }
    running.current = null;
    const c = capture.current;
    capture.current = null;
    held.current = null;
    c?.cancel();
    setPhase(null);
    setPartial("");
    setBusy(false);
    setProgress(undefined);
    setPanel(null);
    // Only an interrupted capture has a pre-recording draft. A cancelled
    // review or a dispatched command must never refill a runnable request.
    const keepDraft = !!c && reason === "interrupt";
    if (!keepDraft) resetDraft();
    setFeedback({
      stopped: true,
      message:
        stepSummary(history.current) +
        (receipts.current.length
          ? "Command cancelled. Earlier records are saved."
          : "Command cancelled."),
      saved: receipts.current,
    });
    if (!keepDraft) input.current?.focus({ preventScroll: true });
  }
  function editRequest() {
    if (!review?.canEdit || locked.current) return;
    const draft = text;
    lastSource.current = "typed";
    cancel();
    setText(draft);
    setFeedback(null);
  }
  function confirm() {
    const approve = approval.current;
    if (!approve || locked.current || !running.current) return;
    approval.current = null;
    approve();
  }
  function ask(prompt: Review, signal: AbortSignal) {
    signal.throwIfAborted();
    setProgress(undefined);
    setReview(prompt);
    return new Promise<void>((resolve, reject) => {
      const abort = () => {
        approval.current = null;
        reject(signal.reason);
      };
      signal.addEventListener("abort", abort, { once: true });
      approval.current = () => {
        signal.removeEventListener("abort", abort);
        setReview(null);
        resolve();
      };
    });
  }
  async function submit(raw: string, scope: CommandScope, source: CommandSource, direct = false) {
    if (running.current || locked.current || capture.current) return;
    if (/^(stop listening|stop|cancel|取消|停止)[.。!！]?$/i.test(raw.trim())) {
      cancel();
      return;
    }
    lastSource.current = source;
    const request = new AbortController();
    const { signal } = request;
    running.current = request;
    receipts.current = [];
    history.current = { completed: 0, total: 0, sent: [] };
    setBusy(true);
    setFeedback(null);
    setPanel(null);
    setReview(null);
    const turn: Turn = {
      signal,
      saved: receipts.current,
      log: history.current,
      live: () => current.current,
      select,
      opened,
      refresh: onRefresh,
      progress: setProgress,
      review: (prompt) => ask(prompt, signal),
      available: (target) => {
        signal.throwIfAborted();
        const latest = current.current;
        if (
          latest.connectionError ||
          document.hidden ||
          document.querySelector("dialog[open]") ||
          latest.state.workspaceId !== scope.state.workspaceId
        )
          throw new Error("Return to a connected Windows view and try again.");
        if (latest.pendingTarget(target))
          throw new Error("The target is busy. Wait for its current action.");
      },
      send: async (command) => {
        signal.throwIfAborted();
        let reason = "Command failed. Check Activity before retrying.";
        locked.current = true;
        // A retry after a partially completed plan must not resubmit the prefix.
        setText("");
        try {
          const result = await execute(command, {
            onError: (message, error) => {
              if (error instanceof ApiError && error.definiteResponse) turn.log.rejection = message;
              reason = message;
            },
          });
          if (!result) throw new Error(reason);
          return result;
        } finally {
          locked.current = false;
        }
      },
    };
    try {
      const named = managementIntent(raw);
      setIncludeLabels(false);
      const result = named
        ? await runManagement(
            turn,
            await reviewManagement(named, scope.state, source, signal, query),
          )
        : assistant && !direct
          ? await planGoal(
              turn,
              {
                ...scope,
                tiles: allWindows
                  ? scope.tiles
                  : scope.tiles.filter((tile) => tile.number === scope.selected),
              },
              source,
              raw,
              config.options.language,
              includeLabels,
              config.service?.planner?.hosted ? config.service.planner.model : undefined,
            )
          : await runWindowSteps(
              turn,
              scope,
              parseWorkflow(raw, {
                selected: scope.selected,
                numbers: scope.tiles.map((t) => t.number),
              }),
              source,
              undefined,
              source === "voice" && mode.translate,
            );
      signal.throwIfAborted();
      setFeedback(result);
      resetDraft();
    } catch (error) {
      if (!signal.aborted)
        setFeedback({
          failed: true,
          message: stepSummary(turn.log) + errorMessage(error, "Could not finish the command."),
          saved: turn.saved,
        });
    } finally {
      if (running.current === request) {
        if (signal.aborted) {
          resetDraft();
          setFeedback(
            turn.log.receipt ??
              (turn.log.rejection
                ? {
                    failed: true,
                    message: stepSummary(turn.log) + turn.log.rejection,
                    saved: turn.saved,
                  }
                : {
                    stopped: true,
                    message:
                      stepSummary(turn.log) +
                      "Stopped pending actions. Check any action already sent.",
                    saved: turn.saved,
                  }),
          );
        }
        setStopping(false);
        setProgress(undefined);
        setBusy(false);
        setReview(null);
        running.current = null;
      }
    }
  }
  function begin(consent = false, pushToTalk = false) {
    if (capture.current) {
      if (phase === "starting") cancel();
      else if (phase === "listening") capture.current.stop();
      return;
    }
    if (!canUseMic || locked.current || document.hidden || document.querySelector("dialog[open]"))
      return;
    if (!document.hasFocus()) {
      setFeedback({ failed: true, message: "Focus Aperture to start a voice command." });
      return;
    }
    if (!mode.available) {
      trigger.current = mic.current;
      setPanel("voice");
      return;
    }
    if (config.options.provider === "browser" && !approved.current) {
      if (!consent) {
        trigger.current = mic.current;
        setPanel("consent");
        return;
      }
      approved.current = true;
    }
    const scope = current.current;
    receipts.current = [];
    history.current = { completed: 0, total: 0, sent: [] };
    setRecordingTarget(scope.tiles.find((tile) => tile.number === scope.selected));
    setFeedback(null);
    setPartial("");
    setPanel(null);
    // The partial transcript only covers the draft. Replace it once a
    // recording has a final result, so a failed attempt loses no typing.
    setPhase("starting");
    try {
      const turn = listen(
        config.options.provider,
        config.options.language,
        {
          phase: setPhase,
          preview: setPartial,
        },
        mode.translate,
        pushToTalk,
      );
      capture.current = turn;
      void turn.result.then(
        (value) => {
          if (turn !== capture.current) return;
          if (!document.hasFocus() || document.hidden || document.querySelector("dialog[open]")) {
            interrupt();
            return;
          }
          capture.current = null;
          setPhase(null);
          setPartial("");
          setText(value);
          void submit(value, scope, "voice");
        },
        (error) => {
          if (turn !== capture.current) return;
          capture.current = null;
          setPhase(null);
          setPartial("");
          setFeedback({ failed: true, message: errorMessage(error, "No speech recognized.") });
        },
      );
    } catch (error) {
      setPhase(null);
      setFeedback({ failed: true, message: errorMessage(error, "Speech unavailable.") });
    }
  }
  useEffect(() => {
    function hide() {
      if (document.hidden && (capture.current || running.current || review)) interrupt();
    }
    function key(e: KeyboardEvent) {
      if (e.defaultPrevented || document.querySelector("dialog[open]")) return;
      if (e.key === "Escape" && (capture.current || review || panel || running.current)) {
        e.preventDefault();
        if (panel) closePanel();
        else cancel();
        return;
      }
      if (
        e.repeat ||
        e.isComposing ||
        e.key !== " " ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        e.shiftKey ||
        !canUseMic ||
        !!panel ||
        (e.target instanceof Element &&
          e.target.closest("input,textarea,select,button,[contenteditable],a,summary"))
      )
        return;
      e.preventDefault();
      if (capture.current) return;
      begin(false, true);
      held.current = capture.current;
    }
    function release(e: KeyboardEvent) {
      if (e.key !== " " || !held.current) return;
      const turn = held.current;
      held.current = null;
      if (turn !== capture.current || phase === "processing") return;
      e.preventDefault();
      if (phase === "listening") turn.stop();
      else interrupt();
    }
    function blur() {
      if (capture.current) {
        interrupt();
        setFeedback({
          stopped: true,
          message: "Voice command cancelled. Return to Aperture and start again.",
        });
      }
      held.current = null;
    }
    window.addEventListener("blur", blur);
    document.addEventListener("keyup", release);
    document.addEventListener("visibilitychange", hide);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("keyup", release);
      window.removeEventListener("blur", blur);
      document.removeEventListener("visibilitychange", hide);
      document.removeEventListener("keydown", key);
    };
  });
  useEffect(
    () => () => {
      const turn = capture.current;
      capture.current = null;
      turn?.cancel();
      running.current?.abort();
      running.current = null;
    },
    [],
  );
  useEffect(() => {
    if (!ready) {
      if (capture.current || running.current || review) interrupt();
    }
  }, [ready, review]);
  useLayoutEffect(() => {
    if (!phase) return;
    if (selected?.id !== recordingTarget?.id || document.querySelector("dialog[open]")) {
      interrupt();
      return;
    }
    const modal = new MutationObserver(() => {
      if (capture.current && document.querySelector("dialog[open]")) interrupt();
    });
    modal.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["open"],
    });
    return () => modal.disconnect();
  }, [phase, selected?.id, recordingTarget?.id]);
  function change(value: string) {
    setText(value);
    setReview(null);
    setFeedback("draft");
  }
  function startCollection(text: string, tiles: Tile[]) {
    if (disabled || !ready || review) return;
    chooseExample(text);
    void submit(text, { ...current.current, tiles }, "typed", true);
  }
  function send() {
    if (panel === "collect") return;
    if (!disabled && ready && text.trim() && !review) void submit(text, current.current, "typed");
  }
  return {
    mic,
    canUseMic,
    togglePanel,
    collectionTargets,
    setCollectionTargets,
    closePanel,
    chooseExample,
    startCollection,
    input,
    assistant,
    allWindows,
    shareWindows,
    toggleAssistant,
    includeLabels,
    setIncludeLabels,
    reviewHeading,
    text,
    change,
    panel,
    setPanel,
    feedback,
    dismiss: () => setFeedback(null),
    review,
    phase,
    partial,
    busy,
    stopping,
    recordingTarget,
    progress,
    ready,
    disabled,
    begin,
    cancel,
    confirm,
    editRequest,
    send,
  };
}
